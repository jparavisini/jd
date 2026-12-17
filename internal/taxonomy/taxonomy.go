// Package taxonomy implements a generic single- and multi-system (SYS.AC.ID)
// Johnny.Decimal taxonomy engine backed by configurable YAML files.
package taxonomy

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	areaRe            = regexp.MustCompile(`^(\d{2})-(\d{2})$`)
	sysRe             = regexp.MustCompile(`^[A-Z][0-9]{2}$`)
	wordRe            = regexp.MustCompile(`[a-z0-9]+`)
	tokenSplitRe      = regexp.MustCompile(`[\s/_-]+`)
	whitespaceRe      = regexp.MustCompile(`\s+`)
	defaultIndexNames = []string{".jd.yaml", "jd.yaml", "index.yaml"}
)

// Error represents a runtime or state error (CLI exit code 1).
type Error struct {
	Msg string
}

func (e *Error) Error() string { return e.Msg }

// UsageError represents an invalid user argument or syntax error (CLI exit code 2).
type UsageError struct {
	Msg string
}

func (e *UsageError) Error() string { return e.Msg }

func runtimeErr(format string, args ...any) error {
	return &Error{Msg: fmt.Sprintf(format, args...)}
}

func usageErr(format string, args ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, args...)}
}

// Config describes one resolved Johnny.Decimal system configuration.
type Config struct {
	Index     string
	Root      string
	Separator string
	System    string
	Name      string
}

// AreaRecord represents a top-level Johnny.Decimal area (e.g. 10-19).
type AreaRecord struct {
	AreaRange   string
	Name        string
	Description string
	System      string
}

func (a AreaRecord) QualifiedRange() string { return qualify(a.System, a.AreaRange) }

func (a AreaRecord) ToMap() map[string]any {
	return map[string]any{
		"area":        a.QualifiedRange(),
		"name":        a.Name,
		"description": a.Description,
		"system":      a.System,
	}
}

// CategoryRecord represents a category inside an area (e.g. 11 or 21.web).
type CategoryRecord struct {
	AreaRange       string
	AreaName        string
	RawKey          string
	CatNum          string
	CatPrefix       string
	Name            string
	HasIDs          bool
	Description     string
	AreaDescription string
	System          string
}

func (c CategoryRecord) QualifiedPrefix() string { return qualify(c.System, c.CatPrefix) }

func (c CategoryRecord) ToMap() map[string]any {
	return map[string]any{
		"category":    c.QualifiedPrefix(),
		"name":        c.Name,
		"description": c.Description,
		"area":        qualify(c.System, c.AreaRange),
		"area_name":   c.AreaName,
		"has_ids":     c.HasIDs,
		"system":      c.System,
	}
}

// Entry represents one selectable Johnny.Decimal target (leaf XX.YY or category-only XX).
type Entry struct {
	JDID            string
	Name            string
	CatNum          string
	CatPrefix       string
	CatName         string
	AreaRange       string
	AreaName        string
	IsCategoryOnly  bool
	Description     string
	CatDescription  string
	AreaDescription string
	System          string
}

func (e Entry) QualifiedID() string { return qualify(e.System, e.JDID) }

func (e Entry) Label() string { return e.QualifiedID() + " " + e.Name }

func (e Entry) ToMap() map[string]any {
	return map[string]any{
		"id":            e.QualifiedID(),
		"name":          e.Name,
		"description":   e.Description,
		"category":      qualify(e.System, e.CatPrefix),
		"category_name": e.CatName,
		"area":          qualify(e.System, e.AreaRange),
		"area_name":     e.AreaName,
		"category_only": e.IsCategoryOnly,
		"system":        e.System,
	}
}

// ScoredEntry pairs a search score with its matching Entry.
type ScoredEntry struct {
	Score int
	QID   string
	Entry Entry
}

// ResolveOptions configures registry/config resolution.
type ResolveOptions struct {
	ConfigPath        string
	IndexOverride     string
	RootOverride      string
	SeparatorOverride string
	HasSeparator      bool
	SystemOverride    string
	CWD               string
	StdinText         string
	HasStdin          bool
}

// Registry routes single- and multi-system (SYS.AC.ID) operations to Taxonomy instances.
type Registry struct {
	order     []string
	systems   map[string]Config
	ActiveKey string
	stdinText string
	hasStdin  bool
	loaded    map[string]*Taxonomy
}

func (r *Registry) SystemConfigs() []Config {
	out := make([]Config, 0, len(r.order))
	for _, k := range r.order {
		out = append(out, r.systems[k])
	}
	return out
}

func (r *Registry) GetTaxonomy(systemKey string) (*Taxonomy, error) {
	targetKey := r.ActiveKey
	if systemKey != "" {
		norm, err := ValidateSystemID(systemKey)
		if err != nil {
			return nil, err
		}
		targetKey = norm
	}
	if _, ok := r.systems[targetKey]; !ok {
		if systemKey != "" && len(r.systems) == 1 {
			only, err := r.loadKey(r.ActiveKey)
			if err != nil {
				return nil, err
			}
			if only.System == targetKey {
				return only, nil
			}
		}
		return nil, runtimeErr("Unknown system: '%s'", targetKey)
	}
	return r.loadKey(targetKey)
}

func (r *Registry) loadKey(key string) (*Taxonomy, error) {
	if tax, ok := r.loaded[key]; ok {
		return tax, nil
	}
	cfg := r.systems[key]
	var (
		tax *Taxonomy
		err error
	)
	if r.hasStdin {
		tax, err = LoadString(r.stdinText, LoadOptions{
			Root:           cfg.Root,
			Separator:      cfg.Separator,
			SystemOverride: cfg.System,
		})
	} else {
		if cfg.Index == "" {
			return nil, runtimeErr(
				"No Johnny.Decimal index found (set --index, $JD_INDEX, ~/.config/jd/config.yaml, or place jd.yaml/index.yaml in this directory)",
			)
		}
		tax, err = LoadFile(cfg.Index, LoadOptions{
			Root:           cfg.Root,
			Separator:      cfg.Separator,
			SystemOverride: cfg.System,
		})
	}
	if err != nil {
		return nil, err
	}
	r.loaded[key] = tax
	return tax, nil
}

func (r *Registry) AllTaxonomies() ([]*Taxonomy, error) {
	out := make([]*Taxonomy, 0, len(r.order))
	for _, k := range r.order {
		tax, err := r.loadKey(k)
		if err != nil {
			return nil, err
		}
		out = append(out, tax)
	}
	return out, nil
}

// Route resolves (taxonomy, localTarget) from an optional SYS. prefix or explicit --system.
func (r *Registry) Route(target, explicitSystem string) (*Taxonomy, string, error) {
	prefixSys, local := SplitSystemPrefix(target)
	var normExplicit string
	if explicitSystem != "" {
		var err error
		normExplicit, err = ValidateSystemID(explicitSystem)
		if err != nil {
			return nil, "", err
		}
	}
	if prefixSys != "" && normExplicit != "" && prefixSys != normExplicit {
		return nil, "", usageErr("Target '%s' conflicts with --system %s", target, normExplicit)
	}
	chosen := prefixSys
	if chosen == "" {
		chosen = normExplicit
	}
	tax, err := r.GetTaxonomy(chosen)
	if err != nil {
		return nil, "", err
	}
	return tax, local, nil
}

func (r *Registry) SearchAll(query string, limit int) ([]Entry, error) {
	if limit < 1 {
		return nil, usageErr("--limit must be >= 1")
	}
	if strings.TrimSpace(query) == "" {
		return nil, usageErr("Search query cannot be empty")
	}
	allTax, err := r.AllTaxonomies()
	if err != nil {
		return nil, err
	}
	var combined []ScoredEntry
	for _, tax := range allTax {
		scored, err := tax.SearchScored(query)
		if err != nil {
			return nil, err
		}
		combined = append(combined, scored...)
	}
	sort.Slice(combined, func(i, j int) bool {
		if combined[i].Score != combined[j].Score {
			return combined[i].Score > combined[j].Score
		}
		return combined[i].QID < combined[j].QID
	})
	if len(combined) > limit {
		combined = combined[:limit]
	}
	out := make([]Entry, len(combined))
	for i, item := range combined {
		out[i] = item.Entry
	}
	return out, nil
}

// ValidateSystemID validates and normalizes a [A-Z][0-9][0-9] system identifier.
func ValidateSystemID(sysID string) (string, error) {
	norm := strings.ToUpper(strings.TrimSpace(sysID))
	if !sysRe.MatchString(norm) {
		return "", usageErr("Invalid system ID '%s' (expected [A-Z][0-9][0-9], e.g. H01, W01)", sysID)
	}
	return norm, nil
}

// SplitSystemPrefix splits an optional SYS. prefix (e.g. W01.11.01 -> ("W01", "11.01")).
func SplitSystemPrefix(target string) (string, string) {
	raw := strings.TrimSpace(target)
	if raw == "" {
		return "", ""
	}
	up := strings.ToUpper(raw)
	if sysRe.MatchString(up) {
		return up, ""
	}
	if idx := strings.IndexByte(raw, '.'); idx >= 0 {
		head := strings.ToUpper(raw[:idx])
		if sysRe.MatchString(head) {
			return head, raw[idx+1:]
		}
	}
	return "", raw
}

func qualify(system, localID string) string {
	if system == "" {
		return localID
	}
	return system + "." + localID
}

func validateSeparator(sep string) (string, error) {
	if sep == "" || strings.ContainsAny(sep, "/\\\n\t") {
		return "", usageErr("Invalid separator: %q", sep)
	}
	return sep, nil
}

func expandPath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if p == "~" {
			p = home
		} else {
			p = filepath.Join(home, p[2:])
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func xdgConfigPath() string {
	if base := os.Getenv("XDG_CONFIG_HOME"); base != "" {
		return filepath.Join(base, "jd", "config.yaml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "jd", "config.yaml")
}

func findIndexInDir(dir string) string {
	for _, name := range defaultIndexNames {
		cand := filepath.Join(dir, name)
		info, err := os.Stat(cand)
		if err == nil && !info.IsDir() {
			abs, err := filepath.Abs(cand)
			if err == nil {
				return abs
			}
			return cand
		}
	}
	return ""
}

func walkUpForIndex(start string) string {
	home, _ := os.UserHomeDir()
	home, _ = filepath.Abs(home)
	cur, err := filepath.Abs(start)
	if err != nil {
		return ""
	}
	for {
		if found := findIndexInDir(cur); found != "" {
			return found
		}
		parent := filepath.Dir(cur)
		if cur == home || parent == cur {
			return ""
		}
		cur = parent
	}
}

type rawConfigFile struct {
	Default   string
	Separator string
	HasSep    bool
	Index     string
	Root      string
	Order     []string
	Systems   map[string]rawSystemEntry
}

type rawSystemEntry struct {
	Name      string
	Index     string
	Root      string
	Separator string
	HasSep    bool
}

func readConfigFile(path string) (rawConfigFile, error) {
	var out rawConfigFile
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return out, runtimeErr("Failed to read config %s: %v", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return out, runtimeErr("Invalid config YAML at %s: %v", path, err)
	}
	if len(doc.Content) == 0 {
		return out, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return out, nil
	}
	if root.Kind != yaml.MappingNode {
		return out, runtimeErr("Invalid config YAML at %s: expected a mapping", path)
	}

	if n := mapGet(root, "default"); n != nil {
		out.Default = strings.TrimSpace(n.Value)
	}
	if n := mapGet(root, "separator"); n != nil {
		out.Separator = n.Value
		out.HasSep = true
	}
	if n := mapGet(root, "index"); n != nil {
		out.Index = strings.TrimSpace(n.Value)
	}
	if n := mapGet(root, "root"); n != nil {
		out.Root = strings.TrimSpace(n.Value)
	}
	if sysNode := mapGet(root, "systems"); sysNode != nil {
		if sysNode.Kind != yaml.MappingNode {
			return out, runtimeErr("Invalid config YAML at %s: 'systems' must be a mapping", path)
		}
		out.Systems = make(map[string]rawSystemEntry, len(sysNode.Content)/2)
		for i := 0; i+1 < len(sysNode.Content); i += 2 {
			k := sysNode.Content[i].Value
			v := sysNode.Content[i+1]
			if v.Kind != yaml.MappingNode {
				return out, runtimeErr("Malformed system '%s' in %s: expected a mapping", k, path)
			}
			var entry rawSystemEntry
			if n := mapGet(v, "name"); n != nil {
				entry.Name = strings.TrimSpace(n.Value)
			}
			if n := mapGet(v, "index"); n != nil {
				entry.Index = strings.TrimSpace(n.Value)
			}
			if n := mapGet(v, "root"); n != nil {
				entry.Root = strings.TrimSpace(n.Value)
			}
			if n := mapGet(v, "separator"); n != nil {
				entry.Separator = n.Value
				entry.HasSep = true
			}
			out.Order = append(out.Order, k)
			out.Systems[k] = entry
		}
	}
	return out, nil
}

// ResolveRegistry resolves a single- or multi-system registry from flags, env, XDG config, or upward walk.
func ResolveRegistry(opts ResolveOptions) (*Registry, error) {
	explicitCfg := opts.ConfigPath
	if explicitCfg == "" {
		explicitCfg = os.Getenv("JD_CONFIG")
	}
	cfgFile := xdgConfigPath()
	if explicitCfg != "" {
		var err error
		cfgFile, err = expandPath(explicitCfg)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(cfgFile); err != nil {
			return nil, runtimeErr("Config file not found: %s", cfgFile)
		}
	}
	raw, err := readConfigFile(cfgFile)
	if err != nil {
		return nil, err
	}

	rawSep := " "
	if opts.HasSeparator {
		rawSep = opts.SeparatorOverride
	} else if envSep := os.Getenv("JD_SEPARATOR"); envSep != "" {
		rawSep = envSep
	} else if raw.HasSep {
		rawSep = raw.Separator
	}
	defaultSep, err := validateSeparator(rawSep)
	if err != nil {
		return nil, err
	}

	rawSys := opts.SystemOverride
	if rawSys == "" {
		rawSys = os.Getenv("JD_SYSTEM")
	}
	var normSys string
	if rawSys != "" {
		normSys, err = ValidateSystemID(rawSys)
		if err != nil {
			return nil, err
		}
	}

	rawIndex := opts.IndexOverride
	if rawIndex == "" {
		rawIndex = os.Getenv("JD_INDEX")
	}
	rawRoot := opts.RootOverride
	if rawRoot == "" {
		rawRoot = os.Getenv("JD_ROOT")
	}

	baseCWD := opts.CWD
	if baseCWD == "" {
		baseCWD, _ = os.Getwd()
	}
	baseCWD, _ = filepath.Abs(baseCWD)

	// 1. Explicit --index / $JD_INDEX always targets that single taxonomy.
	if rawIndex != "" {
		if rawIndex == "-" {
			rootDir := baseCWD
			if rawRoot != "" {
				rootDir, err = expandPath(rawRoot)
				if err != nil {
					return nil, err
				}
			}
			key := normSys
			return &Registry{
				order:     []string{key},
				systems:   map[string]Config{key: {Root: rootDir, Separator: defaultSep, System: normSys}},
				ActiveKey: key,
				stdinText: opts.StdinText,
				hasStdin:  opts.HasStdin,
				loaded:    map[string]*Taxonomy{},
			}, nil
		}
		idxPath, err := expandPath(rawIndex)
		if err != nil {
			return nil, err
		}
		rootDir := filepath.Dir(idxPath)
		if rawRoot != "" {
			rootDir, err = expandPath(rawRoot)
			if err != nil {
				return nil, err
			}
		}
		key := normSys
		return &Registry{
			order:     []string{key},
			systems:   map[string]Config{key: {Index: idxPath, Root: rootDir, Separator: defaultSep, System: normSys}},
			ActiveKey: key,
			loaded:    map[string]*Taxonomy{},
		}, nil
	}

	// 2. Multi-system config (systems: {H01: {...}, W01: {...}}).
	if len(raw.Systems) > 0 && rawRoot == "" {
		order := make([]string, 0, len(raw.Order))
		systems := make(map[string]Config, len(raw.Systems))
		for _, rawKey := range raw.Order {
			entry := raw.Systems[rawKey]
			normKey, err := ValidateSystemID(rawKey)
			if err != nil {
				return nil, err
			}
			sep := defaultSep
			if opts.HasSeparator {
				sep = defaultSep
			} else if entry.HasSep {
				sep, err = validateSeparator(entry.Separator)
				if err != nil {
					return nil, err
				}
			}
			var eRoot, eIndex string
			if entry.Root != "" {
				eRoot, err = expandPath(entry.Root)
				if err != nil {
					return nil, err
				}
			}
			if entry.Index != "" {
				eIndex, err = expandPath(entry.Index)
				if err != nil {
					return nil, err
				}
			}
			if eIndex == "" && eRoot != "" {
				eIndex = findIndexInDir(eRoot)
			}
			if eRoot == "" && eIndex != "" {
				eRoot = filepath.Dir(eIndex)
			}
			order = append(order, normKey)
			systems[normKey] = Config{
				Index:     eIndex,
				Root:      eRoot,
				Separator: sep,
				System:    normKey,
				Name:      entry.Name,
			}
		}

		active := ""
		if normSys != "" {
			if _, ok := systems[normSys]; !ok {
				return nil, runtimeErr("Unknown system: '%s'", normSys)
			}
			active = normSys
		} else {
			bestDepth := -1
			for _, k := range order {
				r := systems[k].Root
				if r != "" && isWithinDir(baseCWD, r) {
					depth := len(strings.Split(r, string(filepath.Separator)))
					if depth > bestDepth {
						bestDepth = depth
						active = k
					}
				}
			}
			if active == "" && raw.Default != "" {
				defKey, err := ValidateSystemID(raw.Default)
				if err != nil {
					return nil, err
				}
				if _, ok := systems[defKey]; !ok {
					return nil, runtimeErr("Default system '%s' not found in systems", defKey)
				}
				active = defKey
			}
			if active == "" {
				active = order[0]
			}
		}
		return &Registry{
			order:     order,
			systems:   systems,
			ActiveKey: active,
			loaded:    map[string]*Taxonomy{},
		}, nil
	}

	// 3. Single-system config, explicit --root (fail-closed), or upward walk.
	var indexPath, rootDir string
	if rawRoot == "" && raw.Index != "" {
		indexPath, err = expandPath(raw.Index)
		if err != nil {
			return nil, err
		}
	}
	cfgRoot := rawRoot
	if cfgRoot == "" {
		cfgRoot = raw.Root
	}
	if cfgRoot != "" {
		rootDir, err = expandPath(cfgRoot)
		if err != nil {
			return nil, err
		}
	}
	if indexPath == "" {
		if rootDir != "" {
			indexPath = findIndexInDir(rootDir)
		} else {
			indexPath = walkUpForIndex(baseCWD)
		}
	}
	if rootDir == "" && indexPath != "" {
		rootDir = filepath.Dir(indexPath)
	}

	key := normSys
	return &Registry{
		order:     []string{key},
		systems:   map[string]Config{key: {Index: indexPath, Root: rootDir, Separator: defaultSep, System: normSys}},
		ActiveKey: key,
		loaded:    map[string]*Taxonomy{},
	}, nil
}

// ResolveConfig returns the active resolved Config.
func ResolveConfig(opts ResolveOptions) (Config, error) {
	reg, err := ResolveRegistry(opts)
	if err != nil {
		return Config{}, err
	}
	return reg.systems[reg.ActiveKey], nil
}

func isWithinDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}

// LoadOptions configures LoadFile / LoadString.
type LoadOptions struct {
	Root           string
	Separator      string
	SystemOverride string
}

// Taxonomy is a comment-preserving reader, writer, path resolver, and renderer for a JD YAML index.
type Taxonomy struct {
	IndexPath  string
	Root       string
	Separator  string
	System     string
	SystemName string

	doc        *yaml.Node
	rootMap    *yaml.Node
	areasNode  *yaml.Node
	areaOrder  []string
	areas      map[string]AreaRecord
	catOrder   []string
	categories map[string]CategoryRecord
	entryOrder []string
	entries    map[string]Entry
}

// LoadString parses a Johnny.Decimal YAML document from memory (e.g. stdin).
func LoadString(text string, opts LoadOptions) (*Taxonomy, error) {
	return loadFromBytes([]byte(text), "", opts)
}

// LoadFile loads a Johnny.Decimal YAML document from disk.
func LoadFile(indexPath string, opts LoadOptions) (*Taxonomy, error) {
	absPath, err := expandPath(indexPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return nil, runtimeErr("Taxonomy index not found: %s", absPath)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, runtimeErr("Failed to read taxonomy %s: %v", absPath, err)
	}
	return loadFromBytes(data, absPath, opts)
}

func loadFromBytes(data []byte, indexPath string, opts LoadOptions) (*Taxonomy, error) {
	sep := opts.Separator
	if sep == "" {
		sep = " "
	}
	sep, err := validateSeparator(sep)
	if err != nil {
		return nil, err
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, runtimeErr("Invalid Johnny.Decimal YAML: %v", err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, runtimeErr("Invalid Johnny.Decimal YAML: missing top-level 'areas' mapping")
	}
	rootMap := doc.Content[0]
	areasNode := mapGet(rootMap, "areas")
	if areasNode == nil || (areasNode.Kind != yaml.MappingNode && !(areasNode.Kind == yaml.ScalarNode && areasNode.Tag == "!!null")) {
		return nil, runtimeErr("Invalid Johnny.Decimal YAML: missing top-level 'areas' mapping")
	}

	var yamlSys string
	if n := mapGet(rootMap, "system"); n != nil && strings.TrimSpace(n.Value) != "" {
		yamlSys, err = ValidateSystemID(n.Value)
		if err != nil {
			return nil, err
		}
	}
	var overrideSys string
	if opts.SystemOverride != "" {
		overrideSys, err = ValidateSystemID(opts.SystemOverride)
		if err != nil {
			return nil, err
		}
	}
	if yamlSys != "" && overrideSys != "" && yamlSys != overrideSys {
		return nil, runtimeErr("Taxonomy declares system '%s', conflicting with '%s'", yamlSys, overrideSys)
	}
	sysID := yamlSys
	if sysID == "" {
		sysID = overrideSys
	}

	sysName := ""
	if n := mapGet(rootMap, "name"); n != nil {
		sysName = strings.TrimSpace(n.Value)
	}

	rootDir := opts.Root
	if rootDir == "" {
		if indexPath != "" {
			rootDir = filepath.Dir(indexPath)
		} else {
			rootDir, _ = os.Getwd()
		}
	} else {
		rootDir, err = expandPath(rootDir)
		if err != nil {
			return nil, err
		}
	}

	t := &Taxonomy{
		IndexPath:  indexPath,
		Root:       rootDir,
		Separator:  sep,
		System:     sysID,
		SystemName: sysName,
		doc:        &doc,
		rootMap:    rootMap,
		areasNode:  areasNode,
	}
	if err := t.rebuildViews(); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *Taxonomy) rebuildViews() error {
	t.areaOrder = nil
	t.areas = map[string]AreaRecord{}
	t.catOrder = nil
	t.categories = map[string]CategoryRecord{}
	t.entryOrder = nil
	t.entries = map[string]Entry{}

	if t.areasNode == nil || t.areasNode.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(t.areasNode.Content); i += 2 {
		areaRange := strings.TrimSpace(t.areasNode.Content[i].Value)
		areaVal := t.areasNode.Content[i+1]
		if areaVal.Kind != yaml.MappingNode {
			return runtimeErr("Malformed area '%s': expected a mapping", areaRange)
		}
		nameNode := mapGet(areaVal, "name")
		if nameNode == nil {
			return runtimeErr("Malformed area '%s': missing 'name'", areaRange)
		}
		areaName := nameNode.Value
		areaDesc := ""
		if d := mapGet(areaVal, "description"); d != nil {
			areaDesc = strings.TrimSpace(d.Value)
		}
		t.areaOrder = append(t.areaOrder, areaRange)
		t.areas[areaRange] = AreaRecord{
			AreaRange:   areaRange,
			Name:        areaName,
			Description: areaDesc,
			System:      t.System,
		}

		catsNode := mapGet(areaVal, "categories")
		if catsNode == nil || catsNode.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(catsNode.Content); j += 2 {
			rawKey := catsNode.Content[j].Value
			catVal := catsNode.Content[j+1]
			if catVal.Kind != yaml.MappingNode {
				return runtimeErr("Malformed category '%s' in area '%s': expected a mapping", rawKey, areaRange)
			}
			cNameNode := mapGet(catVal, "name")
			if cNameNode == nil {
				return runtimeErr("Malformed category '%s' in area '%s': missing 'name'", rawKey, areaRange)
			}
			catNum, catPrefix := normalizeCatKey(rawKey)
			catName := cNameNode.Value
			catDesc := ""
			if d := mapGet(catVal, "description"); d != nil {
				catDesc = strings.TrimSpace(d.Value)
			}
			idsNode := mapGet(catVal, "ids")
			hasIDs := idsNode != nil && idsNode.Kind == yaml.MappingNode && len(idsNode.Content) > 0

			t.catOrder = append(t.catOrder, catPrefix)
			t.categories[catPrefix] = CategoryRecord{
				AreaRange:       areaRange,
				AreaName:        areaName,
				RawKey:          rawKey,
				CatNum:          catNum,
				CatPrefix:       catPrefix,
				Name:            catName,
				HasIDs:          hasIDs,
				Description:     catDesc,
				AreaDescription: areaDesc,
				System:          t.System,
			}

			if hasIDs {
				for k := 0; k+1 < len(idsNode.Content); k += 2 {
					idKey := strings.TrimSpace(idsNode.Content[k].Value)
					idVal := idsNode.Content[k+1]
					jdID := fmt.Sprintf("%s.%s", catPrefix, pad2(idKey))
					idName, idDesc, err := parseIDNode(jdID, idVal)
					if err != nil {
						return err
					}
					t.entryOrder = append(t.entryOrder, jdID)
					t.entries[jdID] = Entry{
						JDID:            jdID,
						Name:            idName,
						CatNum:          catNum,
						CatPrefix:       catPrefix,
						CatName:         catName,
						AreaRange:       areaRange,
						AreaName:        areaName,
						IsCategoryOnly:  false,
						Description:     idDesc,
						CatDescription:  catDesc,
						AreaDescription: areaDesc,
						System:          t.System,
					}
				}
			} else {
				t.entryOrder = append(t.entryOrder, catPrefix)
				t.entries[catPrefix] = Entry{
					JDID:            catPrefix,
					Name:            catName,
					CatNum:          catNum,
					CatPrefix:       catPrefix,
					CatName:         catName,
					AreaRange:       areaRange,
					AreaName:        areaName,
					IsCategoryOnly:  true,
					Description:     catDesc,
					CatDescription:  catDesc,
					AreaDescription: areaDesc,
					System:          t.System,
				}
			}
		}
	}
	return nil
}

func parseIDNode(jdID string, node *yaml.Node) (string, string, error) {
	if node.Kind == yaml.MappingNode {
		nameNode := mapGet(node, "name")
		if nameNode == nil || strings.TrimSpace(nameNode.Value) == "" {
			return "", "", runtimeErr("Malformed ID '%s': mapping must include a non-empty 'name'", jdID)
		}
		desc := ""
		if d := mapGet(node, "description"); d != nil {
			desc = strings.TrimSpace(d.Value)
		}
		return strings.TrimSpace(nameNode.Value), desc, nil
	}
	if node.Kind == yaml.ScalarNode && node.Tag != "!!null" && strings.TrimSpace(node.Value) != "" {
		return strings.TrimSpace(node.Value), "", nil
	}
	return "", "", runtimeErr("Malformed ID '%s': name cannot be empty", jdID)
}

func (t *Taxonomy) stripSystem(target string) (string, error) {
	prefixSys, local := SplitSystemPrefix(target)
	if prefixSys != "" {
		if t.System == "" || prefixSys != t.System {
			sysLabel := t.System
			if sysLabel == "" {
				sysLabel = "(none)"
			}
			return "", runtimeErr("Target '%s' does not belong to system '%s'", target, sysLabel)
		}
		return local, nil
	}
	return strings.TrimSpace(target), nil
}

// --- Queries ---

func (t *Taxonomy) Areas() []AreaRecord {
	out := make([]AreaRecord, 0, len(t.areaOrder))
	for _, k := range t.areaOrder {
		out = append(out, t.areas[k])
	}
	return out
}

func (t *Taxonomy) Categories(scope string) ([]CategoryRecord, error) {
	all := make([]CategoryRecord, 0, len(t.catOrder))
	for _, k := range t.catOrder {
		all = append(all, t.categories[k])
	}
	if strings.TrimSpace(scope) == "" {
		return all, nil
	}
	norm, err := t.stripSystem(scope)
	if err != nil {
		return nil, err
	}
	if norm == "" {
		return all, nil
	}
	if _, ok := t.areas[norm]; ok {
		var filtered []CategoryRecord
		for _, c := range all {
			if c.AreaRange == norm {
				filtered = append(filtered, c)
			}
		}
		return filtered, nil
	}
	_, catPrefix := normalizeCatKey(norm)
	if c, ok := t.categories[catPrefix]; ok {
		return []CategoryRecord{c}, nil
	}
	return nil, runtimeErr("Unknown scope: '%s'", scope)
}

func (t *Taxonomy) Entries(scope string) ([]Entry, error) {
	all := make([]Entry, 0, len(t.entryOrder))
	for _, k := range t.entryOrder {
		all = append(all, t.entries[k])
	}
	if strings.TrimSpace(scope) == "" {
		return all, nil
	}
	norm, err := t.stripSystem(scope)
	if err != nil {
		return nil, err
	}
	if norm == "" {
		return all, nil
	}
	if _, ok := t.areas[norm]; ok {
		var filtered []Entry
		for _, e := range all {
			if e.AreaRange == norm {
				filtered = append(filtered, e)
			}
		}
		return filtered, nil
	}
	_, catPrefix := normalizeCatKey(norm)
	if _, ok := t.categories[catPrefix]; ok {
		var filtered []Entry
		for _, e := range all {
			if e.CatPrefix == catPrefix {
				filtered = append(filtered, e)
			}
		}
		return filtered, nil
	}
	if e, ok := t.entries[norm]; ok {
		return []Entry{e}, nil
	}
	return nil, runtimeErr("Unknown scope: '%s'", scope)
}

func (t *Taxonomy) Get(jdID string) (Entry, bool) {
	raw, err := t.stripSystem(jdID)
	if err != nil {
		return Entry{}, false
	}
	if e, ok := t.entries[raw]; ok {
		return e, true
	}
	_, catPrefix := normalizeCatKey(raw)
	e, ok := t.entries[catPrefix]
	return e, ok
}

func (t *Taxonomy) GetArea(areaRange string) (AreaRecord, bool) {
	raw, err := t.stripSystem(areaRange)
	if err != nil {
		return AreaRecord{}, false
	}
	a, ok := t.areas[raw]
	return a, ok
}

func (t *Taxonomy) GetCategory(category string) (CategoryRecord, bool) {
	raw, err := t.stripSystem(category)
	if err != nil {
		return CategoryRecord{}, false
	}
	_, catPrefix := normalizeCatKey(raw)
	c, ok := t.categories[catPrefix]
	return c, ok
}

// --- Weighted search with plural and typo tolerance ---

func isWordOrPluralMatch(token, word string) bool {
	if word == token {
		return true
	}
	if len(token) < 3 {
		return false
	}
	if word == token+"s" || word == token+"es" {
		return true
	}
	if strings.HasSuffix(token, "s") && word == token[:len(token)-1] {
		return true
	}
	if strings.HasSuffix(token, "es") && word == token[:len(token)-2] {
		return true
	}
	if strings.HasSuffix(token, "y") && word == token[:len(token)-1]+"ies" {
		return true
	}
	if strings.HasSuffix(token, "ies") && len(token) > 3 && word == token[:len(token)-3]+"y" {
		return true
	}
	return false
}

func fieldTokenScore(token string, words []string, exactW, prefixW, subW int) int {
	best := 0
	for _, w := range words {
		if isWordOrPluralMatch(token, w) {
			return exactW
		}
		if len(token) >= 3 && strings.HasPrefix(w, token) {
			if prefixW > best {
				best = prefixW
			}
		} else if subW > 0 && len(token) >= 4 && strings.Contains(w, token) {
			if subW > best {
				best = subW
			}
		}
	}
	return best
}

func damerauSimilarity(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 && lb == 0 {
		return 1.0
	}
	maxLen := la
	if lb > maxLen {
		maxLen = lb
	}
	d := make([][]int, la+1)
	for i := range d {
		d[i] = make([]int, lb+1)
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}
	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			v := min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				if trans := d[i-2][j-2] + cost; trans < v {
					v = trans
				}
			}
			d[i][j] = v
		}
	}
	return 1.0 - float64(d[la][lb])/float64(maxLen)
}

func (t *Taxonomy) SearchScored(query string) ([]ScoredEntry, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, usageErr("Search query cannot be empty")
	}
	var tokens []string
	for _, part := range tokenSplitRe.Split(q, -1) {
		if part != "" {
			tokens = append(tokens, part)
		}
	}
	phraseRe := regexp.MustCompile(`\b` + regexp.QuoteMeta(q) + `(?:s|es)?\b`)

	var scored []ScoredEntry
	for _, key := range t.entryOrder {
		entry := t.entries[key]
		idLow := strings.ToLower(entry.JDID)
		qidLow := strings.ToLower(entry.QualifiedID())
		nameLow := strings.ToLower(entry.Name)
		descLow := strings.ToLower(entry.Description)
		catNameLow := strings.ToLower(entry.CatName)
		catDescLow := strings.ToLower(entry.CatDescription)
		areaNameLow := strings.ToLower(entry.AreaName)
		areaDescLow := strings.ToLower(entry.AreaDescription)

		nameWords := wordRe.FindAllString(nameLow, -1)
		descWords := wordRe.FindAllString(descLow, -1)
		catNameWords := wordRe.FindAllString(catNameLow, -1)
		catDescWords := wordRe.FindAllString(catDescLow, -1)
		areaNameWords := wordRe.FindAllString(areaNameLow, -1)
		areaDescWords := wordRe.FindAllString(areaDescLow, -1)

		var fuzzyWords []string
		for _, ws := range [][]string{nameWords, descWords, catNameWords, catDescWords} {
			for _, w := range ws {
				if len(w) >= 3 {
					fuzzyWords = append(fuzzyWords, w)
				}
			}
		}

		score := 0
		if q == idLow || q == qidLow {
			score += 120
		} else if strings.HasPrefix(idLow, q) || strings.HasPrefix(qidLow, q) {
			score += 90
		}
		if q == nameLow {
			score += 50
		}
		if phraseRe.MatchString(nameLow) {
			score += 35
		}
		if descLow != "" && phraseRe.MatchString(descLow) {
			score += 30
		}
		if phraseRe.MatchString(catNameLow) {
			score += 20
		}
		if catDescLow != "" && phraseRe.MatchString(catDescLow) {
			score += 15
		}

		matchedTokens := 0
		for _, tok := range tokens {
			tScore := 0
			if tok == idLow || tok == qidLow || strings.HasPrefix(idLow, tok) || strings.HasPrefix(qidLow, tok) {
				tScore = max(tScore, 40)
			}
			tScore = max(tScore, fieldTokenScore(tok, nameWords, 70, 18, 6))
			tScore = max(tScore, fieldTokenScore(tok, descWords, 55, 14, 4))
			tScore = max(tScore, fieldTokenScore(tok, catNameWords, 42, 12, 3))
			tScore = max(tScore, fieldTokenScore(tok, catDescWords, 30, 8, 2))
			tScore = max(tScore, fieldTokenScore(tok, areaNameWords, 14, 4, 0))
			tScore = max(tScore, fieldTokenScore(tok, areaDescWords, 10, 3, 0))

			if tScore > 0 {
				score += tScore
				matchedTokens++
			} else if len(tok) >= 4 && len(fuzzyWords) > 0 {
				bestSim := 0.0
				for _, w := range fuzzyWords {
					if sim := damerauSimilarity(tok, w); sim > bestSim {
						bestSim = sim
					}
				}
				if bestSim >= 0.78 {
					score += 12
					matchedTokens++
				}
			}
		}

		if len(tokens) > 1 && matchedTokens == len(tokens) {
			score += 30
		}
		if score > 0 {
			scored = append(scored, ScoredEntry{Score: score, QID: entry.QualifiedID(), Entry: entry})
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		return scored[i].QID < scored[j].QID
	})
	return scored, nil
}

func (t *Taxonomy) Search(query string, limit int) ([]Entry, error) {
	if limit < 1 {
		return nil, usageErr("--limit must be >= 1")
	}
	scored, err := t.SearchScored(query)
	if err != nil {
		return nil, err
	}
	if len(scored) > limit {
		scored = scored[:limit]
	}
	out := make([]Entry, len(scored))
	for i, item := range scored {
		out[i] = item.Entry
	}
	return out, nil
}

// --- Path resolution ---

func formatDirName(prefix, name, sep string) string {
	clean := strings.TrimSpace(name)
	if sep != " " {
		clean = whitespaceRe.ReplaceAllString(clean, sep)
	}
	return prefix + sep + clean
}

func findDirByPrefix(parent, prefix string) string {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return ""
	}
	delimiters := []string{" ", "_", "-"}
	var matches []string
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		name := de.Name()
		for _, sep := range delimiters {
			if strings.HasPrefix(name, prefix+sep) {
				matches = append(matches, name)
				break
			}
		}
	}
	if len(matches) > 0 {
		sort.Slice(matches, func(i, j int) bool {
			if len(matches[i]) != len(matches[j]) {
				return len(matches[i]) < len(matches[j])
			}
			return matches[i] < matches[j]
		})
		return filepath.Join(parent, matches[0])
	}
	exact := filepath.Join(parent, prefix)
	if info, err := os.Stat(exact); err == nil && info.IsDir() {
		return exact
	}
	return ""
}

func findExactNamedDir(parent, prefix, name string) string {
	for _, sep := range []string{" ", "_", "-"} {
		cand := filepath.Join(parent, formatDirName(prefix, name, sep))
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			return cand
		}
	}
	return ""
}

// ResolvePath resolves the filesystem path under root for a system, area, category, or leaf ID.
func (t *Taxonomy) ResolvePath(target, rootOverride string) (string, error) {
	raw, err := t.stripSystem(target)
	if err != nil {
		return "", err
	}
	base := t.Root
	if rootOverride != "" {
		base = rootOverride
	}
	if raw == "" {
		return base, nil
	}

	if area, ok := t.areas[raw]; ok {
		if f := findDirByPrefix(base, area.QualifiedRange()); f != "" {
			return f, nil
		}
		if f := findDirByPrefix(base, area.AreaRange); f != "" {
			return f, nil
		}
		return filepath.Join(base, formatDirName(area.AreaRange, area.Name, t.Separator)), nil
	}

	if cat, ok := t.GetCategory(raw); ok {
		areaDir, err := t.ResolvePath(cat.AreaRange, base)
		if err != nil {
			return "", err
		}
		found := findDirByPrefix(areaDir, cat.QualifiedPrefix())
		if found == "" {
			found = findDirByPrefix(areaDir, cat.CatPrefix)
		}
		if found == "" && cat.CatNum != cat.CatPrefix {
			found = findExactNamedDir(areaDir, cat.CatNum, cat.Name)
		}
		if found == "" && cat.CatNum != cat.CatPrefix {
			if _, exists := t.categories[cat.CatNum]; !exists {
				found = findDirByPrefix(areaDir, cat.CatNum)
			}
		}
		if found != "" {
			return found, nil
		}
		return filepath.Join(areaDir, formatDirName(cat.CatPrefix, cat.Name, t.Separator)), nil
	}

	entry, ok := t.Get(raw)
	if !ok {
		return "", runtimeErr("Unknown JD target: '%s'", target)
	}
	catDir, err := t.ResolvePath(entry.CatPrefix, base)
	if err != nil {
		return "", err
	}
	if entry.IsCategoryOnly {
		return catDir, nil
	}
	found := findDirByPrefix(catDir, entry.QualifiedID())
	if found == "" {
		found = findDirByPrefix(catDir, entry.JDID)
	}
	if found == "" && entry.CatNum != entry.CatPrefix {
		parts := strings.Split(entry.JDID, ".")
		slot := parts[len(parts)-1]
		found = findDirByPrefix(catDir, entry.CatNum+"."+slot)
	}
	if found != "" {
		return found, nil
	}
	return filepath.Join(catDir, formatDirName(entry.JDID, entry.Name, t.Separator)), nil
}

// --- Slot allocation ---

func (t *Taxonomy) NextSlot(scope string) (string, error) {
	raw, err := t.stripSystem(scope)
	if err != nil {
		return "", err
	}
	if _, ok := t.areas[raw]; ok {
		m := areaRe.FindStringSubmatch(raw)
		if m == nil {
			return "", runtimeErr("Area '%s' is not a numeric NN-NN range", raw)
		}
		lo, _ := strconv.Atoi(m[1])
		hi, _ := strconv.Atoi(m[2])
		areaNode := mapGet(t.areasNode, raw)
		used := map[int]bool{}
		if cats := mapGet(areaNode, "categories"); cats != nil && cats.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(cats.Content); i += 2 {
				cNum, _ := normalizeCatKey(cats.Content[i].Value)
				if n, err := strconv.Atoi(cNum); err == nil {
					used[n] = true
				}
			}
		}
		for slot := lo; slot <= hi; slot++ {
			if !used[slot] {
				return qualify(t.System, fmt.Sprintf("%02d", slot)), nil
			}
		}
		return "", runtimeErr("Area '%s' has no free category numbers", raw)
	}

	catRec, catNode, err := t.findCategoryNode(raw)
	if err != nil {
		return "", err
	}
	used := map[int]bool{}
	if ids := mapGet(catNode, "ids"); ids != nil && ids.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(ids.Content); i += 2 {
			if n, err := strconv.Atoi(strings.TrimSpace(ids.Content[i].Value)); err == nil {
				used[n] = true
			}
		}
	}
	for slot := 1; slot <= 99; slot++ {
		if !used[slot] {
			return qualify(t.System, fmt.Sprintf("%s.%02d", catRec.CatPrefix, slot)), nil
		}
	}
	return "", runtimeErr("Category '%s' has no free IDs (01-99 all used)", catRec.CatPrefix)
}

func (t *Taxonomy) findCategoryNode(category string) (CategoryRecord, *yaml.Node, error) {
	catRec, ok := t.GetCategory(category)
	if !ok {
		return CategoryRecord{}, nil, runtimeErr("Unknown category: '%s'", category)
	}
	areaNode := mapGet(t.areasNode, catRec.AreaRange)
	catsNode := mapGet(areaNode, "categories")
	catNode := mapGet(catsNode, catRec.RawKey)
	if catNode == nil {
		return CategoryRecord{}, nil, runtimeErr("Could not locate category '%s'", category)
	}
	return catRec, catNode, nil
}

// --- Mutations ---

// Save atomically persists the taxonomy YAML, preserving comments and formatting.
func (t *Taxonomy) Save(backup bool) error {
	if t.IndexPath == "" {
		return runtimeErr("Cannot write to an in-memory/stdin taxonomy")
	}
	if backup {
		if orig, err := os.ReadFile(t.IndexPath); err == nil {
			if err := os.WriteFile(t.IndexPath+".bak", orig, 0o644); err != nil {
				return runtimeErr("Failed to write backup: %v", err)
			}
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(t.doc); err != nil {
		return runtimeErr("Failed to encode YAML: %v", err)
	}
	if err := enc.Close(); err != nil {
		return runtimeErr("Failed to finalize YAML: %v", err)
	}
	tmpPath := t.IndexPath + ".tmp"
	if err := os.WriteFile(tmpPath, buf.Bytes(), 0o644); err != nil {
		return runtimeErr("Failed to write temp file: %v", err)
	}
	if err := os.Rename(tmpPath, t.IndexPath); err != nil {
		return runtimeErr("Failed to replace %s: %v", t.IndexPath, err)
	}
	return nil
}

type MutateOptions struct {
	ExplicitID  string
	Description *string
	DryRun      bool
	Backup      bool
}

func (t *Taxonomy) AddArea(areaRange, name string, opts MutateOptions) (AreaRecord, error) {
	rawRange, err := t.stripSystem(areaRange)
	if err != nil {
		return AreaRecord{}, err
	}
	m := areaRe.FindStringSubmatch(rawRange)
	if m == nil {
		return AreaRecord{}, usageErr("Invalid area range '%s' (expected NN-NN, e.g. 30-39)", areaRange)
	}
	lo, _ := strconv.Atoi(m[1])
	hi, _ := strconv.Atoi(m[2])
	if lo > hi {
		return AreaRecord{}, usageErr("Invalid area range '%s' (expected NN-NN, e.g. 30-39)", areaRange)
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return AreaRecord{}, usageErr("Area name cannot be empty")
	}
	if _, exists := t.areas[rawRange]; exists {
		return AreaRecord{}, runtimeErr("Area '%s' already exists", rawRange)
	}
	cleanDesc := ""
	if opts.Description != nil {
		cleanDesc = strings.TrimSpace(*opts.Description)
	}

	if !opts.DryRun {
		if t.areasNode == nil || t.areasNode.Kind != yaml.MappingNode {
			t.areasNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mapSet(t.rootMap, "areas", t.areasNode)
		}
		areaMap := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapAppend(areaMap, strNode("name"), strNode(cleanName))
		if cleanDesc != "" {
			mapAppend(areaMap, strNode("description"), strNode(cleanDesc))
		}
		mapAppend(areaMap, strNode("categories"), &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
		keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: rawRange, Style: yaml.DoubleQuotedStyle}
		mapAppend(t.areasNode, keyNode, areaMap)
		if err := t.Save(opts.Backup); err != nil {
			return AreaRecord{}, err
		}
		if err := t.rebuildViews(); err != nil {
			return AreaRecord{}, err
		}
		return t.areas[rawRange], nil
	}
	return AreaRecord{AreaRange: rawRange, Name: cleanName, Description: cleanDesc, System: t.System}, nil
}

// Add adds a category when parent is an area, or a leaf ID when parent is a category.
// Returns either CategoryRecord or Entry.
func (t *Taxonomy) Add(parent, name string, opts MutateOptions) (any, error) {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return nil, usageErr("Name cannot be empty")
	}
	rawParent, err := t.stripSystem(parent)
	if err != nil {
		return nil, err
	}
	localExplicit := ""
	if opts.ExplicitID != "" {
		localExplicit, err = t.stripSystem(opts.ExplicitID)
		if err != nil {
			return nil, err
		}
	}
	if _, ok := t.areas[rawParent]; ok {
		return t.addCategory(rawParent, cleanName, localExplicit, opts)
	}
	if _, ok := t.GetCategory(rawParent); ok {
		return t.addID(rawParent, cleanName, localExplicit, opts)
	}
	return nil, runtimeErr("Unknown parent area or category: '%s'", parent)
}

func (t *Taxonomy) addCategory(areaRange, cleanName, explicitNum string, opts MutateOptions) (CategoryRecord, error) {
	areaNode := mapGet(t.areasNode, areaRange)
	existingCats := mapGet(areaNode, "categories")

	m := areaRe.FindStringSubmatch(areaRange)
	if m == nil {
		return CategoryRecord{}, runtimeErr("Area '%s' is not a numeric NN-NN range", areaRange)
	}
	lo, _ := strconv.Atoi(m[1])
	hi, _ := strconv.Atoi(m[2])

	var catNum, catPrefix string
	if explicitNum != "" {
		catNum, catPrefix = normalizeCatKey(explicitNum)
		numInt, err := strconv.Atoi(catNum)
		if err != nil {
			return CategoryRecord{}, usageErr("Invalid category number '%s'", explicitNum)
		}
		if numInt < lo || numInt > hi {
			return CategoryRecord{}, usageErr("Category '%s' is outside area '%s'", explicitNum, areaRange)
		}
		if _, exists := t.categories[catPrefix]; exists {
			return CategoryRecord{}, runtimeErr("Category '%s' already exists", catPrefix)
		}
	} else {
		next, err := t.NextSlot(areaRange)
		if err != nil {
			return CategoryRecord{}, err
		}
		catNum, _ = t.stripSystem(next)
		catPrefix = catNum
	}

	keyNode := makeKeyNode(existingCats, catPrefix)
	cleanDesc := ""
	if opts.Description != nil {
		cleanDesc = strings.TrimSpace(*opts.Description)
	}

	if !opts.DryRun {
		catsMap := mapGet(areaNode, "categories")
		if catsMap == nil || catsMap.Kind != yaml.MappingNode {
			catsMap = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mapSet(areaNode, "categories", catsMap)
		}
		catMap := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		mapAppend(catMap, strNode("name"), strNode(cleanName))
		if cleanDesc != "" {
			mapAppend(catMap, strNode("description"), strNode(cleanDesc))
		}
		mapAppend(catsMap, keyNode, catMap)
		if err := t.Save(opts.Backup); err != nil {
			return CategoryRecord{}, err
		}
		if err := t.rebuildViews(); err != nil {
			return CategoryRecord{}, err
		}
		rec, _ := t.GetCategory(catPrefix)
		return rec, nil
	}

	areaRec := t.areas[areaRange]
	return CategoryRecord{
		AreaRange:       areaRange,
		AreaName:        areaRec.Name,
		RawKey:          keyNode.Value,
		CatNum:          catNum,
		CatPrefix:       catPrefix,
		Name:            cleanName,
		HasIDs:          false,
		Description:     cleanDesc,
		AreaDescription: areaRec.Description,
		System:          t.System,
	}, nil
}

func (t *Taxonomy) addID(category, cleanName, explicitID string, opts MutateOptions) (Entry, error) {
	catRec, catNode, err := t.findCategoryNode(category)
	if err != nil {
		return Entry{}, err
	}
	existingIDs := mapGet(catNode, "ids")

	var slotInt int
	if explicitID != "" {
		rawID := strings.TrimSpace(explicitID)
		var suffix string
		if strings.HasPrefix(rawID, catRec.CatPrefix+".") {
			suffix = rawID[len(catRec.CatPrefix)+1:]
		} else if !strings.Contains(rawID, ".") {
			suffix = rawID
		} else {
			return Entry{}, usageErr("Explicit ID '%s' does not belong to category '%s'", explicitID, catRec.CatPrefix)
		}
		n, convErr := strconv.Atoi(suffix)
		if convErr != nil || !isAllDigits(suffix) || n < 0 || n > 99 {
			return Entry{}, usageErr("Invalid ID slot '%s' (must be 00-99)", suffix)
		}
		slotInt = n
	} else {
		next, err := t.NextSlot(catRec.CatPrefix)
		if err != nil {
			return Entry{}, err
		}
		localNext, _ := t.stripSystem(next)
		parts := strings.Split(localNext, ".")
		slotInt, _ = strconv.Atoi(parts[len(parts)-1])
	}

	fullJD := fmt.Sprintf("%s.%02d", catRec.CatPrefix, slotInt)
	if existingIDs != nil && existingIDs.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(existingIDs.Content); i += 2 {
			if n, err := strconv.Atoi(strings.TrimSpace(existingIDs.Content[i].Value)); err == nil && n == slotInt {
				return Entry{}, runtimeErr("JD ID '%s' already exists", qualify(t.System, fullJD))
			}
		}
	}

	keyNode := makeSlotKeyNode(existingIDs, slotInt)
	cleanDesc := ""
	if opts.Description != nil {
		cleanDesc = strings.TrimSpace(*opts.Description)
	}

	if !opts.DryRun {
		idsMap := mapGet(catNode, "ids")
		if idsMap == nil || idsMap.Kind != yaml.MappingNode {
			idsMap = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mapSet(catNode, "ids", idsMap)
		}
		var valNode *yaml.Node
		if cleanDesc != "" {
			valNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			mapAppend(valNode, strNode("name"), strNode(cleanName))
			mapAppend(valNode, strNode("description"), strNode(cleanDesc))
		} else {
			valNode = strNode(cleanName)
		}
		mapAppend(idsMap, keyNode, valNode)
		if err := t.Save(opts.Backup); err != nil {
			return Entry{}, err
		}
		if err := t.rebuildViews(); err != nil {
			return Entry{}, err
		}
		created, _ := t.Get(fullJD)
		return created, nil
	}

	return Entry{
		JDID:            fullJD,
		Name:            cleanName,
		CatNum:          catRec.CatNum,
		CatPrefix:       catRec.CatPrefix,
		CatName:         catRec.Name,
		AreaRange:       catRec.AreaRange,
		AreaName:        catRec.AreaName,
		IsCategoryOnly:  false,
		Description:     cleanDesc,
		CatDescription:  catRec.Description,
		AreaDescription: catRec.AreaDescription,
		System:          t.System,
	}, nil
}

// EditOptions configures Edit.
type EditOptions struct {
	Name        *string
	Description *string
	DryRun      bool
	Backup      bool
}

// Edit updates the name and/or description of an area, category, or ID.
func (t *Taxonomy) Edit(target string, opts EditOptions) (any, error) {
	if opts.Name == nil && opts.Description == nil {
		return nil, usageErr("Provide --name, --desc, or both")
	}
	var cleanName *string
	if opts.Name != nil {
		s := strings.TrimSpace(*opts.Name)
		if s == "" {
			return nil, usageErr("Name cannot be empty")
		}
		cleanName = &s
	}
	var cleanDesc *string
	if opts.Description != nil {
		s := strings.TrimSpace(*opts.Description)
		cleanDesc = &s
	}
	raw, err := t.stripSystem(target)
	if err != nil {
		return nil, err
	}

	if area, ok := t.areas[raw]; ok {
		finalName := area.Name
		if cleanName != nil {
			finalName = *cleanName
		}
		finalDesc := area.Description
		if cleanDesc != nil {
			finalDesc = *cleanDesc
		}
		if !opts.DryRun {
			node := mapGet(t.areasNode, raw)
			mapSetScalar(node, "name", finalName)
			if cleanDesc != nil {
				if finalDesc != "" {
					setDescriptionAfterName(node, finalDesc)
				} else {
					mapDelete(node, "description")
				}
			}
			if err := t.Save(opts.Backup); err != nil {
				return nil, err
			}
			if err := t.rebuildViews(); err != nil {
				return nil, err
			}
			return t.areas[raw], nil
		}
		area.Name = finalName
		area.Description = finalDesc
		return area, nil
	}

	if cat, ok := t.GetCategory(raw); ok {
		_, catNode, err := t.findCategoryNode(cat.CatPrefix)
		if err != nil {
			return nil, err
		}
		finalName := cat.Name
		if cleanName != nil {
			finalName = *cleanName
		}
		finalDesc := cat.Description
		if cleanDesc != nil {
			finalDesc = *cleanDesc
		}
		if !opts.DryRun {
			mapSetScalar(catNode, "name", finalName)
			if cleanDesc != nil {
				if finalDesc != "" {
					setDescriptionAfterName(catNode, finalDesc)
				} else {
					mapDelete(catNode, "description")
				}
			}
			if err := t.Save(opts.Backup); err != nil {
				return nil, err
			}
			if err := t.rebuildViews(); err != nil {
				return nil, err
			}
			updated, _ := t.GetCategory(cat.CatPrefix)
			return updated, nil
		}
		cat.Name = finalName
		cat.Description = finalDesc
		return cat, nil
	}

	entry, ok := t.Get(raw)
	if !ok {
		return nil, runtimeErr("Unknown JD target: '%s'", target)
	}
	_, catNode, err := t.findCategoryNode(entry.CatPrefix)
	if err != nil {
		return nil, err
	}
	idsNode := mapGet(catNode, "ids")
	parts := strings.Split(entry.JDID, ".")
	slotStr := parts[len(parts)-1]
	idx := findSlotIndex(idsNode, slotStr)
	if idx < 0 {
		return nil, runtimeErr("Could not locate key for '%s'", target)
	}

	finalName := entry.Name
	if cleanName != nil {
		finalName = *cleanName
	}
	finalDesc := entry.Description
	if cleanDesc != nil {
		finalDesc = *cleanDesc
	}
	if !opts.DryRun {
		if finalDesc != "" {
			existing := idsNode.Content[idx+1]
			if existing.Kind == yaml.MappingNode {
				mapSetScalar(existing, "name", finalName)
				setDescriptionAfterName(existing, finalDesc)
			} else {
				val := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				mapAppend(val, strNode("name"), strNode(finalName))
				mapAppend(val, strNode("description"), strNode(finalDesc))
				idsNode.Content[idx+1] = val
			}
		} else {
			idsNode.Content[idx+1] = strNode(finalName)
		}
		if err := t.Save(opts.Backup); err != nil {
			return nil, err
		}
		if err := t.rebuildViews(); err != nil {
			return nil, err
		}
		updated, _ := t.Get(entry.JDID)
		return updated, nil
	}
	entry.Name = finalName
	entry.Description = finalDesc
	return entry, nil
}

// RemoveOptions configures Remove.
type RemoveOptions struct {
	Force  bool
	DryRun bool
	Backup bool
}

// Remove deletes an area, category, or leaf ID.
func (t *Taxonomy) Remove(target string, opts RemoveOptions) (any, error) {
	raw, err := t.stripSystem(target)
	if err != nil {
		return nil, err
	}

	if area, ok := t.areas[raw]; ok {
		areaNode := mapGet(t.areasNode, raw)
		cats := mapGet(areaNode, "categories")
		count := 0
		if cats != nil && cats.Kind == yaml.MappingNode {
			count = len(cats.Content) / 2
		}
		if count > 0 && !opts.Force {
			return nil, runtimeErr("Area '%s' has %d categories (pass --force to remove)", area.QualifiedRange(), count)
		}
		if !opts.DryRun {
			mapDelete(t.areasNode, raw)
			if err := t.Save(opts.Backup); err != nil {
				return nil, err
			}
			if err := t.rebuildViews(); err != nil {
				return nil, err
			}
		}
		return area, nil
	}

	if cat, ok := t.GetCategory(raw); ok {
		_, catNode, err := t.findCategoryNode(cat.CatPrefix)
		if err != nil {
			return nil, err
		}
		idsNode := mapGet(catNode, "ids")
		count := 0
		if idsNode != nil && idsNode.Kind == yaml.MappingNode {
			count = len(idsNode.Content) / 2
		}
		if count > 0 && !opts.Force {
			return nil, runtimeErr("Category '%s' has %d IDs (pass --force to remove)", cat.QualifiedPrefix(), count)
		}
		if !opts.DryRun {
			areaNode := mapGet(t.areasNode, cat.AreaRange)
			catsNode := mapGet(areaNode, "categories")
			mapDelete(catsNode, cat.RawKey)
			if err := t.Save(opts.Backup); err != nil {
				return nil, err
			}
			if err := t.rebuildViews(); err != nil {
				return nil, err
			}
		}
		return cat, nil
	}

	entry, ok := t.Get(raw)
	if !ok {
		return nil, runtimeErr("Unknown JD target: '%s'", target)
	}
	_, catNode, err := t.findCategoryNode(entry.CatPrefix)
	if err != nil {
		return nil, err
	}
	idsNode := mapGet(catNode, "ids")
	parts := strings.Split(entry.JDID, ".")
	slotStr := parts[len(parts)-1]
	idx := findSlotIndex(idsNode, slotStr)
	if idx < 0 {
		return nil, runtimeErr("Could not locate key for '%s'", target)
	}
	if !opts.DryRun {
		idsNode.Content = append(idsNode.Content[:idx], idsNode.Content[idx+2:]...)
		if len(idsNode.Content) == 0 {
			mapDelete(catNode, "ids")
		}
		if err := t.Save(opts.Backup); err != nil {
			return nil, err
		}
		if err := t.rebuildViews(); err != nil {
			return nil, err
		}
	}
	return entry, nil
}

// --- Pure text rendering ---

type scopedArea struct {
	Area AreaRecord
	Cats []CategoryRecord
}

func (t *Taxonomy) scopedAreas(scope string) ([]scopedArea, *Entry, error) {
	if strings.TrimSpace(scope) == "" {
		out := make([]scopedArea, 0, len(t.areaOrder))
		for _, aKey := range t.areaOrder {
			cats, _ := t.Categories(aKey)
			out = append(out, scopedArea{Area: t.areas[aKey], Cats: cats})
		}
		return out, nil, nil
	}
	raw, err := t.stripSystem(scope)
	if err != nil {
		return nil, nil, err
	}
	if raw == "" {
		return t.scopedAreas("")
	}
	if area, ok := t.areas[raw]; ok {
		cats, _ := t.Categories(raw)
		return []scopedArea{{Area: area, Cats: cats}}, nil, nil
	}
	if cat, ok := t.GetCategory(raw); ok {
		return []scopedArea{{Area: t.areas[cat.AreaRange], Cats: []CategoryRecord{cat}}}, nil, nil
	}
	if entry, ok := t.Get(raw); ok {
		cat, _ := t.GetCategory(entry.CatPrefix)
		return []scopedArea{{Area: t.areas[entry.AreaRange], Cats: []CategoryRecord{cat}}}, &entry, nil
	}
	return nil, nil, runtimeErr("Unknown scope: '%s'", scope)
}

func (t *Taxonomy) RenderIndented(scope string) (string, error) {
	groups, onlyEntry, err := t.scopedAreas(scope)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, g := range groups {
		aLine := g.Area.QualifiedRange() + " " + g.Area.Name
		if g.Area.Description != "" {
			aLine += " - " + g.Area.Description
		}
		lines = append(lines, aLine)
		for _, cat := range g.Cats {
			cLine := "  " + cat.QualifiedPrefix() + " " + cat.Name
			if cat.Description != "" {
				cLine += " - " + cat.Description
			}
			lines = append(lines, cLine)
			entries, _ := t.Entries(cat.CatPrefix)
			for _, e := range entries {
				if e.IsCategoryOnly {
					continue
				}
				if onlyEntry != nil && e.JDID != onlyEntry.JDID {
					continue
				}
				eLine := "    " + e.QualifiedID() + " " + e.Name
				if e.Description != "" {
					eLine += " - " + e.Description
				}
				lines = append(lines, eLine)
			}
		}
	}
	if len(lines) == 0 {
		return "", nil
	}
	return strings.Join(lines, "\n") + "\n", nil
}

func (t *Taxonomy) RenderMarkdown(scope string) (string, error) {
	groups, onlyEntry, err := t.scopedAreas(scope)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, g := range groups {
		lines = append(lines, "\n# "+g.Area.QualifiedRange()+" "+g.Area.Name)
		if g.Area.Description != "" {
			lines = append(lines, g.Area.Description)
		}
		for _, cat := range g.Cats {
			if cat.HasIDs {
				lines = append(lines, "## "+cat.QualifiedPrefix()+" "+cat.Name)
				if cat.Description != "" {
					lines = append(lines, cat.Description)
				}
				entries, _ := t.Entries(cat.CatPrefix)
				for _, e := range entries {
					if onlyEntry != nil && e.JDID != onlyEntry.JDID {
						continue
					}
					eLine := "- " + e.QualifiedID() + " " + e.Name
					if e.Description != "" {
						eLine += ": " + e.Description
					}
					lines = append(lines, eLine)
				}
			} else {
				cLine := "- " + cat.QualifiedPrefix() + " " + cat.Name
				if cat.Description != "" {
					cLine += ": " + cat.Description
				}
				lines = append(lines, cLine)
			}
		}
	}
	joined := strings.TrimSpace(strings.Join(lines, "\n"))
	if joined == "" {
		return "", nil
	}
	return joined + "\n", nil
}

// --- YAML AST helpers ---

func strNode(val string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: val}
}

func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func mapAppend(m, k, v *yaml.Node) {
	m.Content = append(m.Content, k, v)
}

func mapSet(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content, strNode(key), val)
}

func mapSetScalar(m *yaml.Node, key, val string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1].Kind = yaml.ScalarNode
			m.Content[i+1].Tag = "!!str"
			m.Content[i+1].Value = val
			return
		}
	}
	m.Content = append(m.Content, strNode(key), strNode(val))
}

func mapDelete(m *yaml.Node, key string) {
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

func setDescriptionAfterName(m *yaml.Node, desc string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "description" {
			m.Content[i+1].Kind = yaml.ScalarNode
			m.Content[i+1].Tag = "!!str"
			m.Content[i+1].Value = desc
			return
		}
	}
	insertAt := 0
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "name" {
			insertAt = i + 2
			break
		}
	}
	pair := []*yaml.Node{strNode("description"), strNode(desc)}
	m.Content = append(m.Content[:insertAt], append(pair, m.Content[insertAt:]...)...)
}

func findSlotIndex(idsNode *yaml.Node, slotStr string) int {
	if idsNode == nil || idsNode.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(idsNode.Content); i += 2 {
		if pad2(strings.TrimSpace(idsNode.Content[i].Value)) == slotStr {
			return i
		}
	}
	return -1
}

func makeKeyNode(existing *yaml.Node, catPrefix string) *yaml.Node {
	if strings.Contains(catPrefix, ".") {
		return strNode(catPrefix)
	}
	useStr := false
	useQuoted := false
	if existing != nil && existing.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(existing.Content); i += 2 {
			k := existing.Content[i]
			if k.Tag == "!!str" && !strings.Contains(k.Value, ".") {
				useStr = true
				if k.Style == yaml.DoubleQuotedStyle {
					useQuoted = true
				}
			}
		}
	}
	if useQuoted {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: catPrefix, Style: yaml.DoubleQuotedStyle}
	}
	if useStr {
		return strNode(catPrefix)
	}
	n, err := strconv.Atoi(catPrefix)
	if err == nil {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(n)}
	}
	return strNode(catPrefix)
}

func makeSlotKeyNode(existing *yaml.Node, slot int) *yaml.Node {
	useQuoted := false
	usePadded := false
	if existing != nil && existing.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(existing.Content); i += 2 {
			k := existing.Content[i]
			if k.Style == yaml.DoubleQuotedStyle {
				useQuoted = true
				usePadded = true
			} else if len(k.Value) >= 2 && k.Value[0] == '0' {
				usePadded = true
			}
		}
	}
	if useQuoted {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: fmt.Sprintf("%02d", slot), Style: yaml.DoubleQuotedStyle}
	}
	if usePadded {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: fmt.Sprintf("%02d", slot)}
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(slot)}
}

func normalizeCatKey(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '.'); idx >= 0 {
		head, tail := s[:idx], s[idx+1:]
		num := head
		if isAllDigits(head) {
			num = pad2(head)
		}
		return num, num + "." + tail
	}
	if isAllDigits(s) {
		p := pad2(s)
		return p, p
	}
	return s, s
}

func pad2(s string) string {
	if len(s) == 1 && s[0] >= '0' && s[0] <= '9' {
		return "0" + s
	}
	return s
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
