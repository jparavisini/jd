"""Validate skills/johnny-decimal/SKILL.md against the agentskills.io specification."""

from __future__ import annotations

import re
from pathlib import Path

import pytest
from ruamel.yaml import YAML

from jd_cli.cli import main

SKILL_DIR = Path(__file__).resolve().parent.parent / "skills/johnny-decimal"
ALLOWED_FIELDS = {"name", "description", "license", "compatibility", "metadata", "allowed-tools"}
NAME_RE = re.compile(r"^[a-z0-9]+(-[a-z0-9]+)*$")


def test_agent_skill_matches_spec() -> None:
    skill_md = SKILL_DIR / "SKILL.md"
    assert skill_md.is_file(), "Missing SKILL.md"

    text = skill_md.read_text(encoding="utf-8")
    assert text.startswith("---\n"), "SKILL.md must start with YAML frontmatter"
    _, fm_raw, body = text.split("---", 2)

    fm = YAML(typ="safe").load(fm_raw)
    assert isinstance(fm, dict), "Frontmatter must be a YAML mapping"
    assert set(fm).issubset(ALLOWED_FIELDS), f"Unexpected frontmatter keys: {set(fm) - ALLOWED_FIELDS}"

    name = fm.get("name")
    assert isinstance(name, str) and 1 <= len(name) <= 64
    assert NAME_RE.match(name), f"Invalid skill name: {name!r}"
    assert name == SKILL_DIR.name, f"Skill name {name!r} must match directory {SKILL_DIR.name!r}"

    description = fm.get("description")
    assert isinstance(description, str) and 1 <= len(description.strip()) <= 1024

    if "compatibility" in fm:
        compat = fm["compatibility"]
        assert isinstance(compat, str) and 1 <= len(compat.strip()) <= 500
    if "license" in fm:
        assert isinstance(fm["license"], str) and fm["license"].strip()
    if "metadata" in fm:
        meta = fm["metadata"]
        assert isinstance(meta, dict) and all(isinstance(k, str) and isinstance(v, str) for k, v in meta.items())
    if "allowed-tools" in fm:
        assert isinstance(fm["allowed-tools"], str)

    assert body.strip(), "SKILL.md body cannot be empty"


def test_cli_skill_flag_prints_bundled_skill(capsys) -> None:
    with pytest.raises(SystemExit) as exc:
        main(["--skill"])
    assert exc.value.code == 0
    captured = capsys.readouterr()
    assert captured.err == ""
    assert captured.out == (SKILL_DIR / "SKILL.md").read_text(encoding="utf-8")
