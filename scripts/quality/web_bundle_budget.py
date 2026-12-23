#!/usr/bin/env python3
"""Enforce non-regressing Web bundle size budgets across entry preloads and emitted assets."""

from __future__ import annotations

import argparse
import json
from pathlib import Path
import re
import sys

DIST_REL = Path("components/console/web/dist")
BASELINE_REL = Path("scripts/quality/web-bundle-budget-baseline.json")

ENTRY_ASSET_RE = re.compile(r'(?:src|href)="/assets/([^"]+?\.(?:js|css))"')
PRECOMPRESSED_SUFFIXES = (".gz", ".br")


def repo_root() -> Path:
    return Path(__file__).resolve().parents[2]


def measure_dist(dist_dir: Path) -> dict[str, int]:
    """Measure entry JS/CSS bytes, total JS/CSS/gzip bytes, and largest non-editor chunk bytes."""
    index_path = dist_dir / "index.html"
    assets_dir = dist_dir / "assets"
    if not index_path.is_file() or not assets_dir.is_dir():
        raise FileNotFoundError(f"missing built web dist artifacts at {dist_dir}")

    index_html = index_path.read_text(encoding="utf-8")
    entry_names = sorted(set(ENTRY_ASSET_RE.findall(index_html)))
    entry_js_bytes = 0
    entry_css_bytes = 0
    for name in entry_names:
        asset = assets_dir / name
        if not asset.is_file():
            continue
        size = asset.stat().st_size
        if name.endswith(".js"):
            entry_js_bytes += size
        elif name.endswith(".css"):
            entry_css_bytes += size

    total_js_bytes = 0
    total_js_gzip_bytes = 0
    total_css_bytes = 0
    max_single_js_bytes = 0
    max_app_js_bytes = 0
    js_count = 0

    for item in assets_dir.iterdir():
        if not item.is_file():
            continue
        name = item.name
        if name.endswith(".js.gz"):
            total_js_gzip_bytes += item.stat().st_size
            continue
        if name.endswith(PRECOMPRESSED_SUFFIXES):
            continue
        size = item.stat().st_size
        if name.endswith(".js"):
            js_count += 1
            total_js_bytes += size
            if size > max_single_js_bytes:
                max_single_js_bytes = size
            # Exclude Monaco editor core bundle from non-editor chunk ceiling.
            if not name.startswith("editor.api-") and size > max_app_js_bytes:
                max_app_js_bytes = size
        elif name.endswith(".css"):
            total_css_bytes += size

    return {
        "entry_preload_js_bytes": entry_js_bytes,
        "entry_preload_css_bytes": entry_css_bytes,
        "max_single_js_bytes": max_single_js_bytes,
        "max_app_js_bytes": max_app_js_bytes,
        "total_js_bytes": total_js_bytes,
        "total_js_gzip_bytes": total_js_gzip_bytes,
        "total_css_bytes": total_css_bytes,
        "js_chunk_count": js_count,
    }


def evaluate_budget(baseline: dict[str, int], actual: dict[str, int], head_room_pct: float = 2.0) -> tuple[list[str], list[str]]:
    """Allow small hash/content jitter only within head_room_pct while recording strict improvements."""
    violations: list[str] = []
    improvements: list[str] = []
    for key, prev in sorted(baseline.items()):
        if key == "js_chunk_count":
            continue
        cur = int(actual.get(key, 0))
        ceiling = int(prev * (1.0 + head_room_pct / 100.0))
        if cur > ceiling:
            violations.append(f"{key}: {cur} bytes exceeds ceiling {ceiling} bytes (baseline {prev})")
        elif cur < prev:
            improvements.append(f"{key}: {prev} -> {cur}")
    return violations, improvements


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command")
    for name in ("check", "report", "tighten", "init"):
        p = sub.add_parser(name)
        p.add_argument("--root", type=Path, default=None)
        p.add_argument("--dist", type=Path, default=None)
        p.add_argument("--baseline", type=Path, default=None)
        p.add_argument("--allow-missing-dist", action="store_true")

    args = parser.parse_args(argv)
    cmd = args.command or "check"
    root = (getattr(args, "root", None) or repo_root()).resolve()
    dist_dir = getattr(args, "dist", None) or (root / DIST_REL)
    baseline_path = getattr(args, "baseline", None) or (root / BASELINE_REL)

    if not (dist_dir / "index.html").is_file():
        if getattr(args, "allow_missing_dist", False):
            print(f"web-bundle-budget: skipped (dist not built at {dist_dir})")
            return 0
        print(f"web-bundle-budget ERROR: missing {dist_dir / 'index.html'}", file=sys.stderr)
        return 1

    actual = measure_dist(dist_dir)
    if cmd == "init":
        baseline_path.parent.mkdir(parents=True, exist_ok=True)
        baseline_path.write_text(json.dumps(actual, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        print(f"web-bundle-budget: initialized {baseline_path}")
        return 0

    if not baseline_path.is_file():
        print(f"web-bundle-budget ERROR: missing baseline {baseline_path}", file=sys.stderr)
        return 1
    baseline = json.loads(baseline_path.read_text(encoding="utf-8"))
    violations, improvements = evaluate_budget(baseline, actual)

    if cmd == "report":
        for k, v in sorted(actual.items()):
            print(f"{k}: {v} (baseline={baseline.get(k, v)})")
        return 1 if violations else 0

    if cmd == "tighten":
        if violations:
            for item in violations:
                print(f"web-bundle-budget ERROR: {item}", file=sys.stderr)
            return 1
        updated = {k: min(int(baseline.get(k, v)), v) for k, v in actual.items()}
        baseline_path.write_text(json.dumps(updated, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        print(f"web-bundle-budget: tightened baseline ({len(improvements)} improvements)")
        return 0

    if violations:
        for item in violations:
            print(f"web-bundle-budget ERROR: {item}", file=sys.stderr)
        return 1
    print(f"web-bundle-budget: OK (entry_js={actual['entry_preload_js_bytes']}B, max_app_js={actual['max_app_js_bytes']}B)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
