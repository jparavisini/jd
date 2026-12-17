package taxonomy

import (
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
	src := filepath.Join(examplesDir(t), name)
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read example %s: %v", src, err)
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

func strPtr(s string) *string { return &s }

func TestResolveConfigPrecedenceAndFailClosedRoot(t *testing.T) {
	t.Setenv("JD_CONFIG", "")
	t.Setenv("JD_INDEX", "")
	t.Setenv("JD_ROOT", "")
	t.Setenv("JD_SEPARATOR", "")
	t.Setenv("JD_SYSTEM", "")
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))

	vault := filepath.Join(tmp, "docs")
	idx := copyExample(t, "index.yaml", vault, "jd.yaml")
	nested := filepath.Join(vault, "10-19 Finance", "11 Banking")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}

	// Upward directory walk finds jd.yaml
	cfg, err := ResolveConfig(ResolveOptions{CWD: nested})
	if err != nil {
		t.Fatalf("ResolveConfig upward walk: %v", err)
	}
	if cfg.Index != idx || cfg.Root != vault || cfg.Separator != " " {
		t.Fatalf("unexpected upward config: %+v", cfg)
	}

	// Explicit --root without an index checks only inside that directory
	emptyRoot := filepath.Join(tmp, "empty_root")
	if err := os.MkdirAll(emptyRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgEmpty, err := ResolveConfig(ResolveOptions{RootOverride: emptyRoot, CWD: nested})
	if err != nil {
		t.Fatalf("ResolveConfig empty root: %v", err)
	}
	if cfgEmpty.Index != "" || cfgEmpty.Root != emptyRoot {
		t.Fatalf("expected fail-closed empty index, got %+v", cfgEmpty)
	}

	// XDG config file overrides upward walk and configures separator
	xdgCfg := filepath.Join(tmp, "xdg", "jd", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(xdgCfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xdgCfg, []byte("root: \""+vault+"\"\nindex: \""+idx+"\"\nseparator: \"_\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgXDG, err := ResolveConfig(ResolveOptions{CWD: emptyRoot})
	if err != nil {
		t.Fatalf("ResolveConfig XDG: %v", err)
	}
	if cfgXDG.Index != idx || cfgXDG.Separator != "_" {
		t.Fatalf("unexpected XDG config: %+v", cfgXDG)
	}
}

func TestLoadQueriesAndUnknownScopeFails(t *testing.T) {
	tmp := t.TempDir()
	idx := copyExample(t, "index.yaml", tmp, "index.yaml")
	tax, err := LoadFile(idx, LoadOptions{Root: tmp})
	if err != nil {
		t.Fatal(err)
	}

	e12, ok := tax.Get("12")
	if !ok || !e12.IsCategoryOnly {
		t.Fatalf("expected category-only entry 12, got %+v (%v)", e12, ok)
	}
	eWeb, ok := tax.Get("21.web.01")
	if !ok || eWeb.Name != "design" {
		t.Fatalf("expected 21.web.01 design, got %+v (%v)", eWeb, ok)
	}

	for scope, want := range map[string]string{"10-19": "10", "11": "11.03", "12": "12.01"} {
		got, err := tax.NextSlot(scope)
		if err != nil || got != want {
			t.Fatalf("NextSlot(%q) = %q, %v; want %q", scope, got, err, want)
		}
	}

	if _, err := tax.Entries("99"); err == nil || !strings.Contains(err.Error(), "Unknown scope") {
		t.Fatalf("expected unknown scope error for Entries(99), got %v", err)
	}
	if _, err := tax.Categories("90-99"); err == nil || !strings.Contains(err.Error(), "Unknown scope") {
		t.Fatalf("expected unknown scope error for Categories(90-99), got %v", err)
	}
}

func TestAddEditRemovePreserveCommentsAndDryRunIsPure(t *testing.T) {
	tmp := t.TempDir()
	idx := copyExample(t, "index.yaml", tmp, "index.yaml")
	tax, err := LoadFile(idx, LoadOptions{Root: tmp})
	if err != nil {
		t.Fatal(err)
	}

	// Dry-run on ID-less category must not mutate YAML or in-memory state
	preview, err := tax.Add("12", "utility bills", MutateOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if preview.(Entry).JDID != "12.01" {
		t.Fatalf("expected 12.01, got %+v", preview)
	}
	if _, ok := tax.Get("12.01"); ok {
		t.Fatal("dry-run mutated in-memory entries")
	}

	// Real mutations
	area, err := tax.AddArea("30-39", "archive", MutateOptions{})
	if err != nil || area.AreaRange != "30-39" {
		t.Fatalf("AddArea: %+v, %v", area, err)
	}
	catAny, err := tax.Add("30-39", "legacy", MutateOptions{ExplicitID: "31"})
	if err != nil || catAny.(CategoryRecord).CatPrefix != "31" {
		t.Fatalf("Add category: %+v, %v", catAny, err)
	}
	leafAny, err := tax.Add("12", "utility bills", MutateOptions{})
	if err != nil || leafAny.(Entry).JDID != "12.01" {
		t.Fatalf("Add leaf: %+v, %v", leafAny, err)
	}
	if _, err := tax.Add("11", "taxes", MutateOptions{ExplicitID: "11.09"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tax.Add("11", "dup", MutateOptions{ExplicitID: "11.09"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
	if _, err := tax.Add("11", "bad", MutateOptions{ExplicitID: "nope"}); err == nil {
		t.Fatal("expected invalid ID slot error")
	}

	// Edit leaf, category, and area
	if u, err := tax.Edit("11.09", EditOptions{Name: strPtr("annual taxes")}); err != nil || u.(Entry).Name != "annual taxes" {
		t.Fatalf("Edit leaf: %+v, %v", u, err)
	}
	if u, err := tax.Edit("31", EditOptions{Name: strPtr("old files")}); err != nil || u.(CategoryRecord).Name != "old files" {
		t.Fatalf("Edit cat: %+v, %v", u, err)
	}
	if u, err := tax.Edit("30-39", EditOptions{Name: strPtr("cold storage")}); err != nil || u.(AreaRecord).Name != "cold storage" {
		t.Fatalf("Edit area: %+v, %v", u, err)
	}

	// Remove non-empty category fails without --force
	if _, err := tax.Remove("11", RemoveOptions{}); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected --force error, got %v", err)
	}

	if _, err := tax.Remove("12.01", RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if e12, ok := tax.Get("12"); !ok || !e12.IsCategoryOnly {
		t.Fatalf("expected 12 to return to category-only after removing 12.01")
	}
	if _, err := tax.Remove("30-39", RemoveOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := tax.GetArea("30-39"); ok {
		t.Fatal("expected 30-39 to be removed")
	}

	// Comments survive edits; .bak is written only with Backup: true
	saved, err := os.ReadFile(idx)
	if err != nil {
		t.Fatal(err)
	}
	text := string(saved)
	if !strings.Contains(text, "# Example Johnny.Decimal taxonomy") || !strings.Contains(text, "# Category without leaf IDs") {
		t.Fatalf("comments lost in saved YAML:\n%s", text)
	}
	if _, err := os.Stat(idx + ".bak"); err == nil {
		t.Fatal("unexpected .bak file created without Backup=true")
	}
}

func TestResolvePathHandlesSeparatorsAndSuffixedDiskLayout(t *testing.T) {
	tmp := t.TempDir()
	idx := copyExample(t, "index.yaml", tmp, "index.yaml")
	root := filepath.Join(tmp, "vault")
	for _, p := range []string{
		filepath.Join(root, "10-19 Finance", "11 Banking"),
		filepath.Join(root, "20-29_projects", "21_other"),
		filepath.Join(root, "20-29_projects", "21_website", "21.01_design"),
	} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	taxSpace, err := LoadFile(idx, LoadOptions{Root: root, Separator: " "})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := taxSpace.ResolvePath("11.01", ""); err != nil || got != filepath.Join(root, "10-19 Finance", "11 Banking", "11.01 checking") {
		t.Fatalf("ResolvePath(11.01) = %q, %v", got, err)
	}
	if got, err := taxSpace.ResolvePath("21.web.01", ""); err != nil || got != filepath.Join(root, "20-29_projects", "21_website", "21.01_design") {
		t.Fatalf("ResolvePath(21.web.01) = %q, %v", got, err)
	}

	taxUnder, err := LoadFile(idx, LoadOptions{Root: root, Separator: "_"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := taxUnder.ResolvePath("11.01", ""); err != nil || got != filepath.Join(root, "10-19 Finance", "11 Banking", "11.01_checking") {
		t.Fatalf("ResolvePath(11.01 _) = %q, %v", got, err)
	}
	if got, err := taxUnder.ResolvePath("12", ""); err != nil || got != filepath.Join(root, "10-19 Finance", "12_receipts") {
		t.Fatalf("ResolvePath(12 _) = %q, %v", got, err)
	}
}

func TestDescriptionsSearchRankingAndRendering(t *testing.T) {
	tmp := t.TempDir()
	idx := copyExample(t, "index.yaml", tmp, "index.yaml")
	tax, err := LoadFile(idx, LoadOptions{Root: tmp})
	if err != nil {
		t.Fatal(err)
	}

	// Rendering whole & scoped
	indented, err := tax.RenderIndented("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(indented, "10-19 finance - personal money, accounts, and tax filings\n  11 banking\n    11.01 checking\n") {
		t.Fatalf("unexpected indented output:\n%s", indented)
	}
	mdScoped, err := tax.RenderMarkdown("10-19")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mdScoped, "# 10-19 finance\npersonal money, accounts, and tax filings") ||
		!strings.Contains(mdScoped, "- 11.02 savings: high-yield savings, CDs, APY, 1099-INT") ||
		strings.Contains(mdScoped, "20-29") {
		t.Fatalf("unexpected scoped markdown:\n%s", mdScoped)
	}

	// Description search, partial multi-word query, and typo tolerance
	for q, wantID := range map[string]string{
		"1099-INT":                 "11.02",
		"bank checking statements": "11.01",
		"savigns":                  "11.02",
	} {
		hits, err := tax.Search(q, 5)
		if err != nil || len(hits) == 0 || hits[0].JDID != wantID {
			t.Fatalf("Search(%q) = %+v, %v; want top %s", q, hits, err, wantID)
		}
	}

	// Category description inserted right after name (before ids)
	if _, err := tax.Edit("11", EditOptions{Description: strPtr("checking, savings, wire transfers")}); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(idx)
	if !strings.Contains(string(saved), "name: banking\n        description: checking, savings, wire transfers\n        ids:") {
		t.Fatalf("description not inserted after name:\n%s", string(saved))
	}

	// Whole-word/plural match in description beats word-prefix/mid-word substrings
	if _, err := tax.Add("20-29", "career", MutateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := tax.Add("11", "mastercard", MutateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := tax.Add("20-29", "automotive", MutateOptions{Description: strPtr("cars, vehicles, maintenance")}); err != nil {
		t.Fatal(err)
	}
	carHits, err := tax.Search("car", 5)
	if err != nil || len(carHits) == 0 || carHits[0].Name != "automotive" {
		t.Fatalf("Search(car) top = %+v, %v; want automotive", carHits, err)
	}

	// Entry description outranks parent category description
	if _, err := tax.Edit("11.02", EditOptions{Description: strPtr("wire transfers, international routing")}); err != nil {
		t.Fatal(err)
	}
	wireHits, err := tax.Search("wire", 5)
	if err != nil || len(wireHits) == 0 || wireHits[0].JDID != "11.02" {
		t.Fatalf("Search(wire) top = %+v, %v; want 11.02", wireHits, err)
	}

	// Clear description collapses ID mapping back to plain scalar
	if _, err := tax.Edit("11.01", EditOptions{Description: strPtr("direct deposit")}); err != nil {
		t.Fatal(err)
	}
	if _, err := tax.Edit("11.01", EditOptions{Description: strPtr("")}); err != nil {
		t.Fatal(err)
	}
	saved2, _ := os.ReadFile(idx)
	if !strings.Contains(string(saved2), "1: checking\n") {
		t.Fatalf("expected scalar collapse on cleared description:\n%s", string(saved2))
	}
}

func TestSplitSystemPrefixAndRegistryCWD(t *testing.T) {
	cases := map[string][2]string{
		"W01":           {"W01", ""},
		"w01.11.01":     {"W01", "11.01"},
		"W01.21.web.01": {"W01", "21.web.01"},
		"W01.10-19":     {"W01", "10-19"},
		"21.web.01":     {"", "21.web.01"},
		"11.01":         {"", "11.01"},
	}
	for input, want := range cases {
		s, l := SplitSystemPrefix(input)
		if s != want[0] || l != want[1] {
			t.Fatalf("SplitSystemPrefix(%q) = (%q, %q); want (%q, %q)", input, s, l, want[0], want[1])
		}
	}

	t.Setenv("JD_INDEX", "")
	t.Setenv("JD_ROOT", "")
	t.Setenv("JD_SYSTEM", "")
	tmp := t.TempDir()
	homeRoot := filepath.Join(tmp, "home")
	workRoot := filepath.Join(tmp, "work")
	homeIdx := copyExample(t, "index.yaml", homeRoot, "index.yaml")
	workIdx := copyExample(t, "work.yaml", workRoot, "jd.yaml")
	cfgPath := filepath.Join(tmp, "config.yaml")
	cfgYAML := "default: H01\nseparator: \" \"\nsystems:\n  H01:\n    name: home\n    root: \"" + homeRoot + "\"\n    index: \"" + homeIdx + "\"\n  W01:\n    name: work\n    root: \"" + workRoot + "\"\n    index: \"" + workIdx + "\"\n    separator: \"_\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	regDef, err := ResolveRegistry(ResolveOptions{ConfigPath: cfgPath, CWD: tmp})
	if err != nil || regDef.ActiveKey != "H01" {
		t.Fatalf("expected default H01, got %+v, %v", regDef, err)
	}

	nestedWork := filepath.Join(workRoot, "10-19_clients", "11_active")
	if err := os.MkdirAll(nestedWork, 0o755); err != nil {
		t.Fatal(err)
	}
	regWork, err := ResolveRegistry(ResolveOptions{ConfigPath: cfgPath, CWD: nestedWork})
	if err != nil || regWork.ActiveKey != "W01" {
		t.Fatalf("expected CWD auto-select W01, got %+v, %v", regWork, err)
	}

	if _, _, err := regDef.Route("W01.11.01", "H01"); err == nil {
		t.Fatal("expected conflict error between W01 prefix and --system H01")
	}
	if _, err := LoadFile(workIdx, LoadOptions{Root: workRoot, SystemOverride: "H01"}); err == nil {
		t.Fatal("expected conflict error between YAML system W01 and override H01")
	}
}
