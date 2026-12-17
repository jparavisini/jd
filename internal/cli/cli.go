// Package cli implements the Unix command-line interface for jd.
package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	jd "github.com/jparavisini/jd"
	"github.com/jparavisini/jd/internal/taxonomy"
)

type options struct {
	command string
	args    []string

	// Global flags
	configPath   string
	indexPath    string
	rootDir      string
	separator    string
	hasSeparator bool
	system       string
	asJSON       bool
	plain        bool
	quiet        bool
	showHelp     bool
	showVersion  bool
	showSkill    bool

	// Subcommand flags
	systems    bool
	areas      bool
	categories bool
	allSystems bool
	format     string
	limit      int
	hasLimit   bool
	existsOnly bool
	missOnly   bool
	nullSep    bool
	explicitID string
	name       string
	hasName    bool
	desc       string
	hasDesc    bool
	isArea     bool
	force      bool
	dryRun     bool
	backup     bool
}

const rootUsage = `usage: jd [-h] [--config PATH] [--index PATH|-] [--root DIR]
          [--separator SEP] [--system SYS] [--json] [--plain] [-q]
          [--skill] [--version]
          {ls,search,path,next,add,edit,rm} ...

A versatile Unix CLI for Johnny.Decimal systems.

commands:
  ls        List or render systems, areas, categories, or entries
  search    Search entries by keyword, description, or ID
  path      Resolve filesystem paths for JD targets
  next      Show next unused category (area) or ID (category)
  add       Add an area, category, or ID
  edit      Update name and/or description of an area, category, or ID
  rm        Remove an area, category, or ID

options:
  -h, --help            Show help and exit
  --config PATH         Config YAML path
  --index PATH|-        Taxonomy YAML path (or '-' for stdin)
  --root DIR            Root directory for resolving paths
  --separator SEP       Folder name separator (default: ' ')
  --system SYS          Target system ID (e.g. H01, W01)
  --json                JSON output
  --plain               Plain TSV/line output
  -q, --quiet           Suppress stdout on success
  --skill               Print bundled Agent Skill (SKILL.md) to stdout
  --version             Show version and exit
`

var subUsage = map[string]string{
	"ls":     "usage: jd ls [scope] [--systems|--areas|--categories] [--all] [--format table|tsv|indented|markdown|json] [global flags]\n",
	"search": "usage: jd search <query> [--all] [--limit N] [global flags]\n",
	"path":   "usage: jd path [targets...] [--exists|--missing] [-0|--null] [global flags]\n",
	"next":   "usage: jd next <scope> [global flags]\n",
	"add":    "usage: jd add <parent> <name> [--id SLOT] [--desc TEXT] [--area] [--dry-run] [--backup] [global flags]\n",
	"edit":   "usage: jd edit <target> [--name NAME] [--desc TEXT] [--dry-run] [--backup] [global flags]\n",
	"rm":     "usage: jd rm <target> [--force] [--dry-run] [--backup] [global flags]\n",
}

func isTTY(v any) bool {
	f, ok := v.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func outputMode(o options, out io.Writer) string {
	if o.asJSON {
		return "json"
	}
	if o.plain || !isTTY(out) {
		return "plain"
	}
	return "human"
}

func emitError(errOut io.Writer, msg string, asJSON bool, code int) int {
	if asJSON {
		b, _ := json.Marshal(map[string]string{"error": msg})
		fmt.Fprintln(errOut, string(b))
	} else {
		fmt.Fprintf(errOut, "jd: %s\n", msg)
	}
	return code
}

func emitJSON(out io.Writer, payload any, quiet bool) int {
	if !quiet {
		b, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Fprintln(out, string(b))
	}
	return 0
}

func emitText(out io.Writer, text string, quiet bool, ensureNewline bool) int {
	if quiet || text == "" {
		return 0
	}
	io.WriteString(out, text)
	if ensureNewline && !strings.HasSuffix(text, "\n") {
		io.WriteString(out, "\n")
	}
	return 0
}

func parseArgs(argv []string) (options, error) {
	o := options{limit: 20}
	var pos []string
	afterDoubleDash := false

	needVal := func(flagName string, hasInline bool, inline string, i *int) (string, error) {
		if hasInline {
			return inline, nil
		}
		if *i+1 >= len(argv) {
			return "", &taxonomy.UsageError{Msg: fmt.Sprintf("Flag %s requires a value", flagName)}
		}
		*i++
		return argv[*i], nil
	}

	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if afterDoubleDash {
			pos = append(pos, arg)
			continue
		}
		if arg == "--" {
			afterDoubleDash = true
			continue
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			if o.command == "" {
				if _, ok := subUsage[arg]; ok {
					o.command = arg
					continue
				}
				return o, &taxonomy.UsageError{Msg: fmt.Sprintf("Unknown command: '%s'", arg)}
			}
			pos = append(pos, arg)
			continue
		}

		name := arg
		inlineVal := ""
		hasInline := false
		if strings.HasPrefix(arg, "--") {
			if eq := strings.IndexByte(arg, '='); eq >= 0 {
				name = arg[:eq]
				inlineVal = arg[eq+1:]
				hasInline = true
			}
		}

		switch name {
		case "-h", "--help":
			o.showHelp = true
		case "--version":
			o.showVersion = true
		case "--skill":
			o.showSkill = true
		case "--json":
			o.asJSON = true
		case "--plain":
			o.plain = true
		case "-q", "--quiet":
			o.quiet = true
		case "--config":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.configPath = v
		case "--index":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.indexPath = v
		case "--root":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.rootDir = v
		case "--separator":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.separator = v
			o.hasSeparator = true
		case "--system":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.system = v
		case "--systems":
			o.systems = true
		case "--areas":
			o.areas = true
		case "--categories":
			o.categories = true
		case "--all":
			o.allSystems = true
		case "--format":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.format = v
		case "--limit":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			n, convErr := strconv.Atoi(v)
			if convErr != nil {
				return o, &taxonomy.UsageError{Msg: fmt.Sprintf("Invalid --limit value: '%s'", v)}
			}
			o.limit = n
			o.hasLimit = true
		case "--exists":
			o.existsOnly = true
		case "--missing":
			o.missOnly = true
		case "-0", "--null":
			o.nullSep = true
		case "--id":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.explicitID = v
		case "--name":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.name = v
			o.hasName = true
		case "--desc", "--description":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.desc = v
			o.hasDesc = true
		case "--area":
			o.isArea = true
		case "--force":
			o.force = true
		case "--dry-run":
			o.dryRun = true
		case "--backup":
			o.backup = true
		default:
			return o, &taxonomy.UsageError{Msg: fmt.Sprintf("Unknown flag: '%s'", name)}
		}
	}

	o.args = pos
	return o, nil
}

// Run executes the jd CLI and returns its POSIX exit code (0, 1, or 2).
func Run(argv []string, in io.Reader, out, errOut io.Writer, version string) int {
	o, err := parseArgs(argv)
	if err != nil {
		return emitError(errOut, err.Error(), o.asJSON, 2)
	}
	if o.showVersion {
		fmt.Fprintf(out, "jd %s\n", version)
		return 0
	}
	if o.showSkill {
		io.WriteString(out, jd.SkillMD)
		return 0
	}
	if o.showHelp {
		if u, ok := subUsage[o.command]; ok {
			io.WriteString(out, u)
		} else {
			io.WriteString(out, rootUsage)
		}
		return 0
	}
	if o.command == "" {
		return emitError(errOut, "Missing command (use --help for usage)", o.asJSON, 2)
	}

	mode := outputMode(o, out)
	asJSON := mode == "json"

	allowStdin := o.command == "ls" || o.command == "search" || o.command == "path" || o.command == "next"
	var stdinText string
	hasStdin := false
	if o.indexPath == "-" {
		if !allowStdin {
			return emitError(errOut, "Cannot mutate a taxonomy read from stdin (--index -)", asJSON, 2)
		}
		b, readErr := io.ReadAll(in)
		if readErr != nil {
			return emitError(errOut, fmt.Sprintf("Failed to read stdin: %v", readErr), asJSON, 1)
		}
		stdinText = string(b)
		hasStdin = true
	}

	reg, err := taxonomy.ResolveRegistry(taxonomy.ResolveOptions{
		ConfigPath:        o.configPath,
		IndexOverride:     o.indexPath,
		RootOverride:      o.rootDir,
		SeparatorOverride: o.separator,
		HasSeparator:      o.hasSeparator,
		SystemOverride:    o.system,
		StdinText:         stdinText,
		HasStdin:          hasStdin,
	})
	if err != nil {
		return handleErr(errOut, err, asJSON)
	}

	var runErr error
	switch o.command {
	case "ls":
		runErr = cmdLs(o, reg, mode, out)
	case "search":
		runErr = cmdSearch(o, reg, mode, out)
	case "path":
		runErr = cmdPath(o, reg, mode, in, out)
	case "next":
		runErr = cmdNext(o, reg, mode, out)
	case "add":
		runErr = cmdAdd(o, reg, mode, out)
	case "edit":
		runErr = cmdEdit(o, reg, mode, out)
	case "rm":
		runErr = cmdRm(o, reg, mode, out)
	}
	if runErr != nil {
		return handleErr(errOut, runErr, asJSON)
	}
	return 0
}

func handleErr(errOut io.Writer, err error, asJSON bool) int {
	var uErr *taxonomy.UsageError
	if errors.As(err, &uErr) {
		return emitError(errOut, uErr.Error(), asJSON, 2)
	}
	return emitError(errOut, err.Error(), asJSON, 1)
}

func cmdLs(o options, reg *taxonomy.Registry, mode string, out io.Writer) error {
	if len(o.args) > 1 {
		return &taxonomy.UsageError{Msg: "ls takes at most one positional scope"}
	}
	scope := ""
	if len(o.args) == 1 {
		scope = o.args[0]
	}

	views := 0
	for _, b := range []bool{o.systems, o.areas, o.categories} {
		if b {
			views++
		}
	}
	if views > 1 {
		return &taxonomy.UsageError{Msg: "--systems, --areas, and --categories cannot be used together"}
	}
	if o.allSystems && scope != "" {
		return &taxonomy.UsageError{Msg: "--all cannot be combined with a positional scope"}
	}
	if o.allSystems && o.system != "" {
		return &taxonomy.UsageError{Msg: "--all cannot be combined with --system"}
	}

	fmtMode := o.format
	if fmtMode == "" {
		switch mode {
		case "json":
			fmtMode = "json"
		case "plain":
			fmtMode = "tsv"
		default:
			fmtMode = "table"
		}
	} else {
		switch fmtMode {
		case "table", "tsv", "indented", "markdown", "json":
		default:
			return &taxonomy.UsageError{Msg: fmt.Sprintf("Invalid --format '%s' (expected table, tsv, indented, markdown, json)", fmtMode)}
		}
		if mode == "json" && fmtMode != "json" {
			return &taxonomy.UsageError{Msg: "--json conflicts with --format"}
		}
	}

	if o.systems {
		if fmtMode == "indented" || fmtMode == "markdown" {
			return &taxonomy.UsageError{Msg: fmt.Sprintf("--format %s cannot be combined with --systems", fmtMode)}
		}
		var rows []map[string]any
		var lines []string
		for _, cfg := range reg.SystemConfigs() {
			tax, err := reg.GetTaxonomy(cfg.System)
			if err != nil {
				return err
			}
			name := tax.SystemName
			if name == "" {
				name = cfg.Name
			}
			idxStr := tax.IndexPath
			if idxStr == "" {
				idxStr = "-"
			}
			isDef := cfg.System == reg.ActiveKey
			rows = append(rows, map[string]any{
				"system":    tax.System,
				"name":      name,
				"default":   isDef,
				"index":     idxStr,
				"root":      tax.Root,
				"separator": tax.Separator,
			})
			if fmtMode == "tsv" {
				lines = append(lines, fmt.Sprintf("%s\t%s\t%s\t%s", tax.System, name, idxStr, tax.Root))
			} else {
				sysLabel := tax.System
				if sysLabel == "" {
					sysLabel = "(default)"
				}
				nameLabel := name
				if nameLabel == "" {
					nameLabel = "-"
				}
				star := ""
				if isDef {
					star = "  *"
				}
				lines = append(lines, fmt.Sprintf("%-10s %-16s %s%s", sysLabel, nameLabel, idxStr, star))
			}
		}
		if fmtMode == "json" {
			emitJSON(out, map[string]any{"systems": rows}, o.quiet)
			return nil
		}
		emitText(out, strings.Join(lines, "\n"), o.quiet, true)
		return nil
	}

	type lsTarget struct {
		tax   *taxonomy.Taxonomy
		scope string
	}
	var targets []lsTarget
	if o.allSystems {
		allTax, err := reg.AllTaxonomies()
		if err != nil {
			return err
		}
		for _, tax := range allTax {
			targets = append(targets, lsTarget{tax: tax})
		}
	} else if scope != "" {
		tax, local, err := reg.Route(scope, o.system)
		if err != nil {
			return err
		}
		targets = []lsTarget{{tax: tax, scope: local}}
	} else {
		tax, err := reg.GetTaxonomy(o.system)
		if err != nil {
			return err
		}
		targets = []lsTarget{{tax: tax}}
	}

	if fmtMode == "indented" || fmtMode == "markdown" {
		if o.areas || o.categories {
			return &taxonomy.UsageError{Msg: fmt.Sprintf("--format %s cannot be combined with --areas or --categories", fmtMode)}
		}
		var chunks []string
		for _, tgt := range targets {
			var rendered string
			var err error
			if fmtMode == "indented" {
				rendered, err = tgt.tax.RenderIndented(tgt.scope)
			} else {
				rendered, err = tgt.tax.RenderMarkdown(tgt.scope)
			}
			if err != nil {
				return err
			}
			if trimmed := strings.TrimRight(rendered, "\n"); trimmed != "" {
				chunks = append(chunks, trimmed)
			}
		}
		if len(chunks) > 0 {
			emitText(out, strings.Join(chunks, "\n\n")+"\n", o.quiet, false)
		}
		return nil
	}

	if o.areas {
		var items []taxonomy.AreaRecord
		for _, tgt := range targets {
			if tgt.scope != "" {
				a, ok := tgt.tax.GetArea(tgt.scope)
				if !ok {
					return &taxonomy.Error{Msg: fmt.Sprintf("Unknown area: '%s'", scope)}
				}
				items = append(items, a)
			} else {
				items = append(items, tgt.tax.Areas()...)
			}
		}
		if fmtMode == "json" {
			maps := make([]map[string]any, len(items))
			for i, a := range items {
				maps[i] = a.ToMap()
			}
			emitJSON(out, map[string]any{"areas": maps}, o.quiet)
			return nil
		}
		lines := make([]string, len(items))
		for i, a := range items {
			if fmtMode == "tsv" {
				lines[i] = fmt.Sprintf("%s\t%s\t%s", a.QualifiedRange(), a.Name, a.Description)
			} else {
				lines[i] = fmt.Sprintf("%s  %s%s", a.QualifiedRange(), a.Name, descSuffix(a.Description))
			}
		}
		emitText(out, strings.Join(lines, "\n"), o.quiet, true)
		return nil
	}

	if o.categories {
		var cats []taxonomy.CategoryRecord
		for _, tgt := range targets {
			c, err := tgt.tax.Categories(tgt.scope)
			if err != nil {
				return err
			}
			cats = append(cats, c...)
		}
		if fmtMode == "json" {
			maps := make([]map[string]any, len(cats))
			for i, c := range cats {
				maps[i] = c.ToMap()
			}
			emitJSON(out, map[string]any{"categories": maps}, o.quiet)
			return nil
		}
		lines := make([]string, len(cats))
		for i, c := range cats {
			if fmtMode == "tsv" {
				lines[i] = fmt.Sprintf("%s\t%s\t%s\t%t\t%s", c.QualifiedPrefix(), c.Name, c.AreaRange, c.HasIDs, c.Description)
			} else {
				catOnly := ""
				if !c.HasIDs {
					catOnly = " (category-only)"
				}
				lines[i] = fmt.Sprintf("%-10s %s%s  [%s %s]%s", c.QualifiedPrefix(), c.Name, catOnly, c.AreaRange, c.AreaName, descSuffix(c.Description))
			}
		}
		emitText(out, strings.Join(lines, "\n"), o.quiet, true)
		return nil
	}

	var entries []taxonomy.Entry
	for _, tgt := range targets {
		es, err := tgt.tax.Entries(tgt.scope)
		if err != nil {
			return err
		}
		entries = append(entries, es...)
	}
	if fmtMode == "json" {
		maps := make([]map[string]any, len(entries))
		for i, e := range entries {
			maps[i] = e.ToMap()
		}
		emitJSON(out, map[string]any{"entries": maps}, o.quiet)
		return nil
	}
	emitEntries(out, entries, fmtMode == "tsv", o.quiet)
	return nil
}

func cmdSearch(o options, reg *taxonomy.Registry, mode string, out io.Writer) error {
	if len(o.args) != 1 {
		return &taxonomy.UsageError{Msg: "search requires one query argument"}
	}
	if o.allSystems && o.system != "" {
		return &taxonomy.UsageError{Msg: "--all cannot be combined with --system"}
	}
	query := o.args[0]
	var (
		matches []taxonomy.Entry
		err     error
	)
	if o.allSystems {
		matches, err = reg.SearchAll(query, o.limit)
	} else {
		var tax *taxonomy.Taxonomy
		tax, err = reg.GetTaxonomy(o.system)
		if err == nil {
			matches, err = tax.Search(query, o.limit)
		}
	}
	if err != nil {
		return err
	}
	if mode == "json" {
		maps := make([]map[string]any, len(matches))
		for i, e := range matches {
			maps[i] = e.ToMap()
		}
		emitJSON(out, map[string]any{"query": query, "entries": maps}, o.quiet)
		return nil
	}
	emitEntries(out, matches, mode == "plain", o.quiet)
	return nil
}

func cmdPath(o options, reg *taxonomy.Registry, mode string, in io.Reader, out io.Writer) error {
	if o.existsOnly && o.missOnly {
		return &taxonomy.UsageError{Msg: "--exists and --missing cannot be used together"}
	}
	if o.nullSep && mode == "json" {
		return &taxonomy.UsageError{Msg: "--null cannot be combined with --json"}
	}

	targets := o.args
	fromStdin := len(targets) == 0 || (len(targets) == 1 && targets[0] == "-")
	if fromStdin {
		if o.indexPath == "-" {
			return &taxonomy.UsageError{Msg: "Cannot read both --index and path targets from stdin"}
		}
		if isTTY(in) {
			return &taxonomy.UsageError{Msg: "Provide one or more JD targets, or pipe them on stdin"}
		}
		targets = nil
		scanner := bufio.NewScanner(in)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			firstCol := strings.SplitN(line, "\t", 2)[0]
			fields := strings.Fields(firstCol)
			if len(fields) > 0 {
				targets = append(targets, fields[0])
			}
		}
		if err := scanner.Err(); err != nil {
			return err
		}
	}

	var records []map[string]any
	var paths []string
	for _, target := range targets {
		tax, local, err := reg.Route(target, o.system)
		if err != nil {
			return err
		}
		resolved, err := tax.ResolvePath(local, "")
		if err != nil {
			return err
		}
		info, statErr := os.Stat(resolved)
		exists := statErr == nil && info.IsDir()
		if o.existsOnly && !exists {
			continue
		}
		if o.missOnly && exists {
			continue
		}
		records = append(records, map[string]any{
			"target": target,
			"system": tax.System,
			"path":   resolved,
			"exists": exists,
		})
		paths = append(paths, resolved)
	}

	if mode == "json" {
		if !fromStdin && len(targets) == 1 && !o.existsOnly && !o.missOnly {
			emitJSON(out, records[0], o.quiet)
			return nil
		}
		if records == nil {
			records = []map[string]any{}
		}
		emitJSON(out, map[string]any{"paths": records}, o.quiet)
		return nil
	}
	if o.quiet || len(paths) == 0 {
		return nil
	}
	if o.nullSep {
		io.WriteString(out, strings.Join(paths, "\x00")+"\x00")
		return nil
	}
	emitText(out, strings.Join(paths, "\n"), o.quiet, true)
	return nil
}

func cmdNext(o options, reg *taxonomy.Registry, mode string, out io.Writer) error {
	if len(o.args) != 1 {
		return &taxonomy.UsageError{Msg: "next requires one scope argument (area or category)"}
	}
	tax, local, err := reg.Route(o.args[0], o.system)
	if err != nil {
		return err
	}
	slot, err := tax.NextSlot(local)
	if err != nil {
		return err
	}
	if mode == "json" {
		emitJSON(out, map[string]any{"scope": o.args[0], "system": tax.System, "next": slot}, o.quiet)
		return nil
	}
	emitText(out, slot, o.quiet, true)
	return nil
}

func cmdAdd(o options, reg *taxonomy.Registry, mode string, out io.Writer) error {
	if len(o.args) != 2 {
		return &taxonomy.UsageError{Msg: "add requires <parent> <name>"}
	}
	tax, localParent, err := reg.Route(o.args[0], o.system)
	if err != nil {
		return err
	}
	var descPtr *string
	if o.hasDesc {
		descPtr = &o.desc
	}
	mOpts := taxonomy.MutateOptions{
		ExplicitID:  o.explicitID,
		Description: descPtr,
		DryRun:      o.dryRun,
		Backup:      o.backup,
	}

	var created any
	if o.isArea {
		if o.explicitID != "" {
			return &taxonomy.UsageError{Msg: "--id cannot be used with --area"}
		}
		created, err = tax.AddArea(localParent, o.args[1], mOpts)
	} else {
		created, err = tax.Add(localParent, o.args[1], mOpts)
	}
	if err != nil {
		return err
	}
	if mode == "json" {
		emitJSON(out, map[string]any{
			"added":   recordMap(created),
			"index":   tax.IndexPath,
			"dry_run": o.dryRun,
		}, o.quiet)
		return nil
	}
	emitText(out, recordID(created), o.quiet, true)
	return nil
}

func cmdEdit(o options, reg *taxonomy.Registry, mode string, out io.Writer) error {
	if len(o.args) != 1 {
		return &taxonomy.UsageError{Msg: "edit requires one <target> argument"}
	}
	tax, localTarget, err := reg.Route(o.args[0], o.system)
	if err != nil {
		return err
	}
	var namePtr, descPtr *string
	if o.hasName {
		namePtr = &o.name
	}
	if o.hasDesc {
		descPtr = &o.desc
	}
	updated, err := tax.Edit(localTarget, taxonomy.EditOptions{
		Name:        namePtr,
		Description: descPtr,
		DryRun:      o.dryRun,
		Backup:      o.backup,
	})
	if err != nil {
		return err
	}
	if mode == "json" {
		emitJSON(out, map[string]any{
			"updated": recordMap(updated),
			"index":   tax.IndexPath,
			"dry_run": o.dryRun,
		}, o.quiet)
		return nil
	}
	id, name, desc := recordFields(updated)
	if mode == "plain" {
		emitText(out, fmt.Sprintf("%s\t%s\t%s", id, name, desc), o.quiet, true)
		return nil
	}
	emitText(out, fmt.Sprintf("%s  %s%s", id, name, descSuffix(desc)), o.quiet, true)
	return nil
}

func cmdRm(o options, reg *taxonomy.Registry, mode string, out io.Writer) error {
	if len(o.args) != 1 {
		return &taxonomy.UsageError{Msg: "rm requires one <target> argument"}
	}
	tax, localTarget, err := reg.Route(o.args[0], o.system)
	if err != nil {
		return err
	}
	removed, err := tax.Remove(localTarget, taxonomy.RemoveOptions{
		Force:  o.force,
		DryRun: o.dryRun,
		Backup: o.backup,
	})
	if err != nil {
		return err
	}
	if mode == "json" {
		emitJSON(out, map[string]any{
			"removed": recordMap(removed),
			"index":   tax.IndexPath,
			"dry_run": o.dryRun,
		}, o.quiet)
		return nil
	}
	emitText(out, recordID(removed), o.quiet, true)
	return nil
}

func emitEntries(out io.Writer, entries []taxonomy.Entry, asTSV, quiet bool) {
	lines := make([]string, len(entries))
	for i, e := range entries {
		if asTSV {
			lines[i] = fmt.Sprintf("%s\t%s\t%s\t%s\t%s", e.QualifiedID(), e.Name, e.CatPrefix, e.AreaRange, e.Description)
		} else {
			lines[i] = fmt.Sprintf("%-10s %s  (%s / %s %s)%s", e.QualifiedID(), e.Name, e.AreaRange, e.CatPrefix, e.CatName, descSuffix(e.Description))
		}
	}
	emitText(out, strings.Join(lines, "\n"), quiet, true)
}

func descSuffix(desc string) string {
	if desc == "" {
		return ""
	}
	return "  - " + desc
}

func recordID(rec any) string {
	switch r := rec.(type) {
	case taxonomy.AreaRecord:
		return r.QualifiedRange()
	case taxonomy.CategoryRecord:
		return r.QualifiedPrefix()
	case taxonomy.Entry:
		return r.QualifiedID()
	default:
		return ""
	}
}

func recordFields(rec any) (string, string, string) {
	switch r := rec.(type) {
	case taxonomy.AreaRecord:
		return r.QualifiedRange(), r.Name, r.Description
	case taxonomy.CategoryRecord:
		return r.QualifiedPrefix(), r.Name, r.Description
	case taxonomy.Entry:
		return r.QualifiedID(), r.Name, r.Description
	default:
		return "", "", ""
	}
}

func recordMap(rec any) map[string]any {
	switch r := rec.(type) {
	case taxonomy.AreaRecord:
		return r.ToMap()
	case taxonomy.CategoryRecord:
		return r.ToMap()
	case taxonomy.Entry:
		return r.ToMap()
	default:
		return nil
	}
}
