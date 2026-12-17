"""End-to-end tests for multi-system (SYS.AC.ID) routing, pipelines, and real-world JD workflows."""

from __future__ import annotations

import io
import json
import shutil
from pathlib import Path

import pytest

from jd_cli.cli import main
from jd_cli.taxonomy import JDError, JDTaxonomy, JDUsageError, resolve_registry, split_system_prefix

EXAMPLES_DIR = Path(__file__).resolve().parent.parent / "examples"


def _run_cli(argv: list[str], capsys, monkeypatch: pytest.MonkeyPatch | None = None, stdin: str | None = None):
    if stdin is not None and monkeypatch is not None:
        buf = io.StringIO(stdin)
        buf.isatty = lambda: False  # type: ignore[method-assign]
        monkeypatch.setattr("sys.stdin", buf)
    with pytest.raises(SystemExit) as exc:
        main(argv)
    captured = capsys.readouterr()
    return exc.value.code, captured.out, captured.err


def _setup_two_systems(tmp_path: Path) -> tuple[Path, Path, Path, Path, Path]:
    home_root = tmp_path / "home_vault"
    work_root = tmp_path / "work_vault"
    home_root.mkdir()
    work_root.mkdir()

    home_idx = home_root / "index.yaml"
    work_idx = work_root / "jd.yaml"
    shutil.copyfile(EXAMPLES_DIR / "index.yaml", home_idx)
    shutil.copyfile(EXAMPLES_DIR / "work.yaml", work_idx)

    cfg = tmp_path / "config.yaml"
    cfg.write_text(
        f"""\
default: H01
separator: " "
systems:
  H01:
    name: home
    root: "{home_root}"
    index: "{home_idx}"
  W01:
    name: work
    root: "{work_root}"
    index: "{work_idx}"
    separator: "_"
""",
        encoding="utf-8",
    )
    return cfg, home_root, work_root, home_idx, work_idx


def test_split_system_prefix_distinguishes_sys_from_numeric_and_suffixed_ids() -> None:
    assert split_system_prefix("W01") == ("W01", "")
    assert split_system_prefix("w01.11.01") == ("W01", "11.01")
    assert split_system_prefix("W01.21.web.01") == ("W01", "21.web.01")
    assert split_system_prefix("W01.10-19") == ("W01", "10-19")
    assert split_system_prefix("21.web.01") == (None, "21.web.01")
    assert split_system_prefix("11.01") == (None, "11.01")


def test_registry_cwd_detection_and_system_conflict_errors(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("JD_INDEX", raising=False)
    monkeypatch.delenv("JD_ROOT", raising=False)
    monkeypatch.delenv("JD_SYSTEM", raising=False)
    cfg, home_root, work_root, _, work_idx = _setup_two_systems(tmp_path)

    # Outside both roots -> uses default H01
    reg_default = resolve_registry(config_path=cfg, cwd=tmp_path)
    assert reg_default.active_key == "H01"
    assert reg_default.get_taxonomy().system == "H01"

    # Inside work_root -> auto-selects W01
    nested_work = work_root / "10-19_clients/11_active"
    nested_work.mkdir(parents=True)
    reg_work = resolve_registry(config_path=cfg, cwd=nested_work)
    assert reg_work.active_key == "W01"
    assert reg_work.get_taxonomy().separator == "_"

    # Explicit conflict between target prefix and --system fails with JDUsageError
    with pytest.raises(JDUsageError, match="conflicts with --system"):
        reg_default.route("W01.11.01", explicit_system="H01")

    # YAML declaring system: W01 conflicts with system_override="H01"
    with pytest.raises(JDError, match="conflicting"):
        JDTaxonomy.load(work_idx, root=work_root, system_override="H01")


def test_multisystem_cli_ls_search_all_and_cross_system_path_pipeline(
    tmp_path: Path, capsys, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.delenv("JD_INDEX", raising=False)
    monkeypatch.delenv("JD_ROOT", raising=False)
    monkeypatch.delenv("JD_SYSTEM", raising=False)
    cfg, home_root, work_root, _, _ = _setup_two_systems(tmp_path)

    # 1. List configured systems
    code, out, err = _run_cli(["ls", "--systems", "--json", "--config", str(cfg)], capsys)
    assert code == 0 and err == ""
    systems = json.loads(out)["systems"]
    assert [s["system"] for s in systems] == ["H01", "W01"]
    assert systems[0]["default"] is True

    # 2. Cross-system search hits BOTH H01 (finance/1099-INT) and W01 (2025 corporate taxes)
    code, out, err = _run_cli(["search", "tax", "--all", "--plain", "--config", str(cfg)], capsys)
    assert code == 0 and err == ""
    assert "W01.91.10\t2025 corporate taxes" in out

    # 3. Pipe ls --all directly into jd path --missing -0 -> resolves paths in BOTH roots with per-system separators
    code, ls_all, err = _run_cli(["ls", "--all", "--plain", "--config", str(cfg)], capsys)
    assert code == 0 and err == ""
    assert "H01.11.01\tchecking" in ls_all
    assert "W01.11.01\tacme corp" in ls_all

    code, missing_paths, err = _run_cli(
        ["path", "--missing", "-0", "--config", str(cfg)], capsys, monkeypatch, stdin=ls_all
    )
    assert code == 0 and err == ""
    paths = [p for p in missing_paths.split("\0") if p]
    assert str(home_root / "10-19 finance/11 banking/11.01 checking") in paths
    assert str(work_root / "10-19_clients/11_active/11.01_acme_corp") in paths

    # 4. Prefix-prefixed leaf folder on disk (W01.11.01_acme_corp) is also matched by resolve_path
    prefixed_leaf = work_root / "10-19_clients/11_active/W01.11.01_acme_corp"
    prefixed_leaf.mkdir(parents=True)
    code, out, err = _run_cli(["path", "W01.11.01", "--json", "--config", str(cfg)], capsys)
    assert code == 0 and err == ""
    payload = json.loads(out)
    assert payload["exists"] is True
    assert payload["path"] == str(prefixed_leaf)
    assert payload["system"] == "W01"

    # 5. System root resolution (jd path W01)
    code, out, err = _run_cli(["path", "W01", "--plain", "--config", str(cfg)], capsys)
    assert code == 0 and err == ""
    assert out.strip() == str(work_root)


def test_multisystem_crud_routing_and_extract_workflow(
    tmp_path: Path, capsys, monkeypatch: pytest.MonkeyPatch
) -> None:
    """Exercises real-world filing, spin-up, promotion/tombstone, and markdown rendering across H01 and W01."""
    monkeypatch.delenv("JD_INDEX", raising=False)
    monkeypatch.delenv("JD_ROOT", raising=False)
    monkeypatch.delenv("JD_SYSTEM", raising=False)
    cfg, _, work_root, home_idx, work_idx = _setup_two_systems(tmp_path)

    # Next slot & add routed directly via W01. prefix (without --system)
    code, out, _ = _run_cli(["next", "W01.11", "--plain", "--config", str(cfg)], capsys)
    assert code == 0 and out.strip() == "W01.11.03"

    code, out, err = _run_cli(
        ["add", "W01.11", "initech", "--desc", "discovery audit, Q2", "--plain", "--config", str(cfg)],
        capsys,
    )
    assert code == 0 and err == "" and out.strip() == "W01.11.03"

    # Pipe newly added W01 ID straight into jd path
    code, path_out, err = _run_cli(["path", "--config", str(cfg)], capsys, monkeypatch, stdin=out)
    assert code == 0 and err == ""
    assert path_out.strip() == str(work_root / "10-19_clients/11_active/11.03_initech")

    # Tombstone pattern in H01 when promoting a category into W01
    code, out, err = _run_cli(
        ["edit", "H01.21.web", "--desc", "moved to W01.11", "--json", "--config", str(cfg)],
        capsys,
    )
    assert code == 0 and err == ""
    edit_payload = json.loads(out)
    assert edit_payload["index"] == str(home_idx.resolve())
    assert edit_payload["updated"]["description"] == "moved to W01.11"

    # Add new area to W01 and remove it
    code, out, err = _run_cli(
        ["add", "--area", "W01.30-39", "archive", "--json", "--config", str(cfg)],
        capsys,
    )
    assert code == 0 and err == ""
    assert json.loads(out)["index"] == str(work_idx.resolve())
    assert json.loads(out)["added"]["area"] == "W01.30-39"

    code, out, err = _run_cli(["rm", "W01.30-39", "--plain", "--config", str(cfg)], capsys)
    assert code == 0 and err == "" and out.strip() == "W01.30-39"

    # Render markdown across all systems
    code, md_all, err = _run_cli(["ls", "--all", "--format", "markdown", "--config", str(cfg)], capsys)
    assert code == 0 and err == ""
    assert "# H01.10-19 finance" in md_all
    assert "# W01.10-19 clients" in md_all
    assert "- W01.11.03 initech: discovery audit, Q2" in md_all

    # Mutually exclusive --all with --system or scope exits 2
    code, out, err = _run_cli(["search", "tax", "--all", "--system", "W01", "--config", str(cfg)], capsys)
    assert code == 2 and out == "" and "--all cannot be combined with --system" in err

    code, out, err = _run_cli(["ls", "W01", "--all", "--config", str(cfg)], capsys)
    assert code == 2 and out == "" and "--all cannot be combined with a positional scope" in err
