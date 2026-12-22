package taxonomy

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	diskIDPrefixRe = regexp.MustCompile(`^(\d{2}\.\d{2})(?:[\s_-]|$)`)
	buildArtifacts = map[string]bool{
		"node_modules":  true,
		".venv":         true,
		"__pycache__":   true,
		".pytest_cache": true,
	}
	walkSkipDirs = map[string]bool{
		".git":        true,
		".stversions": true,
		".stfolder":   true,
	}
)

// DefaultAllowedRootFiles lists agent-home and directory-index files permitted
// directly inside Area and ID-bearing Category roots.
var DefaultAllowedRootFiles = map[string]bool{
	"AGENTS.md":    true,
	"CLAUDE.md":    true,
	"IDENTITY.md":  true,
	"SOUL.md":      true,
	"USER.md":      true,
	"MEMORY.md":    true,
	"README.md":    true,
	"INDEX.md":     true,
	"dashboard.md": true,
}

type DoctorOptions struct {
	ExcludeRoots     []string
	AllowedRootFiles map[string]bool
}

type DoctorFinding struct {
	System   string `json:"system"`
	Severity string `json:"severity"` // "error", "warn", "info"
	Check    string `json:"check"`
	Target   string `json:"target,omitempty"`
	Path     string `json:"path,omitempty"`
	Message  string `json:"message"`
}

type DoctorSummary struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Info     int `json:"info"`
}

type DoctorReport struct {
	Findings []DoctorFinding
	Summary  DoctorSummary
}

func severityRank(s string) int {
	switch s {
	case "error":
		return 0
	case "warn":
		return 1
	default:
		return 2
	}
}

func (r *DoctorReport) add(f DoctorFinding) {
	r.Findings = append(r.Findings, f)
	switch f.Severity {
	case "error":
		r.Summary.Errors++
	case "warn":
		r.Summary.Warnings++
	default:
		r.Summary.Info++
	}
}

func (r *DoctorReport) Sort() {
	sort.Slice(r.Findings, func(i, j int) bool {
		a, b := r.Findings[i], r.Findings[j]
		if a.System != b.System {
			return a.System < b.System
		}
		if severityRank(a.Severity) != severityRank(b.Severity) {
			return severityRank(a.Severity) < severityRank(b.Severity)
		}
		if a.Check != b.Check {
			return a.Check < b.Check
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Message < b.Message
	})
}

func (t *Taxonomy) Doctor(opts DoctorOptions) DoctorReport {
	var rep DoctorReport
	allowed := opts.AllowedRootFiles
	if allowed == nil {
		allowed = DefaultAllowedRootFiles
	}

	rootAbs := ""
	if t.Root != "" {
		if abs, err := filepath.Abs(t.Root); err == nil {
			rootAbs = filepath.Clean(abs)
		}
	}

	excluded := map[string]bool{}
	for _, er := range opts.ExcludeRoots {
		if er == "" {
			continue
		}
		if abs, err := filepath.Abs(er); err == nil {
			clean := filepath.Clean(abs)
			if clean != rootAbs {
				excluded[clean] = true
			}
		}
	}

	isExcluded := func(p string) bool {
		clean := filepath.Clean(p)
		for ex := range excluded {
			if clean == ex || strings.HasPrefix(clean, ex+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}

	// 1. Check missing descriptions and numeric ID collisions across suffixed categories.
	areas := t.Areas()
	cats, _ := t.Categories("")
	entries, _ := t.Entries("")

	for _, a := range areas {
		if strings.TrimSpace(a.Description) == "" {
			rep.add(DoctorFinding{
				System:   t.System,
				Severity: "info",
				Check:    "missing_description",
				Target:   a.ID(),
				Message:  fmt.Sprintf("area %s (%s) has no description", a.ID(), a.Name),
			})
		}
	}
	for _, c := range cats {
		if strings.TrimSpace(c.Description) == "" {
			rep.add(DoctorFinding{
				System:   t.System,
				Severity: "info",
				Check:    "missing_description",
				Target:   c.ID(),
				Message:  fmt.Sprintf("category %s (%s) has no description", c.ID(), c.Name),
			})
		}
	}

	type numericRef struct {
		id   string
		name string
	}
	byNumeric := map[string][]numericRef{}
	for _, e := range entries {
		if e.IsCategoryOnly {
			continue
		}
		if strings.TrimSpace(e.Description) == "" {
			rep.add(DoctorFinding{
				System:   t.System,
				Severity: "info",
				Check:    "missing_description",
				Target:   e.ID(),
				Message:  fmt.Sprintf("entry %s (%s) has no description", e.ID(), e.Name),
			})
		}
		slot := lastDotPart(e.JDID)
		numKey := e.CatNum + "." + slot
		byNumeric[numKey] = append(byNumeric[numKey], numericRef{id: e.ID(), name: e.Name})
	}
	for numKey, refs := range byNumeric {
		if len(refs) > 1 {
			ids := make([]string, len(refs))
			for i, r := range refs {
				ids[i] = fmt.Sprintf("%s (%s)", r.id, r.name)
			}
			rep.add(DoctorFinding{
				System:   t.System,
				Severity: "error",
				Check:    "id_collision",
				Target:   qualify(t.System, numKey),
				Message:  fmt.Sprintf("numeric prefix %s collides across %s", numKey, strings.Join(ids, ", ")),
			})
		}
	}

	// Filesystem checks require an existing root directory.
	if rootAbs == "" {
		rep.Sort()
		return rep
	}
	st, err := os.Stat(rootAbs)
	if err != nil || !st.IsDir() {
		rep.add(DoctorFinding{
			System:   t.System,
			Severity: "error",
			Check:    "missing_root",
			Path:     rootAbs,
			Message:  fmt.Sprintf("system root directory does not exist: %s", rootAbs),
		})
		rep.Sort()
		return rep
	}

	// 2. Build resolved path sets & check missing_dir.
	areaPaths := map[string]AreaRecord{}
	catPaths := map[string]CategoryRecord{}
	idPaths := map[string]Entry{}

	for _, a := range areas {
		p, err := t.ResolvePath(a.AreaRange, rootAbs)
		if err != nil {
			continue
		}
		clean := filepath.Clean(p)
		areaPaths[clean] = a
		if info, statErr := os.Stat(clean); statErr != nil || !info.IsDir() {
			rep.add(DoctorFinding{
				System:   t.System,
				Severity: "warn",
				Check:    "missing_dir",
				Target:   a.ID(),
				Path:     clean,
				Message:  fmt.Sprintf("indexed area directory missing on disk: %s", relDisplay(rootAbs, clean)),
			})
		}
	}

	for _, c := range cats {
		p, err := t.ResolvePath(c.CatPrefix, rootAbs)
		if err != nil {
			continue
		}
		clean := filepath.Clean(p)
		catPaths[clean] = c
		if info, statErr := os.Stat(clean); statErr != nil || !info.IsDir() {
			rep.add(DoctorFinding{
				System:   t.System,
				Severity: "warn",
				Check:    "missing_dir",
				Target:   c.ID(),
				Path:     clean,
				Message:  fmt.Sprintf("indexed category directory missing on disk: %s", relDisplay(rootAbs, clean)),
			})
		}
	}

	for _, e := range entries {
		if e.IsCategoryOnly {
			continue
		}
		p, err := t.ResolvePath(e.JDID, rootAbs)
		if err != nil {
			continue
		}
		clean := filepath.Clean(p)
		idPaths[clean] = e
		if info, statErr := os.Stat(clean); statErr != nil || !info.IsDir() {
			rep.add(DoctorFinding{
				System:   t.System,
				Severity: "warn",
				Check:    "missing_dir",
				Target:   e.ID(),
				Path:     clean,
				Message:  fmt.Sprintf("indexed ID directory missing on disk: %s", relDisplay(rootAbs, clean)),
			})
		}
	}

	// 3. Check root-level unindexed dirs (skipping hidden dirs and excluded nested systems).
	if rootEntries, err := os.ReadDir(rootAbs); err == nil {
		for _, de := range rootEntries {
			name := de.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join(rootAbs, name)
			if de.IsDir() {
				if isExcluded(full) {
					continue
				}
				if _, ok := areaPaths[full]; !ok {
					rep.add(DoctorFinding{
						System:   t.System,
						Severity: "warn",
						Check:    "unindexed_dir",
						Path:     full,
						Message:  fmt.Sprintf("directory at system root is not in index: %s", name),
					})
				}
			}
		}
	}

	// 4. Inspect each indexed Area directory: unindexed category dirs & loose files.
	for areaDir, a := range areaPaths {
		des, err := os.ReadDir(areaDir)
		if err != nil {
			continue
		}
		for _, de := range des {
			name := de.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join(areaDir, name)
			if isExcluded(full) {
				continue
			}
			if de.IsDir() {
				if _, ok := catPaths[full]; !ok {
					rep.add(DoctorFinding{
						System:   t.System,
						Severity: "warn",
						Check:    "unindexed_dir",
						Target:   a.ID(),
						Path:     full,
						Message:  fmt.Sprintf("category directory not in index: %s", relDisplay(rootAbs, full)),
					})
				}
			} else if !allowed[name] {
				rep.add(DoctorFinding{
					System:   t.System,
					Severity: "warn",
					Check:    "loose_file",
					Target:   a.ID(),
					Path:     full,
					Message:  fmt.Sprintf("loose file in area root (not in allowlist): %s", relDisplay(rootAbs, full)),
				})
			}
		}
	}

	// 5. Inspect each indexed ID-bearing Category directory: unindexed ID dirs,
	//    duplicate numeric ID prefixes on disk, and loose files.
	for catDir, c := range catPaths {
		if !c.HasIDs {
			continue
		}
		des, err := os.ReadDir(catDir)
		if err != nil {
			continue
		}
		diskPrefixes := map[string][]string{}
		for _, de := range des {
			name := de.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join(catDir, name)
			if isExcluded(full) {
				continue
			}
			if de.IsDir() {
				if m := diskIDPrefixRe.FindStringSubmatch(name); m != nil {
					diskPrefixes[m[1]] = append(diskPrefixes[m[1]], name)
				}
				if _, ok := idPaths[full]; !ok {
					rep.add(DoctorFinding{
						System:   t.System,
						Severity: "warn",
						Check:    "unindexed_dir",
						Target:   c.ID(),
						Path:     full,
						Message:  fmt.Sprintf("ID directory not in index: %s", relDisplay(rootAbs, full)),
					})
				}
			} else if !allowed[name] && !isInboxOrMetaCategory(c.Name) {
				rep.add(DoctorFinding{
					System:   t.System,
					Severity: "warn",
					Check:    "loose_file",
					Target:   c.ID(),
					Path:     full,
					Message:  fmt.Sprintf("loose file in category root (not in allowlist): %s", relDisplay(rootAbs, full)),
				})
			}
		}
		for pfx, names := range diskPrefixes {
			if len(names) > 1 {
				sort.Strings(names)
				rep.add(DoctorFinding{
					System:   t.System,
					Severity: "error",
					Check:    "id_collision",
					Target:   qualify(t.System, pfx),
					Path:     catDir,
					Message:  fmt.Sprintf("multiple directories share prefix %s in %s: %s", pfx, relDisplay(rootAbs, catDir), strings.Join(names, ", ")),
				})
			}
		}
	}

	// 6. Fast walk for sync-conflict files and build artifact directories.
	_ = filepath.WalkDir(rootAbs, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == rootAbs {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if isExcluded(p) || walkSkipDirs[name] {
				return filepath.SkipDir
			}
			if buildArtifacts[name] {
				rep.add(DoctorFinding{
					System:   t.System,
					Severity: "warn",
					Check:    "build_artifact",
					Path:     p,
					Message:  fmt.Sprintf("build/dependency directory inside JD root: %s", relDisplay(rootAbs, p)),
				})
				return filepath.SkipDir
			}
			return nil
		}
		if strings.Contains(name, "sync-conflict") {
			rep.add(DoctorFinding{
				System:   t.System,
				Severity: "error",
				Check:    "sync_conflict",
				Path:     p,
				Message:  fmt.Sprintf("Syncthing conflict file: %s", relDisplay(rootAbs, p)),
			})
		}
		return nil
	})

	rep.Sort()
	return rep
}

func relDisplay(root, p string) string {
	if rel, err := filepath.Rel(root, p); err == nil {
		return rel
	}
	return p
}

func isInboxOrMetaCategory(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "inbox" || n == "metadata"
}
