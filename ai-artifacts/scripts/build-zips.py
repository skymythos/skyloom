#!/usr/bin/env python3
"""Build deterministic, Marketplace-importable System Skill ZIP archives."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import sys
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parent.parent
MAX_ENTRIES = 512
MAX_FILE_BYTES = 4 << 20
MAX_TOTAL_BYTES = 4 << 20
NAME_PATTERN = re.compile(r"^[a-z][a-z0-9-]{0,62}$")
SYSTEM_SKILL_PREFIX = "skymythos-"
OFFICE_RUNTIME_SKILLS = frozenset({"skymythos-docx", "skymythos-pptx", "skymythos-xlsx"})
SEMVER_PATTERN = re.compile(
    r"^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)"
    r"(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?"
    r"(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$"
)
ZIP_TIMESTAMP = (1980, 1, 1, 0, 0, 0)
PLATFORM_METADATA_NAMES = {"__macosx", ".ds_store", "thumbs.db", "desktop.ini"}


class BuildError(RuntimeError):
    pass


def contains_platform_metadata(path: Path) -> bool:
    return any(
        part.lower() in PLATFORM_METADATA_NAMES or part.startswith("._")
        for part in path.parts
    )


def load_catalog(skill_root: Path) -> tuple[dict[str, str], dict[str, str]]:
    catalog_path = skill_root / "catalog.json"
    try:
        catalog = json.loads(catalog_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as error:
        raise BuildError(f"read {catalog_path}: {error}") from error
    if catalog.get("language") != skill_root.parent.name:
        raise BuildError(f"catalog language does not match directory: {catalog_path}")
    versions = catalog.get("versions")
    archives = catalog.get("archives")
    if not isinstance(versions, dict) or not isinstance(archives, dict):
        raise BuildError("catalog.json must contain versions and archives objects")
    if set(versions) != set(archives):
        raise BuildError("catalog versions and archives must contain the same Skill names")
    for name, version in versions.items():
        if not isinstance(name, str) or not NAME_PATTERN.fullmatch(name):
            raise BuildError(f"invalid Skill name in catalog: {name!r}")
        if not name.startswith(SYSTEM_SKILL_PREFIX):
            raise BuildError(
                f"System Skill name in catalog must start with {SYSTEM_SKILL_PREFIX!r}: {name!r}"
            )
        if not isinstance(version, str) or not SEMVER_PATTERN.fullmatch(version):
            raise BuildError(f"invalid SemVer for {name}: {version!r}")
        expected_archive = f"zips/{name}.zip"
        if archives[name] != expected_archive:
            raise BuildError(
                f"archive for {name} must be {expected_archive!r}, got {archives[name]!r}"
            )
    return versions, archives


def frontmatter_value(skill_path: Path, key: str) -> str:
    try:
        lines = skill_path.read_text(encoding="utf-8").splitlines()
    except (OSError, UnicodeError) as error:
        raise BuildError(f"read {skill_path}: {error}") from error
    if not lines or lines[0] != "---":
        raise BuildError(f"{skill_path} must start with YAML frontmatter")
    for line in lines[1:]:
        if line == "---":
            break
        candidate, separator, value = line.partition(":")
        if separator and candidate.strip() == key:
            return value.strip().strip("\"'")
    raise BuildError(f"{skill_path} frontmatter must contain {key}")


def shared_source_roots(skill_root: Path, name: str) -> list[Path]:
    base_root = skill_root.parent.parent
    roots: list[Path] = []
    if name in OFFICE_RUNTIME_SKILLS:
        office_runtime = base_root / "shared" / "office-runtime"
        if not office_runtime.is_dir() or office_runtime.is_symlink():
            raise BuildError(f"Shared office runtime directory is missing or unsafe: {office_runtime}")
        roots.append(office_runtime)
    shared_skill = base_root / "shared" / "office-skills" / name
    if shared_skill.exists():
        if not shared_skill.is_dir() or shared_skill.is_symlink():
            raise BuildError(f"Shared Skill directory is invalid or symlink: {shared_skill}")
        roots.append(shared_skill)
    return roots


def _collect_validated_files(root_dir: Path, merged: dict[str, Path], total_bytes: int) -> int:
    for path in sorted(root_dir.rglob("*")):
        relative = path.relative_to(root_dir)
        if contains_platform_metadata(relative):
            raise BuildError(f"platform filesystem metadata is forbidden: {path}")
        if any(part.startswith(".") for part in relative.parts):
            raise BuildError(f"hidden content is forbidden in Skill source: {path}")
        if path.is_symlink():
            raise BuildError(f"symbolic links are forbidden in Skill source: {path}")
        if path.is_dir():
            continue
        if not path.is_file():
            raise BuildError(f"non-regular content is forbidden in Skill source: {path}")
        size = path.stat().st_size
        if size > MAX_FILE_BYTES:
            raise BuildError(f"{path} exceeds the {MAX_FILE_BYTES}-byte file limit")
        total_bytes += size
        if total_bytes > MAX_TOTAL_BYTES:
            raise BuildError(f"{root_dir} exceeds the {MAX_TOTAL_BYTES}-byte bundle limit")
        rel_key = relative.as_posix()
        if rel_key in merged:
            raise BuildError(f"duplicate file across shared and localized Skill source: {rel_key}")
        merged[rel_key] = path
    return total_bytes


def source_files(skill_root: Path, name: str, version: str) -> list[tuple[str, Path]]:
    source_root = skill_root / name
    if not source_root.is_dir() or source_root.is_symlink():
        raise BuildError(f"Skill source directory is missing or unsafe: {source_root}")
    skill_path = source_root / "SKILL.md"
    if frontmatter_value(skill_path, "name") != name:
        raise BuildError(f"{skill_path} frontmatter name must be {name!r}")
    if frontmatter_value(skill_path, "version") != version:
        raise BuildError(f"{skill_path} frontmatter version must be {version!r}")

    merged: dict[str, Path] = {}
    total_bytes = 0
    for root_dir in [*shared_source_roots(skill_root, name), source_root]:
        total_bytes = _collect_validated_files(root_dir, merged, total_bytes)
    if len(merged) > MAX_ENTRIES:
        raise BuildError(f"{source_root} exceeds the {MAX_ENTRIES}-entry bundle limit")
    if "SKILL.md" not in merged:
        raise BuildError(f"{source_root} must contain root SKILL.md")
    return sorted(merged.items(), key=lambda item: item[0])


def build_archive(target: Path, files: list[tuple[str, Path]]) -> str:
    target.parent.mkdir(parents=True, exist_ok=True)
    descriptor, temporary_name = tempfile.mkstemp(
        prefix=f".{target.name}.", suffix=".tmp", dir=target.parent
    )
    os.close(descriptor)
    temporary = Path(temporary_name)
    try:
        with zipfile.ZipFile(
            temporary, mode="w", compression=zipfile.ZIP_DEFLATED, compresslevel=9
        ) as archive:
            for relative, source in files:
                info = zipfile.ZipInfo(relative, ZIP_TIMESTAMP)
                info.compress_type = zipfile.ZIP_DEFLATED
                mode = 0o755 if relative.startswith("scripts/") else 0o644
                info.external_attr = (0o100000 | mode) << 16
                info.create_system = 3
                archive.writestr(info, source.read_bytes())
        digest = hashlib.sha256(temporary.read_bytes()).hexdigest()
        os.replace(temporary, target)
        return digest
    finally:
        try:
            temporary.unlink()
        except FileNotFoundError:
            pass


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--check",
        action="store_true",
        help="verify generated archives are byte-for-byte current without modifying them",
    )
    parser.add_argument(
        "--language", help="仅构建指定内容语言，例如 zh-CN 或 en；默认构建全部语言",
    )
    parser.add_argument(
        "--output-dir",
        type=Path,
        default=ROOT,
        help="分发根目录，ZIP 写入 <目录>/<语言>/skills/zips/",
    )
    arguments = parser.parse_args()
    catalogs = sorted(ROOT.glob("*/skills/catalog.json"))
    if arguments.language:
        catalogs = [path for path in catalogs if path.parent.parent.name == arguments.language]
    if not catalogs:
        raise BuildError("没有匹配的语言 Skill 清单")
    output_root = arguments.output_dir.resolve()
    packages = []
    for catalog_path in catalogs:
        skill_root = catalog_path.parent
        language = skill_root.parent.name
        if skill_root.is_symlink() or skill_root.parent.is_symlink() or catalog_path.is_symlink():
            raise BuildError(f"语言清单路径不能是符号链接：{catalog_path}")
        versions, archives = load_catalog(skill_root)
        for name in sorted(versions):
            packages.append((language, name, archives[name], source_files(skill_root, name, versions[name])))

    with tempfile.TemporaryDirectory(prefix="fusion-system-skill-zips-") as directory:
        check_root = Path(directory)
        for language, name, archive_path, files in packages:
            relative = Path(language) / "skills" / archive_path
            target = (check_root if arguments.check else output_root) / relative
            digest = build_archive(target, files)
            if arguments.check:
                generated = output_root / relative
                if not generated.is_file() or generated.read_bytes() != target.read_bytes():
                    raise BuildError(
                        f"{generated} 缺失或已过期；请运行 {Path(__file__).name}"
                    )
            print(f"{language}/{name}: {relative} sha256:{digest}")

    if not arguments.check:
        for catalog_path in catalogs:
            language = catalog_path.parent.parent.name
            zip_root = output_root / language / "skills" / "zips"
            expected = {name + ".zip" for lang, name, _, _ in packages if lang == language}
            for existing in zip_root.glob("*.zip"):
                if existing.name not in expected:
                    existing.unlink()

    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except BuildError as error:
        print(f"error: {error}", file=sys.stderr)
        raise SystemExit(1)
