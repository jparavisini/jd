"""Generic Johnny.Decimal taxonomy engine backed by a configurable YAML file.

Owns config/index discovery, comment-preserving YAML reads/writes, querying,
ID allocation, mutations, path resolution, and pure text rendering.
"""

from __future__ import annotations

import os
import re
import shutil
from dataclasses import dataclass
from difflib import SequenceMatcher
from pathlib import Path
from typing import Any

from ruamel.yaml import YAML
from ruamel.yaml.comments import CommentedMap

AREA_RE = re.compile(r"^(\d{2})-(\d{2})$")
DEFAULT_INDEX_NAMES = (".jd.yaml", "jd.yaml", "index.yaml")


class JDError(RuntimeError):
    """Runtime or state error (missing file, unknown target, duplicate slot)."""


class JDUsageError(ValueError):
    """Invalid user argument or syntax error (CLI exit code 2)."""


@dataclass(frozen=True)
class JDConfig:
    index: Path | None
    root: Path | None
    separator: str = " "


def _xdg_config_path() -> Path:
    base = Path(os.environ.get("XDG_CONFIG_HOME") or (Path.home() / ".config"))
    return base / "jd/config.yaml"


def _read_yaml_dict(path: Path) -> dict[str, Any]:
    if not path.exists():
        return {}
    data = YAML(typ="safe").load(path.read_text(encoding="utf-8"))
    if data is None:
        return {}
    if not isinstance(data, dict):
        raise JDError(f"Invalid config YAML at {path}: expected a mapping")
    return data


def _find_index_in_dir(directory: Path) -> Path | None:
    for name in DEFAULT_INDEX_NAMES:
        candidate = directory / name
        if candidate.is_file():
            return candidate.resolve()
    return None


def _walk_up_for_index(start: Path) -> Path | None:
    """Walk upward from ``start`` (stopping at ``$HOME`` or ``/``) for a JD YAML file."""
    home = Path.home().resolve()
    cur = start.resolve()
    while True:
        found = _find_index_in_dir(cur)
        if found is not None:
            return found
        if cur == home or cur == cur.parent:
            return None
        cur = cur.parent


def _validate_separator(sep: str) -> str:
    if not sep or "/" in sep or "\\" in sep or "\n" in sep or "\t" in sep:
        raise JDUsageError(f"Invalid separator: {sep!r}")
    return sep


def resolve_config(
    *,
    config_path: Path | None = None,
    index_override: str | Path | None = None,
    root_override: Path | None = None,
    separator_override: str | None = None,
    cwd: Path | None = None,
) -> JDConfig:
    """Resolve ``(index, root, separator)`` from flags, env, XDG config, or upward walk.

    When ``root`` is set without ``index``, checks only inside that root.
    """
    explicit_cfg = config_path or (Path(os.environ["JD_CONFIG"]) if os.environ.get("JD_CONFIG") else None)
    cfg_file = (explicit_cfg or _xdg_config_path()).expanduser()
    if explicit_cfg is not None and not cfg_file.exists():
        raise JDError(f"Config file not found: {cfg_file}")
    raw = _read_yaml_dict(cfg_file)

    raw_sep = (
        separator_override
        if separator_override is not None
        else os.environ.get("JD_SEPARATOR")
        if "JD_SEPARATOR" in os.environ
        else raw.get("separator", " ")
    )
    separator = _validate_separator(str(raw_sep))

    raw_index = index_override or os.environ.get("JD_INDEX") or raw.get("index")
    raw_root = root_override or os.environ.get("JD_ROOT") or raw.get("root")

    if str(raw_index) == "-":
        resolved_root = Path(raw_root).expanduser().resolve() if raw_root else (cwd or Path.cwd()).resolve()
        return JDConfig(index=None, root=resolved_root, separator=separator)

    index_path: Path | None = Path(raw_index).expanduser().resolve() if raw_index else None
    root_dir: Path | None = Path(raw_root).expanduser().resolve() if raw_root else None

    if index_path is None:
        if root_dir is not None:
            index_path = _find_index_in_dir(root_dir)
        else:
            index_path = _walk_up_for_index((cwd or Path.cwd()).resolve())

    if root_dir is None and index_path is not None:
        root_dir = index_path.parent

    return JDConfig(index=index_path, root=root_dir, separator=separator)


def _find_dir_by_prefix(parent: Path, prefix: str) -> Path | None:
    """Match an existing subdirectory starting with ``<prefix>``, followed by space, ``_``, or ``-``."""
    if not parent.is_dir():
        return None
    delimiters = (" ", "_", "-")
    matches = sorted(
        (
            d
            for d in parent.iterdir()
            if d.is_dir() and any(d.name.startswith(f"{prefix}{sep}") for sep in delimiters)
        ),
        key=lambda d: (len(d.name), d.name),
    )
    if matches:
        return matches[0]
    exact = parent / prefix
    return exact if exact.is_dir() else None


def _normalize_cat_key(cat_key: Any) -> tuple[str, str]:
    """Return ``(cat_num, cat_prefix)``: ``0 -> ("00", "00")``, ``"21.web" -> ("21", "21.web")``."""
    raw = str(cat_key).strip()
    if "." in raw:
        head, tail = raw.split(".", 1)
        num = head.zfill(2) if head.isdigit() else head
        return num, f"{num}.{tail}"
    num = raw.zfill(2) if raw.isdigit() else raw
    return num, num


def _format_dir_name(prefix: str, name: str, separator: str) -> str:
    clean = name.strip()
    if separator != " ":
        clean = re.sub(r"\s+", separator, clean)
    return f"{prefix}{separator}{clean}"


@dataclass(frozen=True)
class AreaRecord:
    area_range: str
    name: str
    description: str = ""

    def to_dict(self) -> dict[str, Any]:
        return {"area": self.area_range, "name": self.name, "description": self.description}


@dataclass(frozen=True)
class CategoryRecord:
    area_range: str
    area_name: str
    raw_key: Any
    cat_num: str
    cat_prefix: str
    name: str
    has_ids: bool
    description: str = ""
    area_description: str = ""

    def to_dict(self) -> dict[str, Any]:
        return {
            "category": self.cat_prefix,
            "name": self.name,
            "description": self.description,
            "area": self.area_range,
            "area_name": self.area_name,
            "has_ids": self.has_ids,
        }


@dataclass(frozen=True)
class JDEntry:
    """One selectable Johnny.Decimal target (leaf ``XX.YY`` or ID-less category ``XX``)."""

    jd_id: str
    name: str
    cat_num: str
    cat_prefix: str
    cat_name: str
    area_range: str
    area_name: str
    is_category_only: bool = False
    description: str = ""
    cat_description: str = ""
    area_description: str = ""

    @property
    def label(self) -> str:
        return f"{self.jd_id} {self.name}"

    def to_dict(self) -> dict[str, Any]:
        return {
            "id": self.jd_id,
            "name": self.name,
            "description": self.description,
            "category": self.cat_prefix,
            "category_name": self.cat_name,
            "area": self.area_range,
            "area_name": self.area_name,
            "category_only": self.is_category_only,
        }


def _parse_id_value(jd_id: str, value: Any) -> tuple[str, str]:
    """Parse an ID entry stored either as ``'name'`` or ``{'name': ..., 'description': ...}``."""
    if isinstance(value, dict):
        if "name" not in value or not str(value["name"]).strip():
            raise JDError(f"Malformed ID '{jd_id}': mapping must include a non-empty 'name'")
        desc = str(value.get("description") or "").strip()
        return str(value["name"]).strip(), desc
    if value is None or not str(value).strip():
        raise JDError(f"Malformed ID '{jd_id}': name cannot be empty")
    return str(value).strip(), ""


def _find_exact_named_dir(parent: Path, prefix: str, name: str) -> Path | None:
    """Match an existing subdirectory named ``<prefix><sep><name>`` across space, ``_``, or ``-``."""
    if not parent.is_dir():
        return None
    for sep in (" ", "_", "-"):
        candidate = parent / _format_dir_name(prefix, name, sep)
        if candidate.is_dir():
            return candidate
    return None


def _set_description_after_name(mapping: CommentedMap, desc: str) -> None:
    if "description" in mapping:
        mapping["description"] = desc
        return
    keys = list(mapping.keys())
    pos = (keys.index("name") + 1) if "name" in keys else 0
    mapping.insert(pos, "description", desc)


def _new_yaml_rt() -> YAML:
    yaml_rt = YAML()
    yaml_rt.preserve_quotes = True
    yaml_rt.width = 4096
    yaml_rt.indent(mapping=2, sequence=4, offset=2)
    return yaml_rt


class JDTaxonomy:
    """Comment-preserving reader, writer, path resolver, and renderer for a JD taxonomy."""

    def __init__(
        self,
        data: CommentedMap,
        yaml_rt: YAML,
        *,
        index_path: Path | None = None,
        root: Path | None = None,
        separator: str = " ",
    ) -> None:
        self.index_path = Path(index_path) if index_path is not None else None
        self.root = Path(root) if root is not None else (self.index_path.parent if self.index_path else Path.cwd())
        self.separator = _validate_separator(separator)
        self._data = data
        self._yaml = yaml_rt
        self._areas: dict[str, AreaRecord] = {}
        self._categories: dict[str, CategoryRecord] = {}
        self._entries: dict[str, JDEntry] = {}
        self._rebuild_views()

    @classmethod
    def loads(cls, text: str, *, root: Path | None = None, separator: str = " ") -> JDTaxonomy:
        yaml_rt = _new_yaml_rt()
        raw = yaml_rt.load(text)
        if not isinstance(raw, dict) or not isinstance(raw.get("areas"), dict):
            raise JDError("Invalid Johnny.Decimal YAML: missing top-level 'areas' mapping")
        return cls(raw, yaml_rt, index_path=None, root=root, separator=separator)

    @classmethod
    def load(
        cls,
        index_path: Path,
        *,
        root: Path | None = None,
        separator: str = " ",
    ) -> JDTaxonomy:
        path = Path(index_path).resolve()
        if not path.is_file():
            raise JDError(f"Taxonomy index not found: {path}")
        yaml_rt = _new_yaml_rt()
        raw = yaml_rt.load(path.read_text(encoding="utf-8"))
        if not isinstance(raw, dict) or not isinstance(raw.get("areas"), dict):
            raise JDError(f"Invalid Johnny.Decimal YAML at {path}: missing top-level 'areas' mapping")
        resolved_root = Path(root).resolve() if root is not None else path.parent
        return cls(raw, yaml_rt, index_path=path, root=resolved_root, separator=separator)

    def _rebuild_views(self) -> None:
        self._areas.clear()
        self._categories.clear()
        self._entries.clear()

        for area_range, area in (self._data.get("areas") or {}).items():
            if not isinstance(area, dict) or "name" not in area:
                raise JDError(f"Malformed area '{area_range}': missing 'name'")
            area_range_s = str(area_range)
            area_name = str(area["name"])
            area_desc = str(area.get("description") or "").strip()
            self._areas[area_range_s] = AreaRecord(area_range=area_range_s, name=area_name, description=area_desc)

            for cat_key, cat in (area.get("categories") or {}).items():
                if not isinstance(cat, dict) or "name" not in cat:
                    raise JDError(f"Malformed category '{cat_key}' in area '{area_range_s}': missing 'name'")
                cat_num, cat_prefix = _normalize_cat_key(cat_key)
                cat_name = str(cat["name"])
                cat_desc = str(cat.get("description") or "").strip()
                ids_map = cat.get("ids") or {}
                has_ids = bool(ids_map)
                self._categories[cat_prefix] = CategoryRecord(
                    area_range=area_range_s,
                    area_name=area_name,
                    raw_key=cat_key,
                    cat_num=cat_num,
                    cat_prefix=cat_prefix,
                    name=cat_name,
                    has_ids=has_ids,
                    description=cat_desc,
                    area_description=area_desc,
                )
                if has_ids:
                    for id_key, id_val in ids_map.items():
                        jd_id = f"{cat_prefix}.{str(id_key).zfill(2)}"
                        id_name, id_desc = _parse_id_value(jd_id, id_val)
                        self._entries[jd_id] = JDEntry(
                            jd_id=jd_id,
                            name=id_name,
                            cat_num=cat_num,
                            cat_prefix=cat_prefix,
                            cat_name=cat_name,
                            area_range=area_range_s,
                            area_name=area_name,
                            is_category_only=False,
                            description=id_desc,
                            cat_description=cat_desc,
                            area_description=area_desc,
                        )
                else:
                    self._entries[cat_prefix] = JDEntry(
                        jd_id=cat_prefix,
                        name=cat_name,
                        cat_num=cat_num,
                        cat_prefix=cat_prefix,
                        cat_name=cat_name,
                        area_range=area_range_s,
                        area_name=area_name,
                        is_category_only=True,
                        description=cat_desc,
                        cat_description=cat_desc,
                        area_description=area_desc,
                    )

    # --- Queries ---

    def areas(self) -> list[AreaRecord]:
        return list(self._areas.values())

    def categories(self, scope: str | None = None) -> list[CategoryRecord]:
        cats = list(self._categories.values())
        if not scope:
            return cats
        norm = scope.strip()
        if norm in self._areas:
            return [c for c in cats if c.area_range == norm]
        _, cat_prefix = _normalize_cat_key(norm)
        if cat_prefix in self._categories:
            return [self._categories[cat_prefix]]
        raise JDError(f"Unknown scope: '{scope}'")

    def entries(self, scope: str | None = None) -> list[JDEntry]:
        """Return entries optionally scoped to an area, category, or ID. Fails on unknown scope."""
        all_entries = list(self._entries.values())
        if not scope:
            return all_entries
        norm = scope.strip()
        if norm in self._areas:
            return [e for e in all_entries if e.area_range == norm]
        _, cat_prefix = _normalize_cat_key(norm)
        if cat_prefix in self._categories:
            return [e for e in all_entries if e.cat_prefix == cat_prefix]
        if norm in self._entries:
            return [self._entries[norm]]
        raise JDError(f"Unknown scope: '{scope}'")

    def get(self, jd_id: str) -> JDEntry | None:
        raw = jd_id.strip()
        if raw in self._entries:
            return self._entries[raw]
        _, cat_prefix = _normalize_cat_key(raw)
        return self._entries.get(cat_prefix)

    def get_area(self, area_range: str) -> AreaRecord | None:
        return self._areas.get(area_range.strip())

    def get_category(self, category: str) -> CategoryRecord | None:
        _, cat_prefix = _normalize_cat_key(category)
        return self._categories.get(cat_prefix)

    @staticmethod
    def _is_word_or_plural_match(token: str, word: str) -> bool:
        if word == token:
            return True
        if len(token) < 3:
            return False
        if word in (f"{token}s", f"{token}es"):
            return True
        if token.endswith("s") and word == token[:-1]:
            return True
        if token.endswith("es") and word == token[:-2]:
            return True
        if token.endswith("y") and word == f"{token[:-1]}ies":
            return True
        if token.endswith("ies") and len(token) > 3 and word == f"{token[:-3]}y":
            return True
        return False

    @classmethod
    def _field_token_score(
        cls,
        token: str,
        words: list[str],
        *,
        exact_w: int,
        prefix_w: int,
        sub_w: int,
    ) -> int:
        best = 0
        for w in words:
            if cls._is_word_or_plural_match(token, w):
                return exact_w
            if len(token) >= 3 and w.startswith(token):
                best = max(best, prefix_w)
            elif sub_w > 0 and len(token) >= 4 and token in w:
                best = max(best, sub_w)
        return best

    def search(self, query: str, *, limit: int = 20) -> list[JDEntry]:
        if limit < 1:
            raise JDUsageError("--limit must be >= 1")
        q = query.strip().lower()
        if not q:
            raise JDUsageError("Search query cannot be empty")
        tokens = [t for t in re.split(r"[\s/_-]+", q) if t]
        phrase_re = re.compile(r"\b" + re.escape(q) + r"(?:s|es)?\b")
        scored: list[tuple[int, str, JDEntry]] = []

        for entry in self._entries.values():
            id_low = entry.jd_id.lower()
            name_low = entry.name.lower()
            desc_low = entry.description.lower()
            cat_name_low = entry.cat_name.lower()
            cat_desc_low = entry.cat_description.lower()
            area_name_low = entry.area_name.lower()
            area_desc_low = entry.area_description.lower()

            name_words = re.findall(r"[a-z0-9]+", name_low)
            desc_words = re.findall(r"[a-z0-9]+", desc_low)
            cat_name_words = re.findall(r"[a-z0-9]+", cat_name_low)
            cat_desc_words = re.findall(r"[a-z0-9]+", cat_desc_low)
            area_name_words = re.findall(r"[a-z0-9]+", area_name_low)
            area_desc_words = re.findall(r"[a-z0-9]+", area_desc_low)
            fuzzy_words = [w for w in (*name_words, *desc_words, *cat_name_words, *cat_desc_words) if len(w) >= 3]

            score = 0
            if q == id_low:
                score += 120
            elif id_low.startswith(q):
                score += 90
            if q == name_low:
                score += 50
            if phrase_re.search(name_low):
                score += 35
            if desc_low and phrase_re.search(desc_low):
                score += 30
            if phrase_re.search(cat_name_low):
                score += 20
            if cat_desc_low and phrase_re.search(cat_desc_low):
                score += 15

            matched_tokens = 0
            for t in tokens:
                t_score = 0
                if t == id_low or id_low.startswith(t):
                    t_score = max(t_score, 40)
                t_score = max(t_score, self._field_token_score(t, name_words, exact_w=70, prefix_w=18, sub_w=6))
                t_score = max(t_score, self._field_token_score(t, desc_words, exact_w=55, prefix_w=14, sub_w=4))
                t_score = max(t_score, self._field_token_score(t, cat_name_words, exact_w=42, prefix_w=12, sub_w=3))
                t_score = max(t_score, self._field_token_score(t, cat_desc_words, exact_w=30, prefix_w=8, sub_w=2))
                t_score = max(t_score, self._field_token_score(t, area_name_words, exact_w=14, prefix_w=4, sub_w=0))
                t_score = max(t_score, self._field_token_score(t, area_desc_words, exact_w=10, prefix_w=3, sub_w=0))

                if t_score > 0:
                    score += t_score
                    matched_tokens += 1
                elif len(t) >= 4 and fuzzy_words:
                    best = max(SequenceMatcher(None, t, w).ratio() for w in fuzzy_words)
                    if best >= 0.78:
                        score += 12
                        matched_tokens += 1

            if len(tokens) > 1 and matched_tokens == len(tokens):
                score += 30

            if score > 0:
                scored.append((score, entry.jd_id, entry))

        scored.sort(key=lambda item: (-item[0], item[1]))
        return [item[2] for item in scored[:limit]]

    def resolve_path(self, target: str, *, root: Path | None = None) -> Path:
        """Resolve filesystem path under ``root`` for an area, category, or leaf ID."""
        raw = target.strip()
        base = Path(root) if root is not None else self.root

        if raw in self._areas:
            area = self._areas[raw]
            return _find_dir_by_prefix(base, area.area_range) or (
                base / _format_dir_name(area.area_range, area.name, self.separator)
            )

        cat = self.get_category(raw)
        if cat is not None:
            area_dir = self.resolve_path(cat.area_range, root=base)
            found = _find_dir_by_prefix(area_dir, cat.cat_prefix)
            if found is None and cat.cat_num != cat.cat_prefix:
                found = _find_exact_named_dir(area_dir, cat.cat_num, cat.name)
            if found is None and cat.cat_num != cat.cat_prefix and cat.cat_num not in self._categories:
                found = _find_dir_by_prefix(area_dir, cat.cat_num)
            return found or (area_dir / _format_dir_name(cat.cat_prefix, cat.name, self.separator))

        entry = self.get(raw)
        if entry is None:
            raise JDError(f"Unknown JD target: '{target}'")

        cat_dir = self.resolve_path(entry.cat_prefix, root=base)
        if entry.is_category_only:
            return cat_dir

        found = _find_dir_by_prefix(cat_dir, entry.jd_id)
        if found is None and entry.cat_num != entry.cat_prefix:
            slot = entry.jd_id.rsplit(".", 1)[1]
            found = _find_dir_by_prefix(cat_dir, f"{entry.cat_num}.{slot}")
        return found or (cat_dir / _format_dir_name(entry.jd_id, entry.name, self.separator))

    def _find_category_node(self, category: str) -> tuple[CategoryRecord, CommentedMap]:
        cat_rec = self.get_category(category)
        if cat_rec is None:
            raise JDError(f"Unknown category: '{category}'")
        return cat_rec, self._data["areas"][cat_rec.area_range]["categories"][cat_rec.raw_key]

    def next_slot(self, scope: str) -> str:
        """Return the lowest unused category in an area (``12``) or ID in a category (``11.03``)."""
        raw = scope.strip()
        if raw in self._areas:
            m = AREA_RE.match(raw)
            if not m:
                raise JDError(f"Area '{raw}' is not a numeric NN-NN range")
            lo, hi = int(m.group(1)), int(m.group(2))
            cats_map = self._data["areas"][raw].get("categories") or {}
            used = {int(_normalize_cat_key(k)[0]) for k in cats_map.keys() if _normalize_cat_key(k)[0].isdigit()}
            slot = next((n for n in range(lo, hi + 1) if n not in used), None)
            if slot is None:
                raise JDError(f"Area '{raw}' has no free category numbers")
            return f"{slot:02d}"

        cat_rec, cat_node = self._find_category_node(raw)
        ids_map = cat_node.get("ids") or {}
        used = {int(str(k)) for k in ids_map.keys() if str(k).isdigit()}
        for slot in range(1, 100):
            if slot not in used:
                return f"{cat_rec.cat_prefix}.{slot:02d}"
        raise JDError(f"Category '{cat_rec.cat_prefix}' has no free IDs (01-99 all used)")

    # --- Mutations ---

    def save(self, *, backup: bool = False) -> None:
        """Atomically persist the taxonomy YAML, preserving comments."""
        if self.index_path is None:
            raise JDError("Cannot write to an in-memory/stdin taxonomy")
        if backup and self.index_path.exists():
            shutil.copy2(self.index_path, self.index_path.with_suffix(self.index_path.suffix + ".bak"))
        tmp = self.index_path.with_suffix(self.index_path.suffix + ".tmp")
        with tmp.open("w", encoding="utf-8") as fh:
            self._yaml.dump(self._data, fh)
        tmp.replace(self.index_path)

    def add_area(
        self,
        area_range: str,
        name: str,
        *,
        description: str | None = None,
        dry_run: bool = False,
        backup: bool = False,
    ) -> AreaRecord:
        raw_range = area_range.strip()
        m = AREA_RE.match(raw_range)
        if not m or int(m.group(1)) > int(m.group(2)):
            raise JDUsageError(f"Invalid area range '{area_range}' (expected NN-NN, e.g. 30-39)")
        clean_name = name.strip()
        if not clean_name:
            raise JDUsageError("Area name cannot be empty")
        if raw_range in self._areas:
            raise JDError(f"Area '{raw_range}' already exists")
        clean_desc = (description or "").strip()

        if not dry_run:
            if self._data.get("areas") is None:
                self._data["areas"] = CommentedMap()
            area_map = CommentedMap()
            area_map["name"] = clean_name
            if clean_desc:
                area_map["description"] = clean_desc
            area_map["categories"] = CommentedMap()
            self._data["areas"][raw_range] = area_map
            self.save(backup=backup)
            self._rebuild_views()
            return self._areas[raw_range]

        return AreaRecord(area_range=raw_range, name=clean_name, description=clean_desc)

    def add(
        self,
        parent: str,
        name: str,
        *,
        explicit_id: str | None = None,
        description: str | None = None,
        dry_run: bool = False,
        backup: bool = False,
    ) -> CategoryRecord | JDEntry:
        """Add a category when ``parent`` is an area, or a leaf ID when ``parent`` is a category."""
        clean_name = name.strip()
        if not clean_name:
            raise JDUsageError("Name cannot be empty")
        raw_parent = parent.strip()
        if raw_parent in self._areas:
            return self._add_category(
                raw_parent,
                clean_name,
                explicit_num=explicit_id,
                description=description,
                dry_run=dry_run,
                backup=backup,
            )
        if self.get_category(raw_parent) is not None:
            return self._add_id(
                raw_parent,
                clean_name,
                explicit_id=explicit_id,
                description=description,
                dry_run=dry_run,
                backup=backup,
            )
        raise JDError(f"Unknown parent area or category: '{parent}'")

    def _add_category(
        self,
        area_range: str,
        clean_name: str,
        *,
        explicit_num: str | None = None,
        description: str | None = None,
        dry_run: bool = False,
        backup: bool = False,
    ) -> CategoryRecord:
        area_node = self._data["areas"][area_range]
        existing_cats = area_node.get("categories") or {}

        m = AREA_RE.match(area_range)
        if not m:
            raise JDError(f"Area '{area_range}' is not a numeric NN-NN range")
        lo, hi = int(m.group(1)), int(m.group(2))

        if explicit_num is not None:
            cat_num, cat_prefix = _normalize_cat_key(explicit_num)
            if not cat_num.isdigit():
                raise JDUsageError(f"Invalid category number '{explicit_num}'")
            num_int = int(cat_num)
            if not (lo <= num_int <= hi):
                raise JDUsageError(f"Category '{explicit_num}' is outside area '{area_range}'")
            if cat_prefix in self._categories:
                raise JDError(f"Category '{cat_prefix}' already exists")
            new_key: Any = (
                cat_prefix
                if "." in cat_prefix
                else (cat_num if any(isinstance(k, str) for k in existing_cats.keys()) else num_int)
            )
        else:
            cat_num = self.next_slot(area_range)
            cat_prefix = cat_num
            new_key = cat_num if any(isinstance(k, str) for k in existing_cats.keys()) else int(cat_num)

        clean_desc = (description or "").strip()
        if not dry_run:
            cats_map = area_node.get("categories")
            if cats_map is None:
                cats_map = CommentedMap()
                area_node["categories"] = cats_map
            entry_map = CommentedMap()
            entry_map["name"] = clean_name
            if clean_desc:
                entry_map["description"] = clean_desc
            cats_map[new_key] = entry_map
            self.save(backup=backup)
            self._rebuild_views()
            rec = self.get_category(cat_prefix)
            assert rec is not None
            return rec

        area_rec = self._areas[area_range]
        return CategoryRecord(
            area_range=area_range,
            area_name=area_rec.name,
            raw_key=new_key,
            cat_num=cat_num,
            cat_prefix=cat_prefix,
            name=clean_name,
            has_ids=False,
            description=clean_desc,
            area_description=area_rec.description,
        )

    def _add_id(
        self,
        category: str,
        clean_name: str,
        *,
        explicit_id: str | None = None,
        description: str | None = None,
        dry_run: bool = False,
        backup: bool = False,
    ) -> JDEntry:
        cat_rec, cat_node = self._find_category_node(category)
        existing_ids = cat_node.get("ids") or {}

        if explicit_id is not None:
            raw_id = explicit_id.strip()
            if raw_id.startswith(f"{cat_rec.cat_prefix}."):
                suffix = raw_id[len(cat_rec.cat_prefix) + 1 :]
            elif "." not in raw_id:
                suffix = raw_id
            else:
                raise JDUsageError(f"Explicit ID '{explicit_id}' does not belong to category '{cat_rec.cat_prefix}'")
            if not suffix.isdigit() or not (0 <= int(suffix) <= 99):
                raise JDUsageError(f"Invalid ID slot '{suffix}' (must be 00-99)")
            slot_int = int(suffix)
        else:
            slot_int = int(self.next_slot(cat_rec.cat_prefix).rsplit(".", 1)[1])

        full_jd = f"{cat_rec.cat_prefix}.{slot_int:02d}"
        if slot_int in {int(str(k)) for k in existing_ids.keys() if str(k).isdigit()}:
            raise JDError(f"JD ID '{full_jd}' already exists")

        use_str_keys = any(isinstance(k, str) for k in existing_ids.keys())
        new_key: Any = f"{slot_int:02d}" if use_str_keys else slot_int
        clean_desc = (description or "").strip()

        if not dry_run:
            ids_map = cat_node.get("ids")
            if ids_map is None:
                ids_map = CommentedMap()
                cat_node["ids"] = ids_map
            if clean_desc:
                val = CommentedMap()
                val["name"] = clean_name
                val["description"] = clean_desc
                ids_map[new_key] = val
            else:
                ids_map[new_key] = clean_name
            self.save(backup=backup)
            self._rebuild_views()
            created = self.get(full_jd)
            assert created is not None
            return created

        return JDEntry(
            jd_id=full_jd,
            name=clean_name,
            cat_num=cat_rec.cat_num,
            cat_prefix=cat_rec.cat_prefix,
            cat_name=cat_rec.name,
            area_range=cat_rec.area_range,
            area_name=cat_rec.area_name,
            is_category_only=False,
            description=clean_desc,
            cat_description=cat_rec.description,
            area_description=cat_rec.area_description,
        )

    def edit(
        self,
        target: str,
        *,
        name: str | None = None,
        description: str | None = None,
        dry_run: bool = False,
        backup: bool = False,
    ) -> AreaRecord | CategoryRecord | JDEntry:
        if name is None and description is None:
            raise JDUsageError("Provide --name, --desc, or both")
        clean_name: str | None = None
        if name is not None:
            clean_name = name.strip()
            if not clean_name:
                raise JDUsageError("Name cannot be empty")
        clean_desc: str | None = description.strip() if description is not None else None
        raw = target.strip()

        if raw in self._areas:
            area = self._areas[raw]
            final_name = clean_name if clean_name is not None else area.name
            final_desc = clean_desc if clean_desc is not None else area.description
            if not dry_run:
                node = self._data["areas"][raw]
                node["name"] = final_name
                if clean_desc is not None:
                    if clean_desc:
                        _set_description_after_name(node, clean_desc)
                    else:
                        node.pop("description", None)
                self.save(backup=backup)
                self._rebuild_views()
                return self._areas[raw]
            return AreaRecord(area_range=raw, name=final_name, description=final_desc)

        cat = self.get_category(raw)
        if cat is not None:
            _, cat_node = self._find_category_node(cat.cat_prefix)
            final_name = clean_name if clean_name is not None else cat.name
            final_desc = clean_desc if clean_desc is not None else cat.description
            if not dry_run:
                cat_node["name"] = final_name
                if clean_desc is not None:
                    if clean_desc:
                        _set_description_after_name(cat_node, clean_desc)
                    else:
                        cat_node.pop("description", None)
                self.save(backup=backup)
                self._rebuild_views()
                updated_cat = self.get_category(cat.cat_prefix)
                assert updated_cat is not None
                return updated_cat
            return CategoryRecord(**{**cat.__dict__, "name": final_name, "description": final_desc})

        entry = self.get(raw)
        if entry is None:
            raise JDError(f"Unknown JD target: '{target}'")

        _, cat_node = self._find_category_node(entry.cat_prefix)
        slot_str = entry.jd_id.rsplit(".", 1)[1]
        ids_map = cat_node.get("ids") or {}
        target_key = next((k for k in ids_map.keys() if str(k).zfill(2) == slot_str), None)
        if target_key is None:
            raise JDError(f"Could not locate key for '{target}'")

        final_name = clean_name if clean_name is not None else entry.name
        final_desc = clean_desc if clean_desc is not None else entry.description
        if not dry_run:
            if final_desc:
                existing = ids_map[target_key]
                if isinstance(existing, dict):
                    existing["name"] = final_name
                    _set_description_after_name(existing, final_desc)
                else:
                    val = CommentedMap()
                    val["name"] = final_name
                    val["description"] = final_desc
                    ids_map[target_key] = val
            else:
                ids_map[target_key] = final_name
            self.save(backup=backup)
            self._rebuild_views()
            updated = self.get(entry.jd_id)
            assert updated is not None
            return updated
        return JDEntry(**{**entry.__dict__, "name": final_name, "description": final_desc})

    def remove(
        self,
        target: str,
        *,
        force: bool = False,
        dry_run: bool = False,
        backup: bool = False,
    ) -> AreaRecord | CategoryRecord | JDEntry:
        raw = target.strip()

        if raw in self._areas:
            area = self._areas[raw]
            cats = self._data["areas"][raw].get("categories") or {}
            if cats and not force:
                raise JDError(f"Area '{raw}' has {len(cats)} categories (pass --force to remove)")
            if not dry_run:
                del self._data["areas"][raw]
                self.save(backup=backup)
                self._rebuild_views()
            return area

        cat = self.get_category(raw)
        if cat is not None:
            _, cat_node = self._find_category_node(cat.cat_prefix)
            ids_map = cat_node.get("ids") or {}
            if ids_map and not force:
                raise JDError(f"Category '{cat.cat_prefix}' has {len(ids_map)} IDs (pass --force to remove)")
            if not dry_run:
                del self._data["areas"][cat.area_range]["categories"][cat.raw_key]
                self.save(backup=backup)
                self._rebuild_views()
            return cat

        entry = self.get(raw)
        if entry is None:
            raise JDError(f"Unknown JD target: '{target}'")

        _, cat_node = self._find_category_node(entry.cat_prefix)
        slot_str = entry.jd_id.rsplit(".", 1)[1]
        ids_map = cat_node.get("ids") or {}
        target_key = next((k for k in ids_map.keys() if str(k).zfill(2) == slot_str), None)
        if target_key is None:
            raise JDError(f"Could not locate key for '{target}'")

        if not dry_run:
            del ids_map[target_key]
            if not ids_map:
                del cat_node["ids"]
            self.save(backup=backup)
            self._rebuild_views()
        return entry

    # --- Pure rendering ---

    def _scoped_areas(self, scope: str | None) -> list[tuple[AreaRecord, list[CategoryRecord]]]:
        if not scope:
            return [(a, self.categories(a.area_range)) for a in self.areas()]
        raw = scope.strip()
        if raw in self._areas:
            return [(self._areas[raw], self.categories(raw))]
        cat = self.get_category(raw)
        if cat is not None:
            return [(self._areas[cat.area_range], [cat])]
        entry = self.get(raw)
        if entry is not None:
            c = self.get_category(entry.cat_prefix)
            assert c is not None
            return [(self._areas[entry.area_range], [c])]
        raise JDError(f"Unknown scope: '{scope}'")

    def render_indented(self, scope: str | None = None) -> str:
        only_entry = self.get(scope) if scope and scope.strip() not in self._areas and self.get_category(scope) is None else None
        lines: list[str] = []
        for area, cats in self._scoped_areas(scope):
            area_suffix = f" - {area.description}" if area.description else ""
            lines.append(f"{area.area_range} {area.name}{area_suffix}")
            for cat in cats:
                cat_suffix = f" - {cat.description}" if cat.description else ""
                lines.append(f"  {cat.cat_prefix} {cat.name}{cat_suffix}")
                for entry in self.entries(cat.cat_prefix):
                    if entry.is_category_only:
                        continue
                    if only_entry is not None and entry.jd_id != only_entry.jd_id:
                        continue
                    entry_suffix = f" - {entry.description}" if entry.description else ""
                    lines.append(f"    {entry.jd_id} {entry.name}{entry_suffix}")
        return "\n".join(lines) + "\n"

    def render_markdown(self, scope: str | None = None) -> str:
        only_entry = self.get(scope) if scope and scope.strip() not in self._areas and self.get_category(scope) is None else None
        lines: list[str] = []
        for area, cats in self._scoped_areas(scope):
            lines.append(f"\n# {area.area_range} {area.name}")
            if area.description:
                lines.append(area.description)
            for cat in cats:
                if cat.has_ids:
                    lines.append(f"## {cat.cat_prefix} {cat.name}")
                    if cat.description:
                        lines.append(cat.description)
                    for entry in self.entries(cat.cat_prefix):
                        if only_entry is not None and entry.jd_id != only_entry.jd_id:
                            continue
                        entry_suffix = f": {entry.description}" if entry.description else ""
                        lines.append(f"- {entry.jd_id} {entry.name}{entry_suffix}")
                else:
                    cat_suffix = f": {cat.description}" if cat.description else ""
                    lines.append(f"- {cat.cat_prefix} {cat.name}{cat_suffix}")
        return ("\n".join(lines).strip() + "\n") if lines else ""
