#!/usr/bin/env python3
"""Verify that formal verification specs and covered source files stay synchronized."""

from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys

DOCS_VERIFICATION_REL = Path("docs/verification")
SOURCE_SUFFIXES = (".go", ".ts", ".tsx", ".rs", ".py", ".sh", ".sql", ".yaml", ".yml")
EXCLUDED_TEST_SUFFIXES = ("_test.go", ".test.ts", ".test.tsx", "_test.py", "_test.sh")
HEX40_RE = re.compile(r"^[0-9a-f]{40}$")
SORRY_RE = re.compile(r"\bsorry\b")
CUSTOM_AXIOM_RE = re.compile(r"^\s*axiom\s+[A-Za-z_]", re.M)


def repo_root() -> Path:
    return Path(__file__).resolve().parents[2]


def _sha256_file(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def _is_excluded_test(rel: str) -> bool:
    return rel.endswith(EXCLUDED_TEST_SUFFIXES)


def expand_covered_files(root: Path, covered_paths: list[str]) -> dict[str, str]:
    """Expand files/directories in covered_paths into a sorted {relpath: sha256} map."""
    digests: dict[str, str] = {}
    for raw in covered_paths:
        rel_input = raw.strip().rstrip("/")
        if not rel_input:
            raise ValueError("covered_paths must not contain empty entries")
        target = root / rel_input
        if not target.exists():
            raise FileNotFoundError(f"covered path does not exist: {rel_input}")
        if target.is_file():
            rel = target.relative_to(root).as_posix()
            digests[rel] = _sha256_file(target)
        elif target.is_dir():
            for child in sorted(target.rglob("*")):
                if not child.is_file():
                    continue
                rel = child.relative_to(root).as_posix()
                if not rel.endswith(SOURCE_SUFFIXES) or _is_excluded_test(rel):
                    continue
                digests[rel] = _sha256_file(child)
        else:
            raise ValueError(f"covered path is not a regular file or directory: {rel_input}")
    return dict(sorted(digests.items()))


def _strip_lean_comments(text: str) -> str:
    text = re.sub(r"/-.*?-/", "", text, flags=re.S)
    text = re.sub(r"--[^\n]*", "", text)
    return text


def find_formal_dirs(root: Path) -> list[Path]:
    base = root / DOCS_VERIFICATION_REL
    if not base.is_dir():
        return []
    dirs: list[Path] = []
    for entry in sorted(base.iterdir()):
        if not entry.is_dir():
            continue
        if list(entry.glob("*.tla")) or list(entry.glob("*.lean")):
            dirs.append(entry)
    return dirs


def _git_is_ancestor(root: Path, commit: str) -> bool:
    if not HEX40_RE.fullmatch(commit):
        return False
    res = subprocess.run(
        ["git", "-C", str(root), "merge-base", "--is-ancestor", commit, "HEAD"],
        capture_output=True,
        text=True,
    )
    return res.returncode == 0


def _validate_specs(ver_dir: Path, specs: list[dict]) -> list[str]:
    errors: list[str] = []
    if not isinstance(specs, list) or not specs:
        return [f"{ver_dir.name}: specs must be a non-empty list"]
    for idx, item in enumerate(specs):
        if not isinstance(item, dict):
            errors.append(f"{ver_dir.name}: specs[{idx}] must be an object")
            continue
        engine = item.get("engine")
        spec_name = item.get("spec")
        mutants_dir = item.get("mutants_dir")
        if engine not in {"tlc", "lean4"}:
            errors.append(f"{ver_dir.name}: unsupported spec engine {engine!r}")
        if not isinstance(spec_name, str) or not (ver_dir / spec_name).is_file():
            errors.append(f"{ver_dir.name}: missing spec file {spec_name!r}")
        elif engine == "lean4":
            cleaned = _strip_lean_comments((ver_dir / spec_name).read_text(encoding="utf-8"))
            if SORRY_RE.search(cleaned):
                errors.append(f"{ver_dir.name}: Lean spec {spec_name} contains forbidden 'sorry'")
            if CUSTOM_AXIOM_RE.search(cleaned):
                errors.append(f"{ver_dir.name}: Lean spec {spec_name} declares custom 'axiom'")
        if engine == "tlc":
            cfg_name = item.get("config")
            if not isinstance(cfg_name, str) or not (ver_dir / cfg_name).is_file():
                errors.append(f"{ver_dir.name}: missing TLC config {cfg_name!r}")
        if not isinstance(mutants_dir, str) or not (ver_dir / mutants_dir).is_dir():
            errors.append(f"{ver_dir.name}: missing mutants_dir {mutants_dir!r}")
        else:
            mutants = [p for p in (ver_dir / mutants_dir).iterdir() if p.is_file() and p.suffix in {".tla", ".cfg", ".lean"}]
            if not mutants:
                errors.append(f"{ver_dir.name}: mutants_dir {mutants_dir!r} contains no mutant files")
    return errors


def check_directory(root: Path, ver_dir: Path, check_git_ancestor: bool = True) -> list[str]:
    errors: list[str] = []
    manifest_path = ver_dir / "manifest.json"
    if not manifest_path.is_file():
        return [f"{ver_dir.name}: missing manifest.json (every TLA+/Lean verification dir must bind covered_paths and sync_commit)"]
    try:
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        return [f"{ver_dir.name}: invalid manifest.json: {exc}"]
    if not isinstance(manifest, dict):
        return [f"{ver_dir.name}: manifest.json must be a JSON object"]

    if manifest.get("id") != ver_dir.name:
        errors.append(f"{ver_dir.name}: manifest id {manifest.get('id')!r} != {ver_dir.name!r}")

    sync_commit = manifest.get("sync_commit", "")
    if not isinstance(sync_commit, str) or not HEX40_RE.fullmatch(sync_commit):
        errors.append(f"{ver_dir.name}: sync_commit must be a 40-char hex SHA")
    elif check_git_ancestor and not _git_is_ancestor(root, sync_commit):
        errors.append(f"{ver_dir.name}: sync_commit {sync_commit} is not an ancestor of HEAD")

    readme_path = ver_dir / "README.md"
    if not readme_path.is_file():
        errors.append(f"{ver_dir.name}: missing README.md")
    else:
        readme_text = readme_path.read_text(encoding="utf-8")
        if "sync_commit" not in readme_text or (sync_commit and sync_commit[:12] not in readme_text):
            errors.append(f"{ver_dir.name}: README.md must record sync_commit {sync_commit[:12]}")

    errors.extend(_validate_specs(ver_dir, manifest.get("specs", [])))

    covered_paths = manifest.get("covered_paths")
    recorded = manifest.get("covered_sha256")
    if not isinstance(covered_paths, list) or not covered_paths:
        errors.append(f"{ver_dir.name}: covered_paths must be a non-empty list")
        return errors
    if not isinstance(recorded, dict) or not recorded:
        errors.append(f"{ver_dir.name}: covered_sha256 must be a non-empty map")
        return errors

    try:
        actual = expand_covered_files(root, covered_paths)
    except (FileNotFoundError, ValueError) as exc:
        errors.append(f"{ver_dir.name}: {exc}")
        return errors

    added = sorted(set(actual) - set(recorded))
    removed = sorted(set(recorded) - set(actual))
    modified = sorted(k for k in set(actual) & set(recorded) if actual[k] != recorded[k])
    if added or removed or modified:
        details = []
        if modified:
            details.append(f"modified={modified}")
        if added:
            details.append(f"added={added}")
        if removed:
            details.append(f"removed={removed}")
        errors.append(
            f"{ver_dir.name}: covered source drifted since sync_commit ({'; '.join(details)}). "
            f"Re-run the formal model via scripts/formal/scripts/ and update with "
            f"`python3 scripts/quality/check_formal_sync.py stamp {ver_dir.name}`"
        )
    return errors


def check_all(root: Path, check_git_ancestor: bool = True) -> tuple[int, list[str]]:
    dirs = find_formal_dirs(root)
    if not dirs:
        return 0, ["formal-sync: no TLA+/Lean verification directories found"]
    all_errors: list[str] = []
    for ver_dir in dirs:
        all_errors.extend(check_directory(root, ver_dir, check_git_ancestor=check_git_ancestor))
    return len(dirs), all_errors


def stamp_directory(root: Path, dir_name: str, commit: str | None = None) -> None:
    ver_dir = root / DOCS_VERIFICATION_REL / dir_name
    manifest_path = ver_dir / "manifest.json"
    if not manifest_path.is_file():
        raise SystemExit(f"missing {manifest_path}")
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    if commit is None:
        commit = subprocess.check_output(["git", "-C", str(root), "rev-parse", "HEAD"], text=True).strip()
    if not HEX40_RE.fullmatch(commit):
        raise SystemExit(f"invalid commit hash: {commit!r}")
    manifest["sync_commit"] = commit
    manifest["covered_sha256"] = expand_covered_files(root, manifest["covered_paths"])
    manifest_path.write_text(json.dumps(manifest, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command")
    p_check = sub.add_parser("check", help="verify all formal verification manifests")
    p_check.add_argument("--root", type=Path, default=None)
    p_check.add_argument("--no-git", action="store_true", help="skip git ancestor check for sync_commit")

    p_stamp = sub.add_parser("stamp", help="refresh covered_sha256 and sync_commit for a verified dir")
    p_stamp.add_argument("name", help="directory name under docs/verification/")
    p_stamp.add_argument("--commit", default=None)
    p_stamp.add_argument("--root", type=Path, default=None)

    args = parser.parse_args(argv)
    cmd = args.command or "check"
    root = (getattr(args, "root", None) or repo_root()).resolve()

    if cmd == "stamp":
        stamp_directory(root, args.name, commit=args.commit)
        print(f"formal-sync: stamped {args.name}")
        return 0

    count, errors = check_all(root, check_git_ancestor=not getattr(args, "no_git", False))
    if errors:
        for err in errors:
            print(f"formal-sync ERROR: {err}", file=sys.stderr)
        return 1
    print(f"formal-sync: OK ({count} formal verification directories verified)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
