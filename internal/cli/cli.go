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
	command      string
	args         []string
	usedFlags    []string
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
	systems      bool
	areas        bool
	categories   bool
	allSystems   bool
	format       string
	limit        int
	existsOnly   bool
	missOnly     bool
	nullSep      bool
	explicitID   string
	name         string
	hasName      bool
	desc         string
	hasDesc      bool
	isArea       bool
	force        bool
	dryRun       bool
	backup       bool
	strict       bool
}

const rootUsage = `usage: jd [-h] [--config PATH] [--index PATH|-] [--root DIR]
          [--separator SEP] [--system SYS] [--json] [--plain] [-q]
          [--skill] [--version]
          {ls,search,path,next,add,edit,rm,doctor} ...

A versatile Unix CLI for Johnny.Decimal systems.

commands:
  ls        List or render systems, areas, categories, or entries
  search    Search entries by keyword, description, or ID
  path      Resolve filesystem paths for JD targets
  next      Show next unused category (area) or ID (category)
  add       Add an area, category, or ID
  edit      Update name and/or description of an area, category, or ID
  rm        Remove an area, category, or ID
  doctor    Audit taxonomy and filesystem for drift, collisions, and hygiene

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
	"doctor": "usage: jd doctor [--all] [--strict] [global flags]\n",
}

var commandFlags = map[string]map[string]bool{
	"ls":     {"--systems": true, "--areas": true, "--categories": true, "--all": true, "--format": true},
	"search": {"--all": true, "--limit": true},
	"path":   {"--exists": true, "--missing": true, "-0": true, "--null": true},
	"next":   {},
	"add":    {"--id": true, "--desc": true, "--description": true, "--area": true, "--dry-run": true, "--backup": true},
	"edit":   {"--name": true, "--desc": true, "--description": true, "--dry-run": true, "--backup": true},
	"rm":     {"--force": true, "--dry-run": true, "--backup": true},
	"doctor": {"--all": true, "--strict": true},
}

func isTTY(v any) bool {
	f, ok := v.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && (info.Mode()&os.ModeCharDevice) != 0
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

func emitJSON(out io.Writer, payload any, quiet bool) {
	if quiet {
		return
	}
	b, _ := json.MarshalIndent(payload, "", "  ")
	fmt.Fprintln(out, string(b))
}

func emitText(out io.Writer, text string, quiet, ensureNewline bool) {
	if quiet || text == "" {
		return
	}
	io.WriteString(out, text)
	if ensureNewline && !strings.HasSuffix(text, "\n") {
		io.WriteString(out, "\n")
	}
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

		name, inlineVal, hasInline := splitFlag(arg)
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
			o.usedFlags = append(o.usedFlags, name)
		case "--areas":
			o.areas = true
			o.usedFlags = append(o.usedFlags, name)
		case "--categories":
			o.categories = true
			o.usedFlags = append(o.usedFlags, name)
		case "--all":
			o.allSystems = true
			o.usedFlags = append(o.usedFlags, name)
		case "--format":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.format = v
			o.usedFlags = append(o.usedFlags, name)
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
			o.usedFlags = append(o.usedFlags, name)
		case "--exists":
			o.existsOnly = true
			o.usedFlags = append(o.usedFlags, name)
		case "--missing":
			o.missOnly = true
			o.usedFlags = append(o.usedFlags, name)
		case "-0", "--null":
			o.nullSep = true
			o.usedFlags = append(o.usedFlags, name)
		case "--id":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.explicitID = v
			o.usedFlags = append(o.usedFlags, name)
		case "--name":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.name = v
			o.hasName = true
			o.usedFlags = append(o.usedFlags, name)
		case "--desc", "--description":
			v, err := needVal(name, hasInline, inlineVal, &i)
			if err != nil {
				return o, err
			}
			o.desc = v
			o.hasDesc = true
			o.usedFlags = append(o.usedFlags, name)
		case "--area":
			o.isArea = true
			o.usedFlags = append(o.usedFlags, name)
		case "--force":
			o.force = true
			o.usedFlags = append(o.usedFlags, name)
		case "--dry-run":
			o.dryRun = true
			o.usedFlags = append(o.usedFlags, name)
		case "--backup":
			o.backup = true
			o.usedFlags = append(o.usedFlags, name)
		case "--strict":
			o.strict = true
			o.usedFlags = append(o.usedFlags, name)
		default:
			return o, &taxonomy.UsageError{Msg: fmt.Sprintf("Unknown flag: '%s'", name)}
		}
	}

	o.args = pos
	return o, nil
}

func splitFlag(arg string) (string, string, bool) {
	if strings.HasPrefix(arg, "--") {
		if eq := strings.IndexByte(arg, '='); eq >= 0 {
			return arg[:eq], arg[eq+1:], true
		}
	}
	return arg, "", false
}

func validateCommandFlags(o options) error {
	if o.asJSON && o.plain {
		return &taxonomy.UsageError{Msg: "--json and --plain cannot be used together"}
	}
	allowed := commandFlags[o.command]
	for _, f := range o.usedFlags {
		if !allowed[f] {
			return &taxonomy.UsageError{Msg: fmt.Sprintf("Unknown flag '%s' for command '%s'", f, o.command)}
		}
	}
	return nil
}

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
	if err := validateCommandFlags(o); err != nil {
		return handleErr(errOut, err, o.asJSON)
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
	case "doctor":
		return cmdDoctor(o, reg, mode, out, errOut)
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

func resolveLsFormat(o options, mode string) (string, error) {
	if o.format == "" {
		switch mode {
		case "json":
			return "json", nil
		case "plain":
			return "tsv", nil
		default:
			return "table", nil
		}
	}
	switch o.format {
	case "table", "tsv", "indented", "markdown", "json":
	default:
		return "", &taxonomy.UsageError{Msg: fmt.Sprintf("Invalid --format '%s' (expected table, tsv, indented, markdown, json)", o.format)}
	}
	if mode == "json" && o.format != "json" {
		return "", &taxonomy.UsageError{Msg: "--json conflicts with --format"}
	}
	return o.format, nil
}

func cmdLs(o options, reg *taxonomy.Registry, mode string, out io.Writer) error {
	if len(o.args) > 1 {
		return &taxonomy.UsageError{Msg: "ls takes at most one positional scope"}
	}
	scope := ""
	if len(o.args) == 1 {
		scope = o.args[0]
	}
	if countTrue(o.systems, o.areas, o.categories) > 1 {
		return &taxonomy.UsageError{Msg: "--systems, --areas, and --categories cannot be used together"}
	}
	fmtMode, err := resolveLsFormat(o, mode)
	if err != nil {
		return err
	}
	if o.systems {
		if scope != "" || o.allSystems || o.system != "" {
			return &taxonomy.UsageError{Msg: "--systems cannot be combined with scope, --system, or --all"}
		}
		if fmtMode == "indented" || fmtMode == "markdown" {
			return &taxonomy.UsageError{Msg: fmt.Sprintf("--format %s cannot be combined with --systems", fmtMode)}
		}
		return emitSystems(out, reg, fmtMode, o.quiet)
	}

	targets, err := reg.Targets(scope, o.system, o.allSystems)
	if err != nil {
		return err
	}
	if fmtMode == "indented" || fmtMode == "markdown" {
		if o.areas || o.categories {
			return &taxonomy.UsageError{Msg: fmt.Sprintf("--format %s cannot be combined with --areas or --categories", fmtMode)}
		}
		return emitRendered(out, targets, fmtMode, o.quiet)
	}
	if o.areas {
		return emitAreas(out, targets, scope, fmtMode, o.quiet)
	}
	if o.categories {
		return emitCategories(out, targets, fmtMode, o.quiet)
	}
	var entries []taxonomy.Entry
	for _, tgt := range targets {
		es, err := tgt.Taxonomy.Entries(tgt.Scope)
		if err != nil {
			return err
		}
		entries = append(entries, es...)
	}
	if fmtMode == "json" {
		emitJSON(out, map[string]any{"entries": entriesToMaps(entries)}, o.quiet)
		return nil
	}
	emitEntries(out, entries, fmtMode == "tsv", o.quiet)
	return nil
}

func emitSystems(out io.Writer, reg *taxonomy.Registry, fmtMode string, quiet bool) error {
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
			continue
		}
		sysLabel, nameLabel, star := tax.System, name, ""
		if sysLabel == "" {
			sysLabel = "(default)"
		}
		if nameLabel == "" {
			nameLabel = "-"
		}
		if isDef {
			star = "  *"
		}
		lines = append(lines, fmt.Sprintf("%-10s %-16s %s%s", sysLabel, nameLabel, idxStr, star))
	}
	if fmtMode == "json" {
		emitJSON(out, map[string]any{"systems": rows}, quiet)
		return nil
	}
	emitText(out, strings.Join(lines, "\n"), quiet, true)
	return nil
}

func emitRendered(out io.Writer, targets []taxonomy.ScopedTaxonomy, fmtMode string, quiet bool) error {
	var chunks []string
	for _, tgt := range targets {
		var (
			rendered string
			err      error
		)
		if fmtMode == "indented" {
			rendered, err = tgt.Taxonomy.RenderIndented(tgt.Scope)
		} else {
			rendered, err = tgt.Taxonomy.RenderMarkdown(tgt.Scope)
		}
		if err != nil {
			return err
		}
		if trimmed := strings.TrimRight(rendered, "\n"); trimmed != "" {
			chunks = append(chunks, trimmed)
		}
	}
	if len(chunks) > 0 {
		emitText(out, strings.Join(chunks, "\n\n")+"\n", quiet, false)
	}
	return nil
}

func emitAreas(out io.Writer, targets []taxonomy.ScopedTaxonomy, rawScope, fmtMode string, quiet bool) error {
	var items []taxonomy.AreaRecord
	for _, tgt := range targets {
		if tgt.Scope != "" {
			a, ok := tgt.Taxonomy.GetArea(tgt.Scope)
			if !ok {
				return &taxonomy.Error{Msg: fmt.Sprintf("Unknown area: '%s'", rawScope)}
			}
			items = append(items, a)
		} else {
			items = append(items, tgt.Taxonomy.Areas()...)
		}
	}
	if fmtMode == "json" {
		maps := make([]map[string]any, len(items))
		for i, a := range items {
			maps[i] = a.ToMap()
		}
		emitJSON(out, map[string]any{"areas": maps}, quiet)
		return nil
	}
	lines := make([]string, len(items))
	for i, a := range items {
		if fmtMode == "tsv" {
			lines[i] = fmt.Sprintf("%s\t%s\t%s", a.ID(), a.Name, a.Description)
		} else {
			lines[i] = fmt.Sprintf("%s  %s%s", a.ID(), a.Name, descSuffix(a.Description))
		}
	}
	emitText(out, strings.Join(lines, "\n"), quiet, true)
	return nil
}

func emitCategories(out io.Writer, targets []taxonomy.ScopedTaxonomy, fmtMode string, quiet bool) error {
	var cats []taxonomy.CategoryRecord
	for _, tgt := range targets {
		c, err := tgt.Taxonomy.Categories(tgt.Scope)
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
		emitJSON(out, map[string]any{"categories": maps}, quiet)
		return nil
	}
	lines := make([]string, len(cats))
	for i, c := range cats {
		if fmtMode == "tsv" {
			lines[i] = fmt.Sprintf("%s\t%s\t%s\t%t\t%s", c.ID(), c.Name, c.AreaRange, c.HasIDs, c.Description)
			continue
		}
		catOnly := ""
		if !c.HasIDs {
			catOnly = " (category-only)"
		}
		lines[i] = fmt.Sprintf("%-10s %s%s  [%s %s]%s", c.ID(), c.Name, catOnly, c.AreaRange, c.AreaName, descSuffix(c.Description))
	}
	emitText(out, strings.Join(lines, "\n"), quiet, true)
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
		emitJSON(out, map[string]any{"query": query, "entries": entriesToMaps(matches)}, o.quiet)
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
		var err error
		targets, err = readStdinTargets(in)
		if err != nil {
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
		if (o.existsOnly && !exists) || (o.missOnly && exists) {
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

func readStdinTargets(in io.Reader) ([]string, error) {
	var targets []string
	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		firstCol := strings.SplitN(line, "\t", 2)[0]
		if fields := strings.Fields(firstCol); len(fields) > 0 {
			targets = append(targets, fields[0])
		}
	}
	return targets, scanner.Err()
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

	var created taxonomy.Record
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
			"added":   created.ToMap(),
			"index":   tax.IndexPath,
			"dry_run": o.dryRun,
		}, o.quiet)
		return nil
	}
	emitText(out, created.ID(), o.quiet, true)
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
			"updated": updated.ToMap(),
			"index":   tax.IndexPath,
			"dry_run": o.dryRun,
		}, o.quiet)
		return nil
	}
	if mode == "plain" {
		emitText(out, fmt.Sprintf("%s\t%s\t%s", updated.ID(), updated.Title(), updated.Desc()), o.quiet, true)
		return nil
	}
	emitText(out, fmt.Sprintf("%s  %s%s", updated.ID(), updated.Title(), descSuffix(updated.Desc())), o.quiet, true)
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
			"removed": removed.ToMap(),
			"index":   tax.IndexPath,
			"dry_run": o.dryRun,
		}, o.quiet)
		return nil
	}
	emitText(out, removed.ID(), o.quiet, true)
	return nil
}

func cmdDoctor(o options, reg *taxonomy.Registry, mode string, out, errOut io.Writer) int {
	if len(o.args) > 0 {
		return handleErr(errOut, &taxonomy.UsageError{Msg: "doctor takes no positional arguments (use --system SYS or --all)"}, mode == "json")
	}
	scoped, err := reg.Targets("", o.system, o.allSystems)
	if err != nil {
		return handleErr(errOut, err, mode == "json")
	}

	allRoots := make([]string, 0)
	for _, cfg := range reg.SystemConfigs() {
		if cfg.Root != "" {
			allRoots = append(allRoots, cfg.Root)
		}
	}

	var combined taxonomy.DoctorReport
	sysNames := make([]string, 0, len(scoped))
	for _, st := range scoped {
		sysNames = append(sysNames, st.Taxonomy.System)
		rep := st.Taxonomy.Doctor(taxonomy.DoctorOptions{ExcludeRoots: allRoots})
		combined.Findings = append(combined.Findings, rep.Findings...)
		combined.Summary.Errors += rep.Summary.Errors
		combined.Summary.Warnings += rep.Summary.Warnings
		combined.Summary.Info += rep.Summary.Info
	}
	combined.Sort()

	failed := combined.Summary.Errors > 0 || (o.strict && combined.Summary.Warnings > 0)
	ok := !failed

	if mode == "json" {
		findings := combined.Findings
		if findings == nil {
			findings = []taxonomy.DoctorFinding{}
		}
		emitJSON(out, map[string]any{
			"ok":       ok,
			"systems":  sysNames,
			"summary":  combined.Summary,
			"findings": findings,
		}, o.quiet)
	} else if mode == "plain" {
		lines := make([]string, len(combined.Findings))
		for i, f := range combined.Findings {
			lines[i] = fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s", f.Severity, f.System, f.Check, f.Target, f.Path, f.Message)
		}
		emitText(out, strings.Join(lines, "\n"), o.quiet, true)
	} else {
		var lines []string
		for _, f := range combined.Findings {
			prefix := strings.ToUpper(f.Severity)
			sysTag := ""
			if f.System != "" {
				sysTag = "[" + f.System + "] "
			}
			lines = append(lines, fmt.Sprintf("%-5s %s%-20s %s", prefix, sysTag, f.Check, f.Message))
		}
		status := "OK"
		if failed {
			status = "FAIL"
		}
		lines = append(lines, fmt.Sprintf("%s: %d error(s), %d warning(s), %d info",
			status, combined.Summary.Errors, combined.Summary.Warnings, combined.Summary.Info))
		emitText(out, strings.Join(lines, "\n"), o.quiet, true)
	}

	if failed {
		return 1
	}
	return 0
}

func entriesToMaps(entries []taxonomy.Entry) []map[string]any {
	maps := make([]map[string]any, len(entries))
	for i, e := range entries {
		maps[i] = e.ToMap()
	}
	return maps
}

func emitEntries(out io.Writer, entries []taxonomy.Entry, asTSV, quiet bool) {
	lines := make([]string, len(entries))
	for i, e := range entries {
		if asTSV {
			lines[i] = fmt.Sprintf("%s\t%s\t%s\t%s\t%s", e.ID(), e.Name, e.CatPrefix, e.AreaRange, e.Description)
		} else {
			lines[i] = fmt.Sprintf("%-10s %s  (%s / %s %s)%s", e.ID(), e.Name, e.AreaRange, e.CatPrefix, e.CatName, descSuffix(e.Description))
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

func countTrue(flags ...bool) int {
	n := 0
	for _, b := range flags {
		if b {
			n++
		}
	}
	return n
}
