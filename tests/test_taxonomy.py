"""Tests for JDTaxonomy (config discovery, queries, mutations, path resolution, rendering)."""

from __future__ import annotations

import shutil
from pathlib import Path

import pytest

from jd_cli.taxonomy import JDError, JDTaxonomy, JDUsageError, resolve_config

EXAMPLE_INDEX = Path(__file__).resolve().parent.parent / "examples/index.yaml"


def write_sample_index(tmp_path: Path, filename: str = "index.yaml") -> Path:
    idx = tmp_path / filename
    idx.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(EXAMPLE_INDEX, idx)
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

    # Explicit --root checks only inside that directory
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

    # Edit leaf, category, and area
    assert tax.edit("11.09", name="annual taxes").name == "annual taxes"
    assert tax.edit("31", name="old files").name == "old files"
    assert tax.edit("30-39", name="cold storage").name == "cold storage"

    # Remove non-empty category fails without --force
    with pytest.raises(JDError, match="--force"):
        tax.remove("11")

    tax.remove("12.01")
    assert tax.get("12.01") is None
    assert tax.get("12").is_category_only is True

    tax.remove("30-39", force=True)
    assert tax.get_area("30-39") is None

    # Comments survive edits; .bak is written only with backup=True
    saved = idx.read_text(encoding="utf-8")
    assert "# Example Johnny.Decimal taxonomy" in saved
    assert "# Category without leaf IDs" in saved
    assert not idx.with_suffix(".yaml.bak").exists()


def test_resolve_path_handles_space_underscore_dash_separator_and_suffixed_disk_layout(tmp_path: Path) -> None:
    idx = write_sample_index(tmp_path)
    root = tmp_path / "vault"
    (root / "10-19 Finance/11 Banking").mkdir(parents=True)
    # Disk uses <cat_num>_<name>/<cat_num>.<slot>_<name> even when YAML key is suffixed (21.web)
    (root / "20-29_projects/21_other").mkdir(parents=True)
    (root / "20-29_projects/21_website/21.01_design").mkdir(parents=True)

    tax_space = JDTaxonomy.load(idx, root=root, separator=" ")
    assert tax_space.resolve_path("11.01") == root / "10-19 Finance/11 Banking/11.01 checking"
    assert tax_space.resolve_path("21.web.01") == root / "20-29_projects/21_website/21.01_design"

    tax_under = JDTaxonomy.load(idx, root=root, separator="_")
    assert tax_under.resolve_path("11.01") == root / "10-19 Finance/11 Banking/11.01_checking"
    assert tax_under.resolve_path("12") == root / "10-19 Finance/12_receipts"


def test_render_indented_and_markdown_whole_and_scoped(tmp_path: Path) -> None:
    tax = JDTaxonomy.loads(EXAMPLE_INDEX.read_text(encoding="utf-8"), root=tmp_path)
    indented = tax.render_indented()
    assert "10-19 finance - personal money, accounts, and tax filings\n  11 banking\n    11.01 checking\n" in indented
    assert "    11.02 savings - high-yield savings, CDs, APY, 1099-INT\n" in indented
    md_scoped = tax.render_markdown("10-19")
    assert "# 10-19 finance" in md_scoped
    assert "personal money, accounts, and tax filings" in md_scoped
    assert "- 11.02 savings: high-yield savings, CDs, APY, 1099-INT" in md_scoped
    assert "- 12 receipts" in md_scoped
    assert "20-29" not in md_scoped


def test_descriptions_roundtrip_and_search_ranking_partial_and_typos(tmp_path: Path) -> None:
    idx = write_sample_index(tmp_path)
    tax = JDTaxonomy.load(idx, root=tmp_path)

    # Search hits description keywords, partial multi-word queries, and typos
    assert tax.search("1099-INT")[0].jd_id == "11.02"
    assert tax.search("bank checking statements")[0].jd_id == "11.01"
    assert tax.search("savigns")[0].jd_id == "11.02"

    # Add with description creates mapping; without description stays scalar
    created = tax.add("11", "investments", description="brokerage, index funds, ETFs")
    assert created.description == "brokerage, index funds, ETFs"
    assert tax.search("etfs")[0].jd_id == created.jd_id

    # Update description without renaming, then clear description back to scalar
    updated = tax.edit("11.01", description="direct deposit, monthly statements")
    assert updated.name == "checking"
    assert updated.description == "direct deposit, monthly statements"
    assert tax.search("direct deposit")[0].jd_id == "11.01"

    # Category description is inserted right after name (before ids) on one unwrapped line
    long_desc = "checking, savings, wire transfers, account statements, routing numbers, monthly balances"
    tax.edit("11", description=long_desc)
    saved = idx.read_text(encoding="utf-8")
    assert f"name: banking\n        description: {long_desc}\n        ids:" in saved

    # Whole-word/plural match in description beats word-prefix/mid-word substring matches
    tax.add("20-29", "career")
    tax.add("11", "mastercard")
    tax.add("20-29", "automotive", description="cars, vehicles, maintenance")
    assert tax.search("car")[0].name == "automotive"

    # Entry description outranks parent category description
    tax.edit("11.02", description="wire transfers, international routing")
    assert tax.search("wire")[0].jd_id == "11.02"

    cleared = tax.edit("11.01", description="")
    assert cleared.description == ""
    assert "1: checking\n" in idx.read_text(encoding="utf-8")
