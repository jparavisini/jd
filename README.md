# jd

A versatile Unix CLI for [Johnny.Decimal](https://johnnydecimal.com/) systems.

Single static Go binary for querying, searching, resolving paths, allocating slots, updating, and rendering single- or multi-system (`SYS.AC.ID`) Johnny.Decimal taxonomies from the shell, scripts, editors, or agent workflows. Backed by plain YAML files you point to via config, environment variables, flags, or `stdin`.

Includes a portable [Agent Skill](https://agentskills.io/) at `skills/johnny-decimal/SKILL.md`, also embedded directly in the binary (`jd --skill`).

## Design

- **8 composable commands:** `ls`, `search`, `path`, `next`, `add`, `edit`, `rm`, `doctor`.
- **Unix pipes by default:** Human tables on a TTY, tab-delimited or bare IDs/paths when piped (`--plain`), structured `--json` for tools, `-q` for exit-code checks, errors always on `stderr`.
- **Exit codes:** `0` success, `1` runtime/state error (missing index, unknown ID, duplicate slot), `2` usage/argument error.
- **Comment-preserving atomic writes:** Uses `yaml.v3` AST edits and atomic temp-file replacement; pass `--backup` to keep a `.bak` copy.
- **Full Johnny.Decimal support:** Single-system (`AC.ID`) and multi-system (`SYS.AC.ID`, `[A-Z][0-9][0-9]`), areas (`10-19`), categories (`11`), category-only folders, leaf IDs (`11.01`), suffixed categories (`21.web` -> `21.web.01`), optional `description` fields, and configurable folder separators (`" "`, `"_"`, `"-"`).

## Install

```bash
# Go toolchain:
go install github.com/jparavisini/jd/cmd/jd@latest

# Or download a prebuilt binary from GitHub Releases, or build from source:
go build -o ~/.local/bin/jd ./cmd/jd

# Optional Agent Skill:
npx skills add jparavisini/jd -g
# Or print the bundled SKILL.md directly from the binary:
jd --skill
```

## Configuration

`jd` resolves its taxonomy YAML and root directory in order:

1. Flags: `--index <path|->`, `--root <dir>`, `--system <SYS>`, `--separator <sep>`
2. Environment: `$JD_INDEX`, `$JD_ROOT`, `$JD_SYSTEM`, `$JD_SEPARATOR`
3. Config file (`--config`, `$JD_CONFIG`, or `${XDG_CONFIG_HOME:-~/.config}/jd/config.yaml`)
4. Upward search from the current directory for `.jd.yaml`, `jd.yaml`, or `index.yaml`

Single-system config:

```yaml
# ~/.config/jd/config.yaml
root: ~/documents
index: ~/documents/jd.yaml
separator: " "   # " " (default), "_", or "-"
```

Multi-system (`SYS.AC.ID`) config:

```yaml
# ~/.config/jd/config.yaml
default: H01
separator: " "
systems:
  H01:
    name: home
    root: ~/personal
    index: ~/personal/jd.yaml
  W01:
    name: work
    root: ~/work
    index: ~/work/jd.yaml
    separator: "_"
```

When `root` is set without `index`, `jd` checks only inside `root`. With `systems:` configured, running `jd` inside a system's `root` selects that system automatically; targeting a prefixed ID (`W01.11.01`) routes directly to `W01`.

## Usage & Pipelines

```bash
# Inspect and validate
jd ls --systems
jd ls --areas
jd ls 10-19
jd ls -q && echo "valid"

# Search and jump across one or all systems (fzf)
cd "$(jd search banking | fzf | jd path)"
cd "$(jd search taxes --all | fzf | jd path)"

# Add an entry and create its directory
mkdir -p "$(jd add 11 "statements" | jd path)"
mkdir -p "$(jd add W01.11 "new client" --desc "retainer, SOW" | jd path)"

# Create all missing directories across one or all systems (macOS & Linux, safe with spaces)
jd ls | jd path --missing -0 | xargs -0 mkdir -p
jd ls --all | jd path --missing -0 | xargs -0 mkdir -p

# Render indented or markdown index to any file or pipe
jd ls --format indented > INDEX.txt
jd ls --format markdown > INDEX.md
jd ls W01 --format markdown

# Use as a pure stdin filter
cat examples/index.yaml | jd --index - ls --json

# Manage areas, categories, and IDs
jd next 10-19
jd next W01.11
jd add --area 30-39 "archive" --desc "retired projects and records"
jd add 10-19 "taxes"
jd add 11 "statements" --id 11.05 --desc "monthly PDFs, 1099-INT" --dry-run
jd edit 11.01 --name "checking statements" --desc "primary checking account"
jd edit 11.02 --desc "high-yield savings and CDs"
jd rm 11.05
```

## Taxonomy YAML Format

See [examples/index.yaml](examples/index.yaml) (single-system) and [examples/work.yaml](examples/work.yaml) (multi-system `W01`). Try `jd --index examples/index.yaml ls`:

```yaml
# Optional for multi-system setups (SYS.AC.ID):
# system: H01
# name: home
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

## Releases

Push a semantic version tag (`git tag v0.1.0 && git push origin v0.1.0`) to trigger [.github/workflows/release.yml](.github/workflows/release.yml) via GoReleaser, building cross-platform binaries (`darwin`, `linux`, `windows` for `amd64`/`arm64`) and publishing a GitHub Release with SHA256 checksums.

## Development

```bash
go vet ./...
go test -race -v ./...
```

## License

MIT
