package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var (
	skillNameRe   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	allowedFields = map[string]bool{
		"name":          true,
		"description":   true,
		"license":       true,
		"compatibility": true,
		"metadata":      true,
		"allowed-tools": true,
	}
)

func skillDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "skills", "johnny-decimal")
}

func TestAgentSkillMatchesSpecAndCLISkillFlag(t *testing.T) {
	dir := skillDir(t)
	skillPath := filepath.Join(dir, "SKILL.md")
	rawBytes, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("missing SKILL.md: %v", err)
	}
	text := string(rawBytes)
	if !strings.HasPrefix(text, "---\n") {
		t.Fatal("SKILL.md must start with YAML frontmatter")
	}
	parts := strings.SplitN(text[4:], "\n---", 2)
	if len(parts) != 2 {
		t.Fatal("SKILL.md frontmatter missing closing ---")
	}

	var fm map[string]any
	if err := yaml.Unmarshal([]byte(parts[0]), &fm); err != nil {
		t.Fatalf("invalid frontmatter YAML: %v", err)
	}
	for k := range fm {
		if !allowedFields[k] {
			t.Fatalf("unexpected frontmatter key: %q", k)
		}
	}

	name, ok := fm["name"].(string)
	if !ok || len(name) == 0 || len(name) > 64 || !skillNameRe.MatchString(name) {
		t.Fatalf("invalid skill name: %v", fm["name"])
	}
	if name != filepath.Base(dir) {
		t.Fatalf("skill name %q must match directory %q", name, filepath.Base(dir))
	}

	desc, ok := fm["description"].(string)
	if !ok || len(strings.TrimSpace(desc)) == 0 || len(strings.TrimSpace(desc)) > 1024 {
		t.Fatalf("invalid description: %v", fm["description"])
	}
	if compatRaw, exists := fm["compatibility"]; exists {
		compat, ok := compatRaw.(string)
		if !ok || len(strings.TrimSpace(compat)) == 0 || len(strings.TrimSpace(compat)) > 500 {
			t.Fatalf("invalid compatibility: %v", compatRaw)
		}
	}
	if metaRaw, exists := fm["metadata"]; exists {
		meta, ok := metaRaw.(map[string]any)
		if !ok {
			t.Fatalf("metadata must be a mapping, got %T", metaRaw)
		}
		for k, v := range meta {
			if _, isStr := v.(string); !isStr {
				t.Fatalf("metadata[%q] must be a string, got %T", k, v)
			}
		}
	}
	if strings.TrimSpace(parts[1]) == "" {
		t.Fatal("SKILL.md body cannot be empty")
	}

	// Verify jd --skill prints exact bundled SKILL.md to stdout
	code, out, errOut := runCLI([]string{"--skill"}, "")
	if code != 0 || errOut != "" || out != text {
		t.Fatalf("jd --skill mismatch: code=%d err=%q", code, errOut)
	}
}
