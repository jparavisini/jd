"""Tests for JDTaxonomy (config discovery, queries, mutations, path resolution, rendering)."""

from __future__ import annotations

from pathlib import Path

import pytest

from jd_cli.taxonomy import JDError, JDTaxonomy, JDUsageError, resolve_config

SAMPLE_YAML = """\
# Top-level comment that must survive edits
areas:
  "10-19":
    name: finance
    categories:
      11:
        name: banking
        ids:
          1: checking
          2: savings
      12:
        name: receipts
        # Category-only comment
  "20-29":
    name: projects
    categories:
      21.web:
        name: website
        ids:
          "01": design
"""


def write_sample_index(tmp_path: Path, filename: str = "jd.yaml") -> Path:
    idx = tmp_path / filename
    idx.parent.mkdir(parents=True, exist_ok=True)
    idx.write_text(SAMPLE_YAML, encoding="utf-8")
    return idx


def test_resolve_config_precedence_and_fail_closed_root(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("JD_CONFIG", raising=False)
    monkeypatch.delenv("JD_INDEX", raising=False)
    monkeypatch.delenv("JD_ROOT", raising=False)
    monkeypatch.delenv("JD_SEPARATOR", raising=False)
    monkeypatch.setenv("XDG_CONFIG_HOME", str(tmp_path / "xdg"))

    vault = tmp_path / "docs"
    idx = write_sample_index(vault, "jd.yaml")
    nested = vault / "10-19 Finance/11 Banking"
    nested.mkdir(parents=True)

    # Upward directory walk finds jd.yaml
    cfg = resolve_config(cwd=nested)
    assert cfg.index == idx.resolve()
    assert cfg.root == vault.resolve()
    assert cfg.separator == " "

    # Explicit --root without an index inside it MUST NOT fall back elsewhere
    empty_root = tmp_path / "empty_root"
    empty_root.mkdir()
    cfg_empty = resolve_config(root_override=empty_root, cwd=nested)
    assert cfg_empty.index is None
    assert cfg_empty.root == empty_root.resolve()

    # XDG config file overrides upward walk and configures separator
    xdg_cfg = tmp_path / "xdg/jd/config.yaml"
    xdg_cfg.parent.mkdir(parents=True)
    xdg_cfg.write_text(f'root: "{vault}"\nindex: "{idx}"\nseparator: "_"\n', encoding="utf-8")
    cfg_xdg = resolve_config(cwd=empty_root)
    assert cfg_xdg.index == idx.resolve()
    assert cfg_xdg.separator == "_"


def test_load_queries_and_unknown_scope_fails(tmp_path: Path) -> None:
    tax = JDTaxonomy.load(write_sample_index(tmp_path), root=tmp_path)
    assert tax.get("12") is not None
    assert tax.get("12").is_category_only is True
    assert tax.get("21.web.01").name == "design"
    assert tax.next_slot("10-19") == "10"
    assert tax.next_slot("11") == "11.03"
    assert tax.next_slot("12") == "12.01"

    with pytest.raises(JDError, match="Unknown scope"):
        tax.entries("99")
    with pytest.raises(JDError, match="Unknown scope"):
        tax.categories("90-99")


def test_add_rename_remove_preserve_comments_and_dry_run_is_pure(tmp_path: Path) -> None:
    idx = write_sample_index(tmp_path)
    tax = JDTaxonomy.load(idx, root=tmp_path)

    # Dry-run on ID-less category must not mutate YAML or in-memory state
    preview = tax.add("12", "utility bills", dry_run=True)
    assert preview.jd_id == "12.01"
    assert tax.get("12.01") is None
    assert "ids:" not in idx.read_text(encoding="utf-8").split("12:")[1].split("20-29")[0]

    # Real mutations: add area, category, leaf ID, rename, remove
    area = tax.add_area("30-39", "archive")
    assert area.area_range == "30-39"
    cat = tax.add("30-39", "legacy", explicit_id="31")
    assert cat.cat_prefix == "31"
    leaf = tax.add("12", "utility bills")
    assert leaf.jd_id == "12.01"
    assert tax.add("11", "taxes", explicit_id="11.09").jd_id == "11.09"

    with pytest.raises(JDError, match="already exists"):
        tax.add("11", "dup", explicit_id="11.09")
    with pytest.raises(JDUsageError, match="Invalid ID slot"):
        tax.add("11", "bad", explicit_id="nope")

    # Rename leaf, category, and area
    assert tax.rename("11.09", "annual taxes").name == "annual taxes"
    assert tax.rename("31", "old files").name == "old files"
    assert tax.rename("30-39", "cold storage").name == "cold storage"

    # Remove non-empty category fails without --force
    with pytest.raises(JDError, match="--force"):
        tax.remove("11")

    tax.remove("12.01")
    assert tax.get("12.01") is None
    assert tax.get("12").is_category_only is True

    tax.remove("30-39", force=True)
    assert tax.get_area("30-39") is None

    # Comments survived, and no .bak litter created unless requested
    saved = idx.read_text(encoding="utf-8")
    assert "# Top-level comment that must survive edits" in saved
    assert "# Category-only comment" in saved
    assert not idx.with_suffix(".yaml.bak").exists()


def test_resolve_path_handles_space_underscore_dash_and_separator(tmp_path: Path) -> None:
    idx = write_sample_index(tmp_path)
    root = tmp_path / "vault"
    (root / "10-19 Finance/11 Banking").mkdir(parents=True)
    (root / "20-29_projects/21.web_website").mkdir(parents=True)

    tax_space = JDTaxonomy.load(idx, root=root, separator=" ")
    assert tax_space.resolve_path("11.01") == root / "10-19 Finance/11 Banking/11.01 checking"
    assert tax_space.resolve_path("21.web.01") == root / "20-29_projects/21.web_website/21.web.01 design"

    tax_under = JDTaxonomy.load(idx, root=root, separator="_")
    assert tax_under.resolve_path("11.01") == root / "10-19 Finance/11 Banking/11.01_checking"
    assert tax_under.resolve_path("12") == root / "10-19 Finance/12_receipts"


def test_render_indented_and_markdown_whole_and_scoped(tmp_path: Path) -> None:
    tax = JDTaxonomy.loads(SAMPLE_YAML, root=tmp_path)
    indented = tax.render_indented()
    assert "10-19 finance\n  11 banking\n    11.01 checking\n" in indented
    md_scoped = tax.render_markdown("10-19")
    assert "# 10-19 finance" in md_scoped
    assert "- 12 receipts" in md_scoped
    assert "20-29" not in md_scoped
