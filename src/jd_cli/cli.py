"""Unix command-line interface for Johnny.Decimal taxonomies."""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path
from typing import Any

from jd_cli import __version__
from jd_cli.taxonomy import (
    AreaRecord,
    CategoryRecord,
    JDEntry,
    JDError,
    JDTaxonomy,
    JDUsageError,
    resolve_config,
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
        return rec.area_range
    if isinstance(rec, CategoryRecord):
        return rec.cat_prefix
    return rec.jd_id


def _load_taxonomy(args: argparse.Namespace, *, allow_stdin: bool) -> JDTaxonomy:
    raw_index = getattr(args, "index", None)
    cfg = resolve_config(
        config_path=getattr(args, "config", None),
        index_override=raw_index,
        root_override=getattr(args, "root", None),
        separator_override=getattr(args, "separator", None),
    )
    if str(raw_index or "") == "-":
        if not allow_stdin:
            raise JDUsageError("Cannot mutate a taxonomy read from stdin (--index -)")
        return JDTaxonomy.loads(sys.stdin.read(), root=cfg.root, separator=cfg.separator)
    if cfg.index is None:
        raise JDError(
            "No Johnny.Decimal index found (set --index, $JD_INDEX, ~/.config/jd/config.yaml, "
            "or place jd.yaml/index.yaml in this directory)"
        )
    return JDTaxonomy.load(cfg.index, root=cfg.root, separator=cfg.separator)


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


def build_parser() -> argparse.ArgumentParser:
    common = argparse.ArgumentParser(add_help=False)
    common.add_argument("--config", type=Path, default=argparse.SUPPRESS, help="Config YAML path")
    common.add_argument("--index", type=str, default=argparse.SUPPRESS, help="Taxonomy YAML path (or '-' for stdin)")
    common.add_argument("--root", type=Path, default=argparse.SUPPRESS, help="Root directory for resolving paths")
    common.add_argument("--separator", type=str, default=argparse.SUPPRESS, help="Folder name separator (default: ' ')")
    common.add_argument("--json", action="store_true", dest="as_json", default=argparse.SUPPRESS, help="JSON output")
    common.add_argument("--plain", action="store_true", default=argparse.SUPPRESS, help="Plain TSV/line output")
    common.add_argument("-q", "--quiet", action="store_true", default=argparse.SUPPRESS, help="Suppress stdout on success")

    parser = argparse.ArgumentParser(
        prog="jd",
        parents=[common],
        description="A versatile Unix CLI for Johnny.Decimal systems.",
    )
    parser.add_argument("--version", action="version", version=f"%(prog)s {__version__}")

    sub = parser.add_subparsers(dest="command", required=True)

    p_ls = sub.add_parser("ls", parents=[common], help="List or render areas, categories, or entries")
    p_ls.add_argument("scope", nargs="?", default=None, help="Optional area, category, or ID")
    p_ls.add_argument("--areas", action="store_true", help="List top-level areas only")
    p_ls.add_argument("--categories", action="store_true", help="List categories only")
    p_ls.add_argument(
        "--format",
        choices=("table", "tsv", "indented", "markdown", "json"),
        default=None,
        help="Output format (default: table on TTY, tsv when piped)",
    )

    p_search = sub.add_parser("search", parents=[common], help="Search entries by keyword or ID")
    p_search.add_argument("query", type=str, help="Search terms or ID prefix")
    p_search.add_argument("--limit", type=int, default=20, help="Maximum matches (default: 20)")

    p_path = sub.add_parser("path", parents=[common], help="Resolve filesystem paths for JD targets")
    p_path.add_argument("targets", nargs="*", help="Area, category, or ID (reads stdin if omitted or '-')")
    p_path.add_argument("--exists", action="store_true", help="Only emit paths that exist on disk")
    p_path.add_argument("--missing", action="store_true", help="Only emit paths that do not exist on disk")
    p_path.add_argument("-0", "--null", action="store_true", dest="null_sep", help="Separate paths with NUL byte")

    p_next = sub.add_parser("next", parents=[common], help="Show next unused category (area) or ID (category)")
    p_next.add_argument("scope", type=str, help="Area range (e.g. 10-19) or category (e.g. 11)")

    p_add = sub.add_parser("add", parents=[common], help="Add an area, category, or ID")
    p_add.add_argument("parent", type=str, help="Parent area/category, or new area range with --area")
    p_add.add_argument("name", type=str, help="Descriptive name")
    p_add.add_argument("--id", dest="explicit_id", default=None, help="Explicit slot (e.g. 11.05, 05, or 15)")
    p_add.add_argument("--desc", "--description", dest="description", default=None, help="Optional description/keywords")
    p_add.add_argument("--area", action="store_true", help="Create a new top-level area (NN-NN)")
    p_add.add_argument("--dry-run", action="store_true", help="Preview without writing")
    p_add.add_argument("--backup", action="store_true", help="Write a .bak copy before saving")

    p_edit = sub.add_parser("edit", parents=[common], help="Update name and/or description of an area, category, or ID")
    p_edit.add_argument("target", type=str, help="Area, category, or ID")
    p_edit.add_argument("--name", dest="new_name", default=None, help="New descriptive name")
    p_edit.add_argument("--desc", "--description", dest="description", default=None, help="Set or clear (\"\") description")
    p_edit.add_argument("--dry-run", action="store_true", help="Preview without writing")
    p_edit.add_argument("--backup", action="store_true", help="Write a .bak copy before saving")

    p_rm = sub.add_parser("rm", parents=[common], help="Remove an area, category, or ID")
    p_rm.add_argument("target", type=str, help="Area, category, or ID")
    p_rm.add_argument("--force", action="store_true", help="Allow removing non-empty areas or categories")
    p_rm.add_argument("--dry-run", action="store_true", help="Preview without writing")
    p_rm.add_argument("--backup", action="store_true", help="Write a .bak copy before saving")

    return parser


def _cmd_ls(args: argparse.Namespace, tax: JDTaxonomy, *, mode: str, quiet: bool) -> int:
    if args.areas and args.categories:
        raise JDUsageError("--areas and --categories cannot be used together")

    fmt = args.format
    if fmt is None:
        fmt = "json" if mode == "json" else ("tsv" if mode == "plain" else "table")
    elif mode == "json" and fmt != "json":
        raise JDUsageError("--json conflicts with --format")

    if fmt in ("indented", "markdown"):
        if args.areas or args.categories:
            raise JDUsageError(f"--format {fmt} cannot be combined with --areas or --categories")
        rendered = tax.render_indented(args.scope) if fmt == "indented" else tax.render_markdown(args.scope)
        return _emit_text(rendered, quiet=quiet, end="")

    if args.areas:
        if args.scope:
            area = tax.get_area(args.scope)
            if area is None:
                raise JDError(f"Unknown area: '{args.scope}'")
            items = [area]
        else:
            items = tax.areas()
        if fmt == "json":
            return _emit_json({"areas": [a.to_dict() for a in items]}, quiet=quiet)
        lines = [
            f"{a.area_range}\t{a.name}\t{a.description}"
            if fmt == "tsv"
            else f"{a.area_range}  {a.name}{f'  - {a.description}' if a.description else ''}"
            for a in items
        ]
        return _emit_text("\n".join(lines), quiet=quiet)

    if args.categories:
        cats = tax.categories(args.scope)
        if fmt == "json":
            return _emit_json({"categories": [c.to_dict() for c in cats]}, quiet=quiet)
        if fmt == "tsv":
            lines = [
                f"{c.cat_prefix}\t{c.name}\t{c.area_range}\t{str(c.has_ids).lower()}\t{c.description}"
                for c in cats
            ]
        else:
            lines = [
                f"{c.cat_prefix:<8} {c.name}{'' if c.has_ids else ' (category-only)'}"
                f"  [{c.area_range} {c.area_name}]{f'  - {c.description}' if c.description else ''}"
                for c in cats
            ]
        return _emit_text("\n".join(lines), quiet=quiet)

    entries = tax.entries(args.scope)
    if fmt == "json":
        return _emit_json({"entries": [e.to_dict() for e in entries]}, quiet=quiet)
    if fmt == "tsv":
        lines = [f"{e.jd_id}\t{e.name}\t{e.cat_prefix}\t{e.area_range}\t{e.description}" for e in entries]
    else:
        lines = [
            f"{e.jd_id:<8} {e.name}  ({e.area_range} / {e.cat_prefix} {e.cat_name})"
            f"{f'  - {e.description}' if e.description else ''}"
            for e in entries
        ]
    return _emit_text("\n".join(lines), quiet=quiet)


def _cmd_search(args: argparse.Namespace, tax: JDTaxonomy, *, mode: str, quiet: bool) -> int:
    matches = tax.search(args.query, limit=args.limit)
    if mode == "json":
        return _emit_json({"query": args.query, "entries": [e.to_dict() for e in matches]}, quiet=quiet)
    if mode == "plain":
        lines = [f"{e.jd_id}\t{e.name}\t{e.cat_prefix}\t{e.area_range}\t{e.description}" for e in matches]
    else:
        lines = [
            f"{e.jd_id:<8} {e.name}  ({e.area_range} / {e.cat_prefix} {e.cat_name})"
            f"{f'  - {e.description}' if e.description else ''}"
            for e in matches
        ]
    return _emit_text("\n".join(lines), quiet=quiet)


def _cmd_path(args: argparse.Namespace, tax: JDTaxonomy, *, mode: str, quiet: bool) -> int:
    if args.exists and args.missing:
        raise JDUsageError("--exists and --missing cannot be used together")
    if args.null_sep and mode == "json":
        raise JDUsageError("--null cannot be combined with --json")

    raw_index = getattr(args, "index", None)
    targets, from_stdin = _read_path_targets(args.targets, index_from_stdin=(str(raw_index or "") == "-"))

    records: list[dict[str, Any]] = []
    for target in targets:
        resolved = tax.resolve_path(target)
        exists = resolved.is_dir()
        if args.exists and not exists:
            continue
        if args.missing and exists:
            continue
        records.append({"target": target, "path": str(resolved), "exists": exists})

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


def _cmd_next(args: argparse.Namespace, tax: JDTaxonomy, *, mode: str, quiet: bool) -> int:
    slot = tax.next_slot(args.scope)
    if mode == "json":
        return _emit_json({"scope": args.scope, "next": slot}, quiet=quiet)
    return _emit_text(slot, quiet=quiet)


def _cmd_add(args: argparse.Namespace, tax: JDTaxonomy, *, mode: str, quiet: bool) -> int:
    if args.area:
        if args.explicit_id is not None:
            raise JDUsageError("--id cannot be used with --area")
        created: AreaRecord | CategoryRecord | JDEntry = tax.add_area(
            args.parent, args.name, description=args.description, dry_run=args.dry_run, backup=args.backup
        )
    else:
        created = tax.add(
            args.parent,
            args.name,
            explicit_id=args.explicit_id,
            description=args.description,
            dry_run=args.dry_run,
            backup=args.backup,
        )
    if mode == "json":
        return _emit_json({"added": created.to_dict(), "index": str(tax.index_path), "dry_run": args.dry_run}, quiet=quiet)
    return _emit_text(_record_id(created), quiet=quiet)


def _cmd_edit(args: argparse.Namespace, tax: JDTaxonomy, *, mode: str, quiet: bool) -> int:
    updated = tax.edit(
        args.target,
        name=args.new_name,
        description=args.description,
        dry_run=args.dry_run,
        backup=args.backup,
    )
    if mode == "json":
        return _emit_json({"updated": updated.to_dict(), "index": str(tax.index_path), "dry_run": args.dry_run}, quiet=quiet)
    rec_id = _record_id(updated)
    if mode == "plain":
        return _emit_text(f"{rec_id}\t{updated.name}\t{updated.description}", quiet=quiet)
    desc_suffix = f"  - {updated.description}" if updated.description else ""
    return _emit_text(f"{rec_id}  {updated.name}{desc_suffix}", quiet=quiet)


def _cmd_rm(args: argparse.Namespace, tax: JDTaxonomy, *, mode: str, quiet: bool) -> int:
    removed = tax.remove(args.target, force=args.force, dry_run=args.dry_run, backup=args.backup)
    if mode == "json":
        return _emit_json({"removed": removed.to_dict(), "index": str(tax.index_path), "dry_run": args.dry_run}, quiet=quiet)
    return _emit_text(_record_id(removed), quiet=quiet)


def main(argv: list[str] | None = None) -> None:
    parser = build_parser()
    args = parser.parse_args(argv)
    mode = _output_mode(args)
    as_json = mode == "json"
    quiet = bool(getattr(args, "quiet", False))
    allow_stdin = args.command in ("ls", "search", "path", "next")

    try:
        tax = _load_taxonomy(args, allow_stdin=allow_stdin)
        handlers = {
            "ls": _cmd_ls,
            "search": _cmd_search,
            "path": _cmd_path,
            "next": _cmd_next,
            "add": _cmd_add,
            "edit": _cmd_edit,
            "rm": _cmd_rm,
        }
        code = handlers[args.command](args, tax, mode=mode, quiet=quiet)
        sys.exit(code)
    except JDUsageError as exc:
        sys.exit(_emit_error(str(exc), as_json=as_json, exit_code=2))
    except (JDError, FileNotFoundError, OSError) as exc:
        sys.exit(_emit_error(str(exc), as_json=as_json, exit_code=1))


if __name__ == "__main__":
    main()
