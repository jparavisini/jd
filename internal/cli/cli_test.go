package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func examplesDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "examples")
}

func copyExample(t *testing.T, name, dstDir, dstName string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(examplesDir(t), name))
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dstDir, dstName)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dst
}

func runCLI(argv []string, stdin string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := Run(argv, strings.NewReader(stdin), &out, &errOut, "0.1.0-test")
	return code, out.String(), errOut.String()
}

func TestGlobalFlagsBeforeAndAfterSubcommand(t *testing.T) {
	tmp := t.TempDir()
	idx := copyExample(t, "index.yaml", tmp, "index.yaml")

	c1, o1, e1 := runCLI([]string{"--json", "ls", "10-19", "--index", idx}, "")
	c2, o2, e2 := runCLI([]string{"ls", "10-19", "--json", "--index", idx}, "")
	if c1 != 0 || c2 != 0 || e1 != "" || e2 != "" || o1 != o2 {
		t.Fatalf("flags before/after diverged: (%d,%q,%q) vs (%d,%q,%q)", c1, o1, e1, c2, o2, e2)
	}
}

func TestUnixPipesAddToPathAndLsToPathNull(t *testing.T) {
	tmp := t.TempDir()
	idx := copyExample(t, "index.yaml", tmp, "index.yaml")
	root := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCLI([]string{"add", "12", "utility bills", "--plain", "--index", idx, "--root", root}, "")
	if code != 0 || errOut != "" || strings.TrimSpace(out) != "12.01" {
		t.Fatalf("add failed: %d, %q, %q", code, out, errOut)
	}

	code, pathOut, errOut := runCLI([]string{"path", "--index", idx, "--root", root}, out)
	if code != 0 || errOut != "" {
		t.Fatalf("path pipe failed: %d, %q, %q", code, pathOut, errOut)
	}
	resolved := strings.TrimSpace(pathOut)
	want := filepath.Join(root, "10-19 finance", "12 receipts", "12.01 utility bills")
	if resolved != want {
		t.Fatalf("path = %q; want %q", resolved, want)
	}
	if err := os.MkdirAll(resolved, 0o755); err != nil {
		t.Fatal(err)
	}

	code, lsOut, _ := runCLI([]string{"ls", "--plain", "--index", idx, "--root", root}, "")
	if code != 0 || !strings.Contains(lsOut, "12.01\tutility bills\t12\t10-19\t") {
		t.Fatalf("unexpected lsOut:\n%s", lsOut)
	}

	code, missingOut, errOut := runCLI([]string{"path", "--missing", "-0", "--index", idx, "--root", root}, lsOut)
	if code != 0 || errOut != "" {
		t.Fatalf("path --missing -0 failed: %d, %q", code, errOut)
	}
	var paths []string
	for _, p := range strings.Split(missingOut, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	for _, p := range paths {
		if p == resolved {
			t.Fatalf("existing dir %q appeared in --missing", resolved)
		}
	}
	if !strings.Contains(missingOut, "11.01 checking") {
		t.Fatalf("expected 11.01 checking in missing paths, got %q", missingOut)
	}
}

func TestStdinIndexFilterAndMarkdownRender(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(examplesDir(t), "index.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI([]string{"--index", "-", "ls", "10-19", "--format", "markdown"}, string(data))
	if code != 0 || errOut != "" {
		t.Fatalf("stdin ls failed: %d, %q", code, errOut)
	}
	if !strings.Contains(out, "# 10-19 finance") || !strings.Contains(out, "- 11.01 checking") || strings.Contains(out, "20-29") {
		t.Fatalf("unexpected markdown:\n%s", out)
	}
}

func TestErrorsToStderrEvenWithJSONAndExitCodes(t *testing.T) {
	tmp := t.TempDir()
	idx := copyExample(t, "index.yaml", tmp, "index.yaml")

	// Runtime error (exit 1) with --json keeps stdout empty
	code, out, errOut := runCLI([]string{"path", "99.99", "--json", "--index", idx}, "")
	if code != 1 || out != "" {
		t.Fatalf("expected exit 1 + empty stdout, got %d, %q, %q", code, out, errOut)
	}
	var errJSON map[string]string
	if err := json.Unmarshal([]byte(errOut), &errJSON); err != nil || !strings.Contains(errJSON["error"], "Unknown JD target") {
		t.Fatalf("unexpected JSON stderr: %q", errOut)
	}

	// Usage errors (exit 2)
	code, out, errOut = runCLI([]string{"ls", "--areas", "--categories", "--index", idx}, "")
	if code != 2 || out != "" || !strings.Contains(errOut, "cannot be used together") {
		t.Fatalf("expected exit 2 for conflicting flags, got %d, %q, %q", code, out, errOut)
	}
	code, out, errOut = runCLI([]string{"add", "11", "   ", "--index", idx}, "")
	if code != 2 || out != "" || !strings.Contains(errOut, "empty") {
		t.Fatalf("expected exit 2 for empty name, got %d, %q, %q", code, out, errOut)
	}
}

func TestQuietDoubleDashAndJSONCRUD(t *testing.T) {
	tmp := t.TempDir()
	idx := copyExample(t, "index.yaml", tmp, "index.yaml")

	code, out, errOut := runCLI([]string{"ls", "-q", "--index", idx}, "")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("expected silent exit 0, got %d, %q, %q", code, out, errOut)
	}

	code, out, errOut = runCLI([]string{"add", "--index", idx, "--json", "--", "11", "-weird-name"}, "")
	if code != 0 || errOut != "" {
		t.Fatalf("double-dash add failed: %d, %q", code, errOut)
	}
	var addRes map[string]any
	if err := json.Unmarshal([]byte(out), &addRes); err != nil {
		t.Fatal(err)
	}
	if addRes["added"].(map[string]any)["name"] != "-weird-name" || addRes["index"] != idx {
		t.Fatalf("unexpected add JSON: %s", out)
	}

	// Full CRUD cycle on area + description edit
	code, out, _ = runCLI([]string{"add", "--area", "30-39", "archive", "--desc", "cold records", "--json", "--index", idx}, "")
	if code != 0 || !strings.Contains(out, `"area": "30-39"`) {
		t.Fatalf("add area failed: %d, %s", code, out)
	}
	code, out, _ = runCLI([]string{"next", "30-39", "--json", "--index", idx}, "")
	if code != 0 || !strings.Contains(out, `"next": "30"`) {
		t.Fatalf("next failed: %d, %s", code, out)
	}
	code, out, _ = runCLI([]string{"edit", "30-39", "--name", "cold storage", "--json", "--index", idx}, "")
	if code != 0 || !strings.Contains(out, `"name": "cold storage"`) || !strings.Contains(out, idx) {
		t.Fatalf("edit failed: %d, %s", code, out)
	}
	code, out, errOut = runCLI([]string{"edit", "30-39", "--index", idx}, "")
	if code != 2 || out != "" || !strings.Contains(errOut, "Provide --name") {
		t.Fatalf("expected exit 2 on bare edit, got %d, %q, %q", code, out, errOut)
	}
	code, out, _ = runCLI([]string{"rm", "30-39", "--json", "--index", idx}, "")
	if code != 0 || !strings.Contains(out, `"area": "30-39"`) || !strings.Contains(out, idx) {
		t.Fatalf("rm failed: %d, %s", code, out)
	}
}

func TestMultiSystemPipelinesAndRouting(t *testing.T) {
	t.Setenv("JD_INDEX", "")
	t.Setenv("JD_ROOT", "")
	t.Setenv("JD_SYSTEM", "")
	tmp := t.TempDir()
	homeRoot := filepath.Join(tmp, "home")
	workRoot := filepath.Join(tmp, "work")
	homeIdx := copyExample(t, "index.yaml", homeRoot, "index.yaml")
	workIdx := copyExample(t, "work.yaml", workRoot, "jd.yaml")
	cfg := filepath.Join(tmp, "config.yaml")
	cfgYAML := "default: H01\nseparator: \" \"\nsystems:\n  H01:\n    name: home\n    root: \"" + homeRoot + "\"\n    index: \"" + homeIdx + "\"\n  W01:\n    name: work\n    root: \"" + workRoot + "\"\n    index: \"" + workIdx + "\"\n    separator: \"_\"\n"
	if err := os.WriteFile(cfg, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// ls --systems
	code, out, errOut := runCLI([]string{"ls", "--systems", "--json", "--config", cfg}, "")
	if code != 0 || errOut != "" || !strings.Contains(out, `"system": "H01"`) || !strings.Contains(out, `"system": "W01"`) {
		t.Fatalf("ls --systems failed: %d, %s, %s", code, out, errOut)
	}

	// Cross-system search --all
	code, out, errOut = runCLI([]string{"search", "tax", "--all", "--plain", "--config", cfg}, "")
	if code != 0 || errOut != "" || !strings.Contains(out, "W01.91.10\t2025 corporate taxes") {
		t.Fatalf("search --all failed: %d, %q, %q", code, out, errOut)
	}

	// ls --all | path --missing -0 resolves paths across BOTH roots with per-system separators
	code, lsAll, _ := runCLI([]string{"ls", "--all", "--plain", "--config", cfg}, "")
	if code != 0 || !strings.Contains(lsAll, "H01.11.01\tchecking") || !strings.Contains(lsAll, "W01.11.01\tacme corp") {
		t.Fatalf("ls --all failed: %d, %q", code, lsAll)
	}
	code, missing, errOut := runCLI([]string{"path", "--missing", "-0", "--config", cfg}, lsAll)
	if code != 0 || errOut != "" {
		t.Fatalf("path --missing -0 failed: %d, %q", code, errOut)
	}
	if !strings.Contains(missing, filepath.Join(homeRoot, "10-19 finance", "11 banking", "11.01 checking")) ||
		!strings.Contains(missing, filepath.Join(workRoot, "10-19_clients", "11_active", "11.01_acme_corp")) {
		t.Fatalf("missing paths did not span both systems: %q", missing)
	}

	// Prefix-routed add -> pipe into path
	code, addedID, errOut := runCLI([]string{"add", "W01.11", "initech", "--desc", "discovery audit", "--plain", "--config", cfg}, "")
	if code != 0 || errOut != "" || strings.TrimSpace(addedID) != "W01.11.03" {
		t.Fatalf("add W01.11 failed: %d, %q, %q", code, addedID, errOut)
	}
	code, newPath, errOut := runCLI([]string{"path", "--config", cfg}, addedID)
	if code != 0 || errOut != "" || strings.TrimSpace(newPath) != filepath.Join(workRoot, "10-19_clients", "11_active", "11.03_initech") {
		t.Fatalf("path for new W01 ID failed: %d, %q, %q", code, newPath, errOut)
	}

	// Prefixed leaf folder on disk is matched by path
	prefixedDir := filepath.Join(workRoot, "10-19_clients", "11_active", "W01.11.01_acme_corp")
	if err := os.MkdirAll(prefixedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runCLI([]string{"path", "W01.11.01", "--json", "--config", cfg}, "")
	if code != 0 || !strings.Contains(out, `"exists": true`) || !strings.Contains(out, prefixedDir) {
		t.Fatalf("prefixed leaf path failed: %d, %s", code, out)
	}

	// System root path
	code, out, _ = runCLI([]string{"path", "W01", "--plain", "--config", cfg}, "")
	if code != 0 || strings.TrimSpace(out) != workRoot {
		t.Fatalf("path W01 = %q; want %q", out, workRoot)
	}

	// Render markdown across all systems
	code, mdAll, _ := runCLI([]string{"ls", "--all", "--format", "markdown", "--config", cfg}, "")
	if code != 0 || !strings.Contains(mdAll, "# H01.10-19 finance") || !strings.Contains(mdAll, "- W01.11.03 initech: discovery audit") {
		t.Fatalf("ls --all markdown failed:\n%s", mdAll)
	}

	// Conflicting --all flags exit 2
	code, out, _ = runCLI([]string{"search", "tax", "--all", "--system", "W01", "--config", cfg}, "")
	if code != 2 || out != "" {
		t.Fatalf("expected exit 2 for --all + --system, got %d", code)
	}
	code, out, _ = runCLI([]string{"ls", "W01", "--all", "--config", cfg}, "")
	if code != 2 || out != "" {
		t.Fatalf("expected exit 2 for --all + scope, got %d", code)
	}
}
