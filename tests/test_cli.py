"""Tests for `jd` Unix CLI contracts: piping, streams, exit codes, flags, and CRUD."""

from __future__ import annotations

import io
import json
from pathlib import Path

import pytest

from jd_cli.cli import build_parser, main
from tests.test_taxonomy import EXAMPLE_INDEX, write_sample_index


def _run_cli(argv: list[str], capsys, monkeypatch: pytest.MonkeyPatch | None = None, stdin: str | None = None):
    if stdin is not None and monkeypatch is not None:
        buf = io.StringIO(stdin)
        buf.isatty = lambda: False  # type: ignore[method-assign]
        monkeypatch.setattr("sys.stdin", buf)
    with pytest.raises(SystemExit) as exc:
        main(argv)
    captured = capsys.readouterr()
    return exc.value.code, captured.out, captured.err


def test_global_flags_before_and_after_subcommand() -> None:
    parser = build_parser()
    a1 = parser.parse_args(["--json", "-q", "ls", "10-19"])
    a2 = parser.parse_args(["ls", "10-19", "--json", "-q"])
    assert getattr(a1, "as_json", False) is True
    assert getattr(a2, "as_json", False) is True
    assert getattr(a1, "quiet", False) is True
    assert getattr(a2, "quiet", False) is True


def test_unix_pipes_add_to_path_and_ls_to_path_null(tmp_path: Path, capsys, monkeypatch: pytest.MonkeyPatch) -> None:
    idx = write_sample_index(tmp_path)
    root = tmp_path / "vault"
    root.mkdir()

    # Plain add prints bare ID only -> pipeable into jd path
    code, out, err = _run_cli(["add", "12", "utility bills", "--plain", "--index", str(idx), "--root", str(root)], capsys)
    assert code == 0 and err == ""
    assert out.strip() == "12.01"

    # Pipe output of add straight into jd path
    code, path_out, err = _run_cli(
        ["path", "--index", str(idx), "--root", str(root)], capsys, monkeypatch, stdin=out
    )
    assert code == 0 and err == ""
    resolved = Path(path_out.strip())
    assert resolved == root / "10-19 finance/12 receipts/12.01 utility bills"
    resolved.mkdir(parents=True)

    # Pipe jd ls TSV straight into jd path --missing -0 (only non-existent dirs, NUL-delimited)
    code, ls_out, _ = _run_cli(["ls", "--plain", "--index", str(idx), "--root", str(root)], capsys)
    assert code == 0
    assert "12.01\tutility bills\t12\t10-19" in ls_out

    code, missing_out, err = _run_cli(
        ["path", "--missing", "-0", "--index", str(idx), "--root", str(root)], capsys, monkeypatch, stdin=ls_out
    )
    assert code == 0 and err == ""
    paths = [p for p in missing_out.split("\0") if p]
    assert str(resolved) not in paths
    assert any(p.endswith("11.01 checking") for p in paths)


def test_stdin_index_filter_and_markdown_render(tmp_path: Path, capsys, monkeypatch: pytest.MonkeyPatch) -> None:
    code, out, err = _run_cli(
        ["--index", "-", "ls", "10-19", "--format", "markdown"],
        capsys,
        monkeypatch,
        stdin=EXAMPLE_INDEX.read_text(encoding="utf-8"),
    )
    assert code == 0 and err == ""
    assert "# 10-19 finance" in out
    assert "- 11.01 checking" in out
    assert "20-29" not in out


def test_errors_go_to_stderr_even_with_json_and_exit_codes_match_posix(tmp_path: Path, capsys) -> None:
    idx = write_sample_index(tmp_path)

    # Runtime error (exit 1): unknown ID with --json must keep stdout empty
    code, out, err = _run_cli(["path", "99.99", "--json", "--index", str(idx)], capsys)
    assert code == 1
    assert out == ""
    assert "Unknown JD target" in json.loads(err)["error"]

    # Usage error (exit 2): mutually exclusive flags & empty name
    code, out, err = _run_cli(["ls", "--areas", "--categories", "--index", str(idx)], capsys)
    assert code == 2
    assert out == ""
    assert "cannot be used together" in err

    code, out, err = _run_cli(["add", "11", "   ", "--index", str(idx)], capsys)
    assert code == 2
    assert out == ""
    assert "empty" in err


def test_quiet_flag_and_double_dash_separator(tmp_path: Path, capsys) -> None:
    idx = write_sample_index(tmp_path)

    code, out, err = _run_cli(["ls", "-q", "--index", str(idx)], capsys)
    assert code == 0 and out == "" and err == ""

    # Names starting with '-' work after '--'
    code, out, err = _run_cli(["add", "--index", str(idx), "--json", "--", "11", "-weird-name"], capsys)
    assert code == 0 and err == ""
    assert json.loads(out)["added"]["name"] == "-weird-name"


def test_full_json_crud_cycle(tmp_path: Path, capsys) -> None:
    idx = write_sample_index(tmp_path)

    code, out, _ = _run_cli(["add", "--area", "30-39", "archive", "--json", "--index", str(idx)], capsys)
    added_payload = json.loads(out)
    assert code == 0 and added_payload["added"]["area"] == "30-39"
    assert added_payload["index"] == str(idx.resolve())

    code, out, _ = _run_cli(["next", "30-39", "--json", "--index", str(idx)], capsys)
    assert code == 0 and json.loads(out)["next"] == "30"

    code, out, _ = _run_cli(["edit", "30-39", "--name", "cold storage", "--json", "--index", str(idx)], capsys)
    edit_payload = json.loads(out)
    assert code == 0 and edit_payload["updated"]["name"] == "cold storage"
    assert edit_payload["index"] == str(idx.resolve())

    code, out, _ = _run_cli(["rm", "30-39", "--json", "--index", str(idx)], capsys)
    rm_payload = json.loads(out)
    assert code == 0 and rm_payload["removed"]["area"] == "30-39"
    assert rm_payload["index"] == str(idx.resolve())


def test_cli_description_flags_and_search_output(tmp_path: Path, capsys) -> None:
    idx = write_sample_index(tmp_path)

    code, out, err = _run_cli(
        ["add", "11", "brokerage", "--desc", "stocks, ETFs, 1099-B", "--json", "--index", str(idx)],
        capsys,
    )
    assert code == 0 and err == ""
    added = json.loads(out)["added"]
    assert added["description"] == "stocks, ETFs, 1099-B"

    code, out, err = _run_cli(["search", "1099-B", "--plain", "--index", str(idx)], capsys)
    assert code == 0 and err == ""
    assert f"{added['id']}\tbrokerage\t11\t10-19\tstocks, ETFs, 1099-B" in out

    # Description-only edit works; omitting both --name and --desc exits 2
    code, out, err = _run_cli(["edit", added["id"], "--desc", "long-term equities", "--json", "--index", str(idx)], capsys)
    assert code == 0 and err == ""
    assert json.loads(out)["updated"]["description"] == "long-term equities"

    code, out, err = _run_cli(["edit", added["id"], "--index", str(idx)], capsys)
    assert code == 2 and out == "" and "Provide --name" in err
