---
name: johnny-decimal
description: >-
  Manages any Johnny.Decimal taxonomy via the `jd` CLI: list, search, resolve
  paths, allocate next slots, add/rename/remove entries, and render indexes.
  Triggers: "find the JD for", "add a new JD", "next JD number", "JD path",
  "jd search", "jd add", "render JD index". Don't use for classifying or filing
  inbox documents.
compatibility: Needs `jd` (`uv tool install git+https://github.com/jparavisini/jd`). Local files only.
metadata:
  version: "0.2"
---

# johnny-decimal

Use `jd` for all Johnny.Decimal reads and writes; never hand-edit the taxonomy YAML.

- Query first (`--json` for structured output): `jd search "<q>" --json`, `jd ls [scope] [--areas|--categories] [--format indented|markdown] --json`, `jd path <id> --json`, `jd next <scope> --json`.
- If `jd search` returns no match, check `jd next <scope> --json` and propose an addition rather than guessing an ID.
- Mutate only after explicit user confirmation (`--dry-run` previews): `jd add <parent> "<name>" [--id SLOT] [--area] --json`, `jd rename <id> "<name>" --json`, `jd rm <id> [--force] --json`.
- Compose folder creation with `jd path`: `mkdir -p "$(jd path <id>)"`.
- On non-zero exit (`1` state/missing file, `2` usage), report `stderr` and stop.
