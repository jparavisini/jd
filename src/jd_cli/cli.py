"""Unix command-line interface for single- and multi-system Johnny.Decimal taxonomies."""

from __future__ import annotations

import argparse
import json
import sys
from importlib import resources
from pathlib import Path
from typing import Any

from jd_cli import __version__
from jd_cli.taxonomy import (
    AreaRecord,
    CategoryRecord,
    JDEntry,
    JDError,
    JDRegistry,
    JDUsageError,
    resolve_registry,
)


def _output_mode(args: argparse.Namespace) -> str:
    if getattr(args, "as_json", False):
        return "json"
    if getattr(args, "plain", False) or not sys.stdout.isatty():
        return "plain"
    return "human"


def _emit_error(message: str, *, as_json: bool, exit_code: int) -> int:
    if as_json:
        print(json.dumps({"error": message}), file=sys.stderr)
    else:
        print(f"jd: {message}", file=sys.stderr)
    return exit_code


def _emit_json(payload: Any, *, quiet: bool) -> int:
    if not quiet:
        print(json.dumps(payload, indent=2))
    return 0


def _emit_text(text: str, *, quiet: bool, end: str = "\n") -> int:
    if not quiet and text:
        sys.stdout.write(text)
        if end and not text.endswith(end):
            sys.stdout.write(end)
    return 0


def _record_id(rec: AreaRecord | CategoryRecord | JDEntry) -> str:
    if isinstance(rec, AreaRecord):
        return rec.qualified_range
    if isinstance(rec, CategoryRecord):
        return rec.qualified_prefix
    return rec.qualified_id


def _load_registry(args: argparse.Namespace, *, allow_stdin: bool) -> JDRegistry:
    raw_index = getattr(args, "index", None)
    stdin_text: str | None = None
    if str(raw_index or "") == "-":
        if not allow_stdin:
            raise JDUsageError("Cannot mutate a taxonomy read from stdin (--index -)")
        stdin_text = sys.stdin.read()
    return resolve_registry(
        config_path=getattr(args, "config", None),
        index_override=raw_index,
        root_override=getattr(args, "root", None),
        separator_override=getattr(args, "separator", None),
        system_override=getattr(args, "system", None),
        stdin_text=stdin_text,
    )


def _read_path_targets(targets: list[str], *, index_from_stdin: bool) -> tuple[list[str], bool]:
    use_stdin = (not targets) or targets == ["-"]
    if not use_stdin:
        return targets, False
    if index_from_stdin:
        raise JDUsageError("Cannot read both --index and path targets from stdin")
    if sys.stdin.isatty():
        raise JDUsageError("Provide one or more JD targets, or pipe them on stdin")
    collected: list[str] = []
    for line in sys.stdin:
        stripped = line.strip()
        if not stripped:
            continue
        collected.append(stripped.split("\t", 1)[0].split()[0])
    return collected, True


def _read_bundled_skill() -> str:
    pkg_skill = resources.files("jd_cli").joinpath("SKILL.md")
    if pkg_skill.is_file():
        return pkg_skill.read_text(encoding="utf-8")
    repo_skill = Path(__file__).resolve().parents[2] / "skills/johnny-decimal/SKILL.md"
    if repo_skill.is_file():
        return repo_skill.read_text(encoding="utf-8")
    raise JDError("Bundled SKILL.md not found")


class _PrintSkillAction(argparse.Action):
    def __init__(
        self,
        option_strings: list[str],
        dest: str = argparse.SUPPRESS,
        default: str = argparse.SUPPRESS,
        help: str | None = None,
    ) -> None:
        super().__init__(option_strings=option_strings, dest=dest, default=default, nargs=0, help=help)

    def __call__(
        self,
        parser: argparse.ArgumentParser,
        namespace: argparse.Namespace,
        values: Any,
        option_string: str | None = None,
    ) -> None:
        try:
            sys.stdout.write(_read_bundled_skill())
        except JDError as exc:
            print(f"jd: {exc}", file=sys.stderr)
            parser.exit(1)
        parser.exit(0)


def build_parser() -> argparse.ArgumentParser:
    common = argparse.ArgumentParser(add_help=False)
    common.add_argument("--config", type=Path, default=argparse.SUPPRESS, help="Config YAML path")
    common.add_argument("--index", type=str, default=argparse.SUPPRESS, help="Taxonomy YAML path (or '-' for stdin)")
    common.add_argument("--root", type=Path, default=argparse.SUPPRESS, help="Root directory for resolving paths")
    common.add_argument("--separator", type=str, default=argparse.SUPPRESS, help="Folder name separator (default: ' ')")
    common.add_argument("--system", type=str, default=argparse.SUPPRESS, help="Target system ID (e.g. H01, W01)")
    common.add_argument("--json", action="store_true", dest="as_json", default=argparse.SUPPRESS, help="JSON output")
    common.add_argument("--plain", action="store_true", default=argparse.SUPPRESS, help="Plain TSV/line output")
    common.add_argument("-q", "--quiet", action="store_true", default=argparse.SUPPRESS, help="Suppress stdout on success")

    parser = argparse.ArgumentParser(
        prog="jd",
        parents=[common],
        description="A versatile Unix CLI for Johnny.Decimal systems.",
    )
    parser.add_argument("--skill", action=_PrintSkillAction, help="Print bundled Agent Skill (SKILL.md) to stdout")
    parser.add_argument("--version", action="version", version=f"%(prog)s {__version__}")

    sub = parser.add_subparsers(dest="command", required=True)

    p_ls = sub.add_parser("ls", parents=[common], help="List or render systems, areas, categories, or entries")
    p_ls.add_argument("scope", nargs="?", default=None, help="Optional system, area, category, or ID")
    p_ls.add_argument("--systems", action="store_true", help="List configured systems")
    p_ls.add_argument("--areas", action="store_true", help="List top-level areas only")
    p_ls.add_argument("--categories", action="store_true", help="List categories only")
    p_ls.add_argument("--all", action="store_true", dest="all_systems", help="Include all configured systems")
    p_ls.add_argument(
        "--format",
        choices=("table", "tsv", "indented", "markdown", "json"),
        default=None,
        help="Output format (default: table on TTY, tsv when piped)",
    )

    p_search = sub.add_parser("search", parents=[common], help="Search entries by keyword, description, or ID")
    p_search.add_argument("query", type=str, help="Search terms or ID prefix")
    p_search.add_argument("--all", action="store_true", dest="all_systems", help="Search across all configured systems")
    p_search.add_argument("--limit", type=int, default=20, help="Maximum matches (default: 20)")

    p_path = sub.add_parser("path", parents=[common], help="Resolve filesystem paths for JD targets")
    p_path.add_argument("targets", nargs="*", help="System, area, category, or ID (reads stdin if omitted or '-')")
    p_path.add_argument("--exists", action="store_true", help="Only emit paths that exist on disk")
    p_path.add_argument("--missing", action="store_true", help="Only emit paths that do not exist on disk")
    p_path.add_argument("-0", "--null", action="store_true", dest="null_sep", help="Separate paths with NUL byte")

    p_next = sub.add_parser("next", parents=[common], help="Show next unused category (area) or ID (category)")
    p_next.add_argument("scope", type=str, help="Area range (e.g. 10-19 or W01.10-19) or category (e.g. 11 or W01.11)")

    p_add = sub.add_parser("add", parents=[common], help="Add an area, category, or ID")
    p_add.add_argument("parent", type=str, help="Parent area/category, or new area range with --area")
    p_add.add_argument("name", type=str, help="Descriptive name")
    p_add.add_argument("--id", dest="explicit_id", default=None, help="Explicit slot (e.g. 11.05, 05, or 15)")
    p_add.add_argument("--desc", "--description", dest="description", default=None, help="Optional description/keywords")
    p_add.add_argument("--area", action="store_true", help="Create a new top-level area (NN-NN)")
    p_add.add_argument("--dry-run", action="store_true", help="Preview without writing")
    p_add.add_argument("--backup", action="store_true", help="Write a .bak copy before saving")

    p_edit = sub.add_parser("edit", parents=[common], help="Update name and/or description of an area, category, or ID")
    p_edit.add_argument("target", type=str, help="Area, category, or ID (optionally SYS-prefixed)")
    p_edit.add_argument("--name", dest="new_name", default=None, help="New descriptive name")
    p_edit.add_argument("--desc", "--description", dest="description", default=None, help="Set or clear (\"\") description")
    p_edit.add_argument("--dry-run", action="store_true", help="Preview without writing")
    p_edit.add_argument("--backup", action="store_true", help="Write a .bak copy before saving")

    p_rm = sub.add_parser("rm", parents=[common], help="Remove an area, category, or ID")
    p_rm.add_argument("target", type=str, help="Area, category, or ID (optionally SYS-prefixed)")
    p_rm.add_argument("--force", action="store_true", help="Allow removing non-empty areas or categories")
    p_rm.add_argument("--dry-run", action="store_true", help="Preview without writing")
    p_rm.add_argument("--backup", action="store_true", help="Write a .bak copy before saving")

    return parser


def _cmd_ls(args: argparse.Namespace, reg: JDRegistry, *, mode: str, quiet: bool) -> int:
    selected_views = sum(bool(x) for x in (args.systems, args.areas, args.categories))
    if selected_views > 1:
        raise JDUsageError("--systems, --areas, and --categories cannot be used together")
    if args.all_systems and args.scope:
        raise JDUsageError("--all cannot be combined with a positional scope")
    if args.all_systems and getattr(args, "system", None):
        raise JDUsageError("--all cannot be combined with --system")

    fmt = args.format
    if fmt is None:
        fmt = "json" if mode == "json" else ("tsv" if mode == "plain" else "table")
    elif mode == "json" and fmt != "json":
        raise JDUsageError("--json conflicts with --format")

    if args.systems:
        if fmt in ("indented", "markdown"):
            raise JDUsageError(f"--format {fmt} cannot be combined with --systems")
        rows = []
        for cfg in reg.system_configs():
            tax = reg.get_taxonomy(cfg.system or None)
            rows.append({
                "system": tax.system,
                "name": tax.system_name or cfg.name,
                "default": (cfg.system == reg.active_key),
                "index": str(tax.index_path) if tax.index_path else "-",
                "root": str(tax.root),
                "separator": tax.separator,
            })
        if fmt == "json":
            return _emit_json({"systems": rows}, quiet=quiet)
        if fmt == "tsv":
            lines = [f"{r['system']}\t{r['name']}\t{r['index']}\t{r['root']}" for r in rows]
        else:
            lines = [
                f"{r['system'] or '(default)':<10} {r['name'] or '-':<16} {r['index']}{'  *' if r['default'] else ''}"
                for r in rows
            ]
        return _emit_text("\n".join(lines), quiet=quiet)

    explicit_sys = getattr(args, "system", None)
    if args.all_systems:
        targets = [(tax, None) for tax in reg.all_taxonomies()]
    elif args.scope:
        tax, local_scope = reg.route(args.scope, explicit_system=explicit_sys)
        targets = [(tax, local_scope or None)]
    else:
        targets = [(reg.get_taxonomy(explicit_sys), None)]

    if fmt in ("indented", "markdown"):
        if args.areas or args.categories:
            raise JDUsageError(f"--format {fmt} cannot be combined with --areas or --categories")
        chunks = [
            (tax.render_indented(sc) if fmt == "indented" else tax.render_markdown(sc)).rstrip("\n")
            for tax, sc in targets
        ]
        rendered = ("\n\n".join(c for c in chunks if c) + "\n") if any(chunks) else ""
        return _emit_text(rendered, quiet=quiet, end="")

    if args.areas:
        items: list[AreaRecord] = []
        for tax, sc in targets:
            if sc:
                area = tax.get_area(sc)
                if area is None:
                    raise JDError(f"Unknown area: '{args.scope}'")
                items.append(area)
            else:
                items.extend(tax.areas())
        if fmt == "json":
            return _emit_json({"areas": [a.to_dict() for a in items]}, quiet=quiet)
        lines = [
            f"{a.qualified_range}\t{a.name}\t{a.description}"
            if fmt == "tsv"
            else f"{a.qualified_range}  {a.name}{f'  - {a.description}' if a.description else ''}"
            for a in items
        ]
        return _emit_text("\n".join(lines), quiet=quiet)

    if args.categories:
        cats: list[CategoryRecord] = []
        for tax, sc in targets:
            cats.extend(tax.categories(sc))
        if fmt == "json":
            return _emit_json({"categories": [c.to_dict() for c in cats]}, quiet=quiet)
        if fmt == "tsv":
            lines = [
                f"{c.qualified_prefix}\t{c.name}\t{c.area_range}\t{str(c.has_ids).lower()}\t{c.description}"
                for c in cats
            ]
        else:
            lines = [
                f"{c.qualified_prefix:<10} {c.name}{'' if c.has_ids else ' (category-only)'}"
                f"  [{c.area_range} {c.area_name}]{f'  - {c.description}' if c.description else ''}"
                for c in cats
            ]
        return _emit_text("\n".join(lines), quiet=quiet)

    entries: list[JDEntry] = []
    for tax, sc in targets:
        entries.extend(tax.entries(sc))
    if fmt == "json":
        return _emit_json({"entries": [e.to_dict() for e in entries]}, quiet=quiet)
    if fmt == "tsv":
        lines = [f"{e.qualified_id}\t{e.name}\t{e.cat_prefix}\t{e.area_range}\t{e.description}" for e in entries]
    else:
        lines = [
            f"{e.qualified_id:<10} {e.name}  ({e.area_range} / {e.cat_prefix} {e.cat_name})"
            f"{f'  - {e.description}' if e.description else ''}"
            for e in entries
        ]
    return _emit_text("\n".join(lines), quiet=quiet)


def _cmd_search(args: argparse.Namespace, reg: JDRegistry, *, mode: str, quiet: bool) -> int:
    explicit_sys = getattr(args, "system", None)
    if args.all_systems and explicit_sys:
        raise JDUsageError("--all cannot be combined with --system")
    if args.all_systems:
        matches = reg.search_all(args.query, limit=args.limit)
    else:
        matches = reg.get_taxonomy(explicit_sys).search(args.query, limit=args.limit)

    if mode == "json":
        return _emit_json({"query": args.query, "entries": [e.to_dict() for e in matches]}, quiet=quiet)
    if mode == "plain":
        lines = [f"{e.qualified_id}\t{e.name}\t{e.cat_prefix}\t{e.area_range}\t{e.description}" for e in matches]
    else:
        lines = [
            f"{e.qualified_id:<10} {e.name}  ({e.area_range} / {e.cat_prefix} {e.cat_name})"
            f"{f'  - {e.description}' if e.description else ''}"
            for e in matches
        ]
    return _emit_text("\n".join(lines), quiet=quiet)


def _cmd_path(args: argparse.Namespace, reg: JDRegistry, *, mode: str, quiet: bool) -> int:
    if args.exists and args.missing:
        raise JDUsageError("--exists and --missing cannot be used together")
    if args.null_sep and mode == "json":
        raise JDUsageError("--null cannot be combined with --json")

    raw_index = getattr(args, "index", None)
    targets, from_stdin = _read_path_targets(args.targets, index_from_stdin=(str(raw_index or "") == "-"))
    explicit_sys = getattr(args, "system", None)

    records: list[dict[str, Any]] = []
    for target in targets:
        tax, local = reg.route(target, explicit_system=explicit_sys)
        resolved = tax.resolve_path(local)
        exists = resolved.is_dir()
        if args.exists and not exists:
            continue
        if args.missing and exists:
            continue
        records.append({"target": target, "system": tax.system, "path": str(resolved), "exists": exists})

    if mode == "json":
        if not from_stdin and len(targets) == 1 and not (args.exists or args.missing):
            return _emit_json(records[0], quiet=quiet)
        return _emit_json({"paths": records}, quiet=quiet)

    if quiet or not records:
        return 0
    if args.null_sep:
        sys.stdout.write("\0".join(r["path"] for r in records) + "\0")
        return 0
    return _emit_text("\n".join(r["path"] for r in records), quiet=quiet)


def _cmd_next(args: argparse.Namespace, reg: JDRegistry, *, mode: str, quiet: bool) -> int:
    tax, local = reg.route(args.scope, explicit_system=getattr(args, "system", None))
    slot = tax.next_slot(local)
    if mode == "json":
        return _emit_json({"scope": args.scope, "system": tax.system, "next": slot}, quiet=quiet)
    return _emit_text(slot, quiet=quiet)


def _cmd_add(args: argparse.Namespace, reg: JDRegistry, *, mode: str, quiet: bool) -> int:
    tax, local_parent = reg.route(args.parent, explicit_system=getattr(args, "system", None))
    if args.area:
        if args.explicit_id is not None:
            raise JDUsageError("--id cannot be used with --area")
        created: AreaRecord | CategoryRecord | JDEntry = tax.add_area(
            local_parent, args.name, description=args.description, dry_run=args.dry_run, backup=args.backup
        )
    else:
        created = tax.add(
            local_parent,
            args.name,
            explicit_id=args.explicit_id,
            description=args.description,
            dry_run=args.dry_run,
            backup=args.backup,
        )
    if mode == "json":
        return _emit_json(
            {"added": created.to_dict(), "index": str(tax.index_path), "dry_run": args.dry_run},
            quiet=quiet,
        )
    return _emit_text(_record_id(created), quiet=quiet)


def _cmd_edit(args: argparse.Namespace, reg: JDRegistry, *, mode: str, quiet: bool) -> int:
    tax, local_target = reg.route(args.target, explicit_system=getattr(args, "system", None))
    updated = tax.edit(
        local_target,
        name=args.new_name,
        description=args.description,
        dry_run=args.dry_run,
        backup=args.backup,
    )
    if mode == "json":
        return _emit_json(
            {"updated": updated.to_dict(), "index": str(tax.index_path), "dry_run": args.dry_run},
            quiet=quiet,
        )
    rec_id = _record_id(updated)
    if mode == "plain":
        return _emit_text(f"{rec_id}\t{updated.name}\t{updated.description}", quiet=quiet)
    desc_suffix = f"  - {updated.description}" if updated.description else ""
    return _emit_text(f"{rec_id}  {updated.name}{desc_suffix}", quiet=quiet)


def _cmd_rm(args: argparse.Namespace, reg: JDRegistry, *, mode: str, quiet: bool) -> int:
    tax, local_target = reg.route(args.target, explicit_system=getattr(args, "system", None))
    removed = tax.remove(local_target, force=args.force, dry_run=args.dry_run, backup=args.backup)
    if mode == "json":
        return _emit_json(
            {"removed": removed.to_dict(), "index": str(tax.index_path), "dry_run": args.dry_run},
            quiet=quiet,
        )
    return _emit_text(_record_id(removed), quiet=quiet)


def main(argv: list[str] | None = None) -> None:
    parser = build_parser()
    args = parser.parse_args(argv)
    mode = _output_mode(args)
    as_json = mode == "json"
    quiet = bool(getattr(args, "quiet", False))
    allow_stdin = args.command in ("ls", "search", "path", "next")

    try:
        reg = _load_registry(args, allow_stdin=allow_stdin)
        handlers = {
            "ls": _cmd_ls,
            "search": _cmd_search,
            "path": _cmd_path,
            "next": _cmd_next,
            "add": _cmd_add,
            "edit": _cmd_edit,
            "rm": _cmd_rm,
        }
        code = handlers[args.command](args, reg, mode=mode, quiet=quiet)
        sys.exit(code)
    except JDUsageError as exc:
        sys.exit(_emit_error(str(exc), as_json=as_json, exit_code=2))
    except (JDError, FileNotFoundError, OSError) as exc:
        sys.exit(_emit_error(str(exc), as_json=as_json, exit_code=1))


if __name__ == "__main__":
    main()
