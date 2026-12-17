# jd

A versatile Unix CLI for [Johnny.Decimal](https://johnnydecimal.com/) systems.

Query, search, resolve paths, allocate slots, update, and render any Johnny.Decimal taxonomy from the shell, scripts, editors, or agent workflows. Backed by a plain YAML file you point to via config, environment variables, flags, or `stdin`.

Includes a portable [Agent Skill](https://agentskills.io/) at `skills/johnny-decimal/SKILL.md`.

## Design

- **7 composable commands:** `ls`, `search`, `path`, `next`, `add`, `edit`, `rm`.
- **Unix pipes by default:** Human tables on a TTY, tab-delimited or bare IDs/paths when piped (`--plain`), structured `--json` for tools, `-q` for exit-code checks, errors always on `stderr`.
- **Exit codes:** `0` success, `1` runtime/state error (missing index, unknown ID, duplicate slot), `2` usage/argument error.
- **Comment-preserving atomic writes:** Uses `ruamel.yaml` and atomic temp-file replacement; pass `--backup` to keep a `.bak` copy.
- **Full Johnny.Decimal support:** Areas (`10-19`), categories (`11`), category-only folders, leaf IDs (`11.01`), suffixed categories (`21.web` -> `21.web.01`), and configurable folder separators (`" "`, `"_"`, `"-"`).

## Install

```bash
uv tool install git+https://github.com/jparavisini/jd
# or editable from a local clone:
uv tool install -e /path/to/jd

# optional Agent Skill:
npx skills add jparavisini/jd -g
```

## Configuration

`jd` resolves its taxonomy YAML and root directory in order:

1. Flags: `--index <path|->`, `--root <dir>`, `--separator <sep>`
2. Environment: `$JD_INDEX`, `$JD_ROOT`, `$JD_SEPARATOR`
3. Config file (`--config`, `$JD_CONFIG`, or `${XDG_CONFIG_HOME:-~/.config}/jd/config.yaml`)
4. Upward search from the current directory for `.jd.yaml`, `jd.yaml`, or `index.yaml`

```yaml
# ~/.config/jd/config.yaml
root: ~/documents
index: ~/documents/jd.yaml
separator: " "   # " " (default), "_", or "-"
```

When `root` is set without `index`, `jd` checks only inside `root`.

## Usage & Pipelines

```bash
# Inspect and validate
jd ls --areas
jd ls 10-19
jd ls -q && echo "valid"

# Search and jump (fzf)
cd "$(jd search banking | fzf | jd path)"

# Add an entry and create its directory
mkdir -p "$(jd add 11 "statements" | jd path)"

# Create all missing directories (macOS & Linux, safe with spaces)
jd ls | jd path --missing -0 | xargs -0 mkdir -p

# Render indented or markdown index to any file or pipe
jd ls --format indented > INDEX.txt
jd ls --format markdown > INDEX.md
jd ls 10-19 --format markdown

# Use as a pure stdin filter
cat jd.yaml | jd --index - ls --json

# Manage areas, categories, and IDs
jd next 10-19
jd next 11
jd add --area 30-39 "archive" --desc "retired projects and records"
jd add 10-19 "taxes"
jd add 11 "statements" --id 11.05 --desc "monthly PDFs, 1099-INT" --dry-run
jd edit 11.01 --name "checking statements" --desc "primary checking account"
jd edit 11.02 --desc "high-yield savings and CDs"
jd rm 11.05
```

## Taxonomy YAML Format

See [examples/index.yaml](examples/index.yaml) (try `jd --index examples/index.yaml ls`):

```yaml
areas:
  "10-19":
    name: finance
    description: personal money, accounts, and tax filings
    categories:
      11:
        name: banking
        ids:
          1: checking
          2:
            name: savings
            description: high-yield savings, CDs, APY, 1099-INT
      12:
        name: receipts
  "20-29":
    name: projects
    categories:
      21.web:
        name: website
        ids:
          "01": design
```

## Development

```bash
uv run pytest -v
```

## License

MIT
