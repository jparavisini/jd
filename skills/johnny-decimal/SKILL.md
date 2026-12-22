---
name: johnny-decimal
description: >-
  Applies Johnny.Decimal principles and manages single- or multi-system
  (`SYS.AC.ID`) taxonomies via the `jd` CLI: design areas/categories/IDs,
  classify, search, resolve paths, allocate next slots, mutate, and render
  indexes. Triggers: "Johnny.Decimal", "JDex", "find the JD for", "add a new
  JD", "next JD number", "JD path", "jd search", "jd add", "render JD index".
  Don't use for classifying or filing inbox documents.
compatibility: Needs `jd` (`go install github.com/jparavisini/jd/cmd/jd@latest` or GitHub Release). Local files only.
metadata:
  version: "0.2"
---

# johnny-decimal

## Principles & definitions

Source: [johnnydecimal.com/documentation](https://johnnydecimal.com/documentation).

- **Notation (`AC.ID`):** `A` = Area (`00-09`..`90-99`), `C` = Category (`00`..`99`), `ID` = Item (`.00`..`.99`). Example: `15.22` is ID `22` in category `15`, area `10-19`.
- **Rule of ten & flat depth:** At most 10 areas, 10 categories per area, and 100 IDs per category. Never nest folders deeper than `Area -> Category -> ID`, and store files inside IDs rather than loose in areas or categories.
- **JDex (Index):** One authoritative index mapping every ID (globally `00.00`, per category `AC.00`). Mirror the same `AC.ID` numbers across files, notes, email, and tasks.
- **Findability over granularity:** Prefer fewer, broader categories and IDs over narrow splits. Numbers act as permanent addresses so items stay put as the system grows.
- **Standard zeros (optional housekeeping):** Area `00-09` holds system management; category `X0` manages its area; IDs `.00`–`.09` hold category metadata (`.00` index, `.01` inbox, `.02` tasks/projects, `.03` templates, `.04` links, `.05` AI, `.08` someday, `.09` archive), leaving `.11`–`.99` for content. Follow the existing index's numbering convention when adding to it.
- **Expansion:** Prefer **extend the end** (`AC.ID+ <label>`) for repeated sub-items under one ID. Add a second system (`SYS.AC.ID`, `[A-Z][0-9][0-9]`, e.g. `H01.11.11` vs `W01.11.11`) only for separate domains sharing tools or search.

## Using `jd`

Use `jd` for all taxonomy reads and writes; never hand-edit the taxonomy YAML.

- Query first (`--json` for structured output; `--all` spans all configured systems, `--system SYS` or a `SYS.` prefix targets one): `jd search "<q>" [--all] --json`, `jd ls [scope] [--systems|--areas|--categories|--all] [--format indented|markdown] --json`, `jd path <id> --json`, `jd next <scope> --json`, `jd doctor [--all] [--strict] --json`.
- If `jd search` returns no match, check `jd next <scope> --json` and propose an addition rather than guessing an ID.
- Mutate only after explicit user confirmation (`--dry-run` previews): `jd add <parent> "<name>" [--id SLOT] [--desc "..."] [--area] --json`, `jd edit <id> [--name "..."] [--desc "..."] --json`, `jd rm <id> [--force] --json`.
- Compose folder creation with `jd path`: `mkdir -p "$(jd path <id>)"`.
- On non-zero exit (`1` state/missing file, `2` usage), report `stderr` and stop.
