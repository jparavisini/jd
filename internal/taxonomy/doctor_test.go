package taxonomy_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jparavisini/jd/internal/cli"
)

func runDoctorCLI(argv []string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := cli.Run(argv, strings.NewReader(""), &out, &errOut, "0.2.0-test")
	return code, out.String(), errOut.String()
}

func TestDoctorCleanAndNestedSystemExcluded(t *testing.T) {
	tmp := t.TempDir()
	pRoot := filepath.Join(tmp, "files")
	eRoot := filepath.Join(pRoot, "E01_eikon")

	pIdx := filepath.Join(pRoot, "00-09_admin", "00_index", "index.yaml")
	eIdx := filepath.Join(eRoot, "00-09_admin", "00_index", "index.yaml")

	pYAML := `areas:
  00-09:
    name: admin
    description: System admin
    categories:
      "00":
        name: index
        description: JDex files
  10-19:
    name: personal
    description: Personal area
    categories:
      "11":
        name: notes
        description: Notes category
        ids:
          "01":
            name: journal
            description: Daily journal
`
	eYAML := `areas:
  00-09:
    name: admin
    description: Eikon admin
    categories:
      "00":
        name: index
        description: E01 index
`
	for _, dir := range []string{
		filepath.Join(pRoot, "00-09_admin", "00_index"),
		filepath.Join(pRoot, "10-19_personal", "11_notes", "11.01_journal"),
		filepath.Join(eRoot, "00-09_admin", "00_index"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(pIdx, []byte(pYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eIdx, []byte(eYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	// Agent-home allowlisted files should NOT trigger loose_file
	for _, f := range []string{
		filepath.Join(pRoot, "10-19_personal", "CLAUDE.md"),
		filepath.Join(pRoot, "10-19_personal", "dashboard.md"),
		filepath.Join(pRoot, "10-19_personal", "11_notes", "AGENTS.md"),
		// Zero-ID category can hold arbitrary files
		filepath.Join(pRoot, "00-09_admin", "00_index", "00.00_index.md"),
	} {
		if err := os.WriteFile(f, []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cfg := filepath.Join(tmp, "config.yaml")
	cfgYAML := "default: P01\nseparator: \"_\"\nsystems:\n  P01:\n    name: personal\n    root: " + pRoot + "\n    index: " + pIdx + "\n  E01:\n    name: eikon\n    root: " + eRoot + "\n    index: " + eIdx + "\n"
	if err := os.WriteFile(cfg, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runDoctorCLI([]string{"doctor", "--all", "--strict", "--json", "--config", cfg})
	if code != 0 || errOut != "" {
		t.Fatalf("expected clean doctor, got code=%d err=%q out=%s", code, errOut, out)
	}
	var payload struct {
		OK      bool `json:"ok"`
		Summary struct {
			Errors   int `json:"errors"`
			Warnings int `json:"warnings"`
			Info     int `json:"info"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("bad json: %v\n%s", err, out)
	}
	if !payload.OK || payload.Summary.Errors != 0 || payload.Summary.Warnings != 0 || payload.Summary.Info != 0 {
		t.Fatalf("expected all zeros, got %+v\n%s", payload, out)
	}
}

func TestDoctorDetectsDriftCollisionsConflictsArtifactsAndLooseFiles(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "vault")
	idx := filepath.Join(root, "00-09_admin", "00_index", "index.yaml")

	yamlText := `areas:
  00-09:
    name: admin
    description: Admin
    categories:
      "00":
        name: index
        description: Index
      "01":
        name: inbox
        description: Inbox
        ids:
          "02":
            name: app data
      "01.meta":
        name: metadata
        description: Metadata
        ids:
          "02":
            name: process docs
            description: Docs
  10-19:
    name: work
    description: Work
    categories:
      "11":
        name: projects
        description: Projects
        ids:
          "01":
            name: alpha
            description: Alpha
          "02":
            name: missing_one
            description: Missing on disk
`
	for _, dir := range []string{
		filepath.Join(root, "00-09_admin", "00_index"),
		filepath.Join(root, "00-09_admin", "01_inbox", "01.02_app_data"),
		filepath.Join(root, "00-09_admin", "01_metadata", "01.02_process_docs"),
		filepath.Join(root, "10-19_work", "11_projects", "11.01_alpha"),
		filepath.Join(root, "10-19_work", "11_projects", "11.01_alpha-copy"),
		filepath.Join(root, "10-19_work", "11_projects", "11.01_alpha", "node_modules", "pkg"),
		filepath.Join(root, "10-19_work", "11_projects", "11.01_alpha", ".stversions"),
		filepath.Join(root, "stray_root_dir"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(idx, []byte(yamlText), 0o644); err != nil {
		t.Fatal(err)
	}
	// Loose non-allowlisted file in area root
	if err := os.WriteFile(filepath.Join(root, "10-19_work", "stray.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Sync conflict file (should be caught) + one inside .stversions (should be ignored)
	if err := os.WriteFile(filepath.Join(root, "10-19_work", "11_projects", "11.01_alpha", "note.sync-conflict-20260331.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "10-19_work", "11_projects", "11.01_alpha", ".stversions", "old.sync-conflict-20260331.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runDoctorCLI([]string{"doctor", "--json", "--index", idx, "--root", root, "--separator", "_"})
	if code != 1 || errOut != "" {
		t.Fatalf("expected exit 1 with json findings, got code=%d err=%q out=%s", code, errOut, out)
	}
	var payload struct {
		OK       bool `json:"ok"`
		Findings []struct {
			Severity string `json:"severity"`
			Check    string `json:"check"`
			Path     string `json:"path"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("bad json: %v\n%s", err, out)
	}
	if payload.OK {
		t.Fatalf("expected ok=false")
	}
	checks := map[string]int{}
	for _, f := range payload.Findings {
		checks[f.Check]++
		if strings.Contains(f.Path, ".stversions") {
			t.Fatalf(".stversions should have been skipped: %+v", f)
		}
	}
	for _, want := range []string{"id_collision", "missing_dir", "unindexed_dir", "loose_file", "sync_conflict", "build_artifact", "missing_description"} {
		if checks[want] == 0 {
			t.Errorf("expected check %q to fire, got checks=%v\n%s", want, checks, out)
		}
	}
	// Expect 2 id_collision errors: 01.02 (YAML suffix collision) and 11.01 (disk duplicate prefix)
	if checks["id_collision"] != 2 {
		t.Errorf("expected 2 id_collision findings, got %d\n%s", checks["id_collision"], out)
	}
}
