#!/usr/bin/env python3
"""Enforce a non-regressing quality ratchet on oversized files and structural debt metrics."""

from __future__ import annotations

import argparse
import json
from pathlib import Path
import re
import subprocess
import sys

FILE_LINE_LIMIT = 500
FUNC_LINE_LIMIT = 60
BASELINE_REL = Path("scripts/quality/ratchet-baseline.json")

SCAN_EXTS = (".go", ".ts", ".tsx")
TEST_SUFFIXES = ("_test.go", ".test.ts", ".test.tsx", ".spec.ts", ".spec.tsx")
GENERATED_PREFIXES = (
    "contracts/gen/",
    "components/console/web/src/api/generated/",
    "components/control-plane/internal/transport/httpapi/generated/",
)
BOOTSTRAP_APP_PREFIX = "components/control-plane/internal/bootstrap/application/"
SAFEHTTP_PREFIX = "libraries/platform/safehttp/"
MAP_STRING_ANY_RE = re.compile(r"\bmap\[string\](?:any|interface\{\})")
RAW_GOROUTINE_RE = re.compile(r"\bgo\s+(?:func\b|[A-Za-z_])")
CTX_BACKGROUND_RE = re.compile(r"\bcontext\.(?:Background|TODO)\(\)")
RAW_HTTP_CLIENT_RE = re.compile(r"\bhttp\.DefaultClient\b|&http\.Client\{")
IGNORED_ERR_RE = re.compile(r"^\s*_\s*=\s*\S+\(")
SAFEIO_PREFIX = "libraries/platform/safeio/"
FAKECLOCK_PREFIX = "libraries/testkit/fakeclock/"
WEB_SRC_PREFIX = "components/console/web/src/"
WEB_QUERY_FEEDBACK_REL = "components/console/web/src/lib/query-feedback.ts"
WEB_REFETCH_RE = re.compile(r"\brefetchInterval\b")
WEB_REFETCH_FALSE_RE = re.compile(r"\brefetchInterval\s*:\s*false\b")
GENERATED_MARKERS = ("Code generated", "DO NOT EDIT")


def repo_root() -> Path:
    return Path(__file__).resolve().parents[2]


def _list_repo_files(root: Path) -> list[str]:
    if (root / ".git").exists():
        raw = subprocess.check_output(
            ["git", "-C", str(root), "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
            stderr=subprocess.DEVNULL,
        )
        return sorted({p for p in raw.decode("utf-8", errors="replace").split("\0") if p})
    return sorted(p.relative_to(root).as_posix() for p in root.rglob("*") if p.is_file())


def _is_excluded_source(rel: str, head_text: str) -> bool:
    if not rel.endswith(SCAN_EXTS):
        return True
    if rel.endswith(TEST_SUFFIXES) or rel.endswith(".d.ts"):
        return True
    if rel.endswith((".pb.go", ".gen.go", ".gen.ts")):
        return True
    if "/third_party/" in f"/{rel}" or "/vendor/" in f"/{rel}":
        return True
    if rel.startswith(GENERATED_PREFIXES):
        return True
    return any(marker in head_text for marker in GENERATED_MARKERS)


def _count_go_funcs_over_limit(lines: list[str], limit: int = FUNC_LINE_LIMIT) -> int:
    count = 0
    in_func = False
    depth = 0
    start = 0
    for idx, line in enumerate(lines, 1):
        if not in_func and line.startswith("func "):
            depth = line.count("{") - line.count("}")
            if "{" in line and depth <= 0:
                continue
            if "{" in line:
                in_func = True
                start = idx
        elif in_func:
            depth += line.count("{") - line.count("}")
            if depth <= 0:
                if (idx - start + 1) > limit:
                    count += 1
                in_func = False
    return count


def _is_bounded_readall(rel: str, lines: list[str], idx: int) -> bool:
    if rel.startswith(SAFEIO_PREFIX):
        return True
    start = max(0, idx - 3)
    window = "\n".join(lines[start : idx + 1])
    return any(tok in window for tok in ("LimitReader", "MaxBytesReader", "safeio."))


def _count_go_reliability_signals(rel: str, lines: list[str], metrics: dict[str, int]) -> None:
    is_cmd = rel.startswith("cmd/") or "/cmd/" in rel
    is_safehttp = rel.startswith(SAFEHTTP_PREFIX)
    for idx, line in enumerate(lines):
        stripped = line.lstrip()
        if not stripped or stripped.startswith("//"):
            continue
        if RAW_GOROUTINE_RE.search(line) and "safego." not in line and ".Go(" not in line:
            metrics["go_prod_raw_goroutines"] += 1
        if not is_cmd and CTX_BACKGROUND_RE.search(line):
            metrics["go_prod_context_background"] += 1
        if not is_safehttp and RAW_HTTP_CLIENT_RE.search(line):
            metrics["go_prod_raw_http_clients"] += 1
        if IGNORED_ERR_RE.match(line):
            metrics["go_prod_ignored_errors"] += 1
        if "io.ReadAll(" in line and not _is_bounded_readall(rel, lines, idx):
            metrics["go_prod_unbounded_readall"] += 1
        if not rel.startswith(FAKECLOCK_PREFIX) and "time.After(" in line:
            metrics["go_prod_time_after_calls"] += 1


def _count_web_raw_refetch(rel: str, lines: list[str]) -> int:
    if not rel.startswith(WEB_SRC_PREFIX) or rel == WEB_QUERY_FEEDBACK_REL:
        return 0
    hits = 0
    for line in lines:
        stripped = line.lstrip()
        if not stripped or stripped.startswith(("//", "/*", "*")):
            continue
        if WEB_REFETCH_RE.search(line) and "adaptivePollInterval" not in line and not WEB_REFETCH_FALSE_RE.search(line):
            hits += 1
    return hits


def measure_repository(root: Path) -> tuple[dict[str, int], dict[str, int]]:
    """Measure all non-generated production source files and structural debt metrics."""
    oversized: dict[str, int] = {}
    metrics = {
        "oversized_files_count": 0,
        "bootstrap_application_prod_files": 0,
        "bootstrap_application_prod_lines": 0,
        "go_prod_functions_over_60_lines": 0,
        "go_prod_map_string_any": 0,
        "go_prod_raw_goroutines": 0,
        "go_prod_context_background": 0,
        "go_prod_raw_http_clients": 0,
        "go_prod_ignored_errors": 0,
        "go_prod_unbounded_readall": 0,
        "go_prod_time_after_calls": 0,
        "web_raw_refetch_intervals": 0,
        "web_handwritten_http_api_lines": 0,
        "web_handwritten_types_lines": 0,
    }

    for rel in _list_repo_files(root):
        path = root / rel
        if not path.is_file() or path.is_symlink():
            continue
        if not rel.endswith(SCAN_EXTS):
            continue
        try:
            text = path.read_text(encoding="utf-8", errors="replace")
        except OSError:
            continue
        lines = text.splitlines()
        head_text = "\n".join(lines[:15])
        if _is_excluded_source(rel, head_text):
            continue

        line_count = len(lines)
        if line_count > FILE_LINE_LIMIT:
            oversized[rel] = line_count

        if rel.endswith(".go"):
            metrics["go_prod_functions_over_60_lines"] += _count_go_funcs_over_limit(lines)
            metrics["go_prod_map_string_any"] += len(MAP_STRING_ANY_RE.findall(text))
            _count_go_reliability_signals(rel, lines, metrics)
            if rel.startswith(BOOTSTRAP_APP_PREFIX):
                metrics["bootstrap_application_prod_files"] += 1
                metrics["bootstrap_application_prod_lines"] += line_count
        else:
            metrics["web_raw_refetch_intervals"] += _count_web_raw_refetch(rel, lines)
            if rel == "components/console/web/src/lib/http-api.ts":
                metrics["web_handwritten_http_api_lines"] = line_count
            elif rel == "components/console/web/src/lib/types.ts":
                metrics["web_handwritten_types_lines"] = line_count

    metrics["oversized_files_count"] = len(oversized)
    return dict(sorted(oversized.items())), metrics


def evaluate_ratchet(
    baseline: dict,
    actual_oversized: dict[str, int],
    actual_metrics: dict[str, int],
) -> tuple[list[str], list[str]]:
    """Compare current measurements against baseline; return (violations, improvements)."""
    violations: list[str] = []
    improvements: list[str] = []

    base_files = baseline.get("oversized_files", {})
    base_metrics = baseline.get("metrics", {})
    limit = int(baseline.get("file_line_limit", FILE_LINE_LIMIT))

    for rel, actual_lines in sorted(actual_oversized.items()):
        if rel not in base_files:
            violations.append(
                f"{rel}: {actual_lines} lines exceeds {limit}-line ceiling (not in legacy baseline)"
            )
        elif actual_lines > int(base_files[rel]):
            violations.append(
                f"{rel}: grew from {base_files[rel]} to {actual_lines} lines (ratchet forbids growing legacy files)"
            )
        elif actual_lines < int(base_files[rel]):
            improvements.append(f"{rel}: {base_files[rel]} -> {actual_lines} lines")

    for rel, prev_lines in sorted(base_files.items()):
        if rel not in actual_oversized:
            improvements.append(f"{rel}: retired from oversized baseline (was {prev_lines} lines)")

    for key, prev_val in sorted(base_metrics.items()):
        cur_val = int(actual_metrics.get(key, 0))
        if cur_val > int(prev_val):
            violations.append(f"metric {key}: increased from {prev_val} to {cur_val}")
        elif cur_val < int(prev_val):
            improvements.append(f"metric {key}: {prev_val} -> {cur_val}")

    return violations, improvements


def load_baseline(path: Path) -> dict:
    return json.loads(path.read_text(encoding="utf-8"))


def write_baseline(path: Path, oversized: dict[str, int], metrics: dict[str, int]) -> None:
    payload = {
        "file_line_limit": FILE_LINE_LIMIT,
        "func_line_limit": FUNC_LINE_LIMIT,
        "metrics": metrics,
        "oversized_files": oversized,
    }
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def render_report(baseline: dict, actual_oversized: dict[str, int], actual_metrics: dict[str, int]) -> str:
    base_metrics = baseline.get("metrics", {})
    lines = ["| Metric | Baseline | Current | Delta |", "| --- | ---: | ---: | ---: |"]
    for key in sorted(actual_metrics):
        cur = actual_metrics[key]
        base = int(base_metrics.get(key, cur))
        delta = cur - base
        lines.append(f"| `{key}` | {base} | {cur} | {delta:+d} |")
    lines.append("")
    lines.append("Top oversized files:")
    for rel, ln in sorted(actual_oversized.items(), key=lambda x: (-x[1], x[0]))[:15]:
        lines.append(f"- {ln:5d} {rel}")
    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command")
    for name in ("check", "report", "tighten", "init"):
        p = sub.add_parser(name)
        p.add_argument("--root", type=Path, default=None)
        p.add_argument("--baseline", type=Path, default=None)

    args = parser.parse_args(argv)
    cmd = args.command or "check"
    root = (getattr(args, "root", None) or repo_root()).resolve()
    baseline_path = getattr(args, "baseline", None) or (root / BASELINE_REL)

    oversized, metrics = measure_repository(root)
    if cmd == "init":
        if baseline_path.exists():
            print(f"ratchet-budget ERROR: baseline already exists at {baseline_path}", file=sys.stderr)
            return 1
        write_baseline(baseline_path, oversized, metrics)
        print(f"ratchet-budget: initialized {baseline_path} ({len(oversized)} oversized files)")
        return 0

    if not baseline_path.is_file():
        print(f"ratchet-budget ERROR: missing baseline {baseline_path}", file=sys.stderr)
        return 1
    baseline = load_baseline(baseline_path)
    violations, improvements = evaluate_ratchet(baseline, oversized, metrics)

    if cmd == "report":
        print(render_report(baseline, oversized, metrics))
        return 1 if violations else 0

    if cmd == "tighten":
        if violations:
            for item in violations:
                print(f"ratchet-budget ERROR: {item}", file=sys.stderr)
            print("ratchet-budget ERROR: cannot tighten while violations exist", file=sys.stderr)
            return 1
        new_files = {
            rel: min(int(baseline["oversized_files"][rel]), ln)
            for rel, ln in oversized.items()
            if rel in baseline.get("oversized_files", {})
        }
        new_metrics = {
            key: min(int(baseline.get("metrics", {}).get(key, val)), val)
            for key, val in metrics.items()
        }
        write_baseline(baseline_path, dict(sorted(new_files.items())), new_metrics)
        print(f"ratchet-budget: tightened baseline ({len(improvements)} improvements recorded)")
        return 0

    if violations:
        for item in violations:
            print(f"ratchet-budget ERROR: {item}", file=sys.stderr)
        return 1
    if improvements:
        print(
            f"ratchet-budget: OK ({len(oversized)} oversized files tracked; "
            f"{len(improvements)} improvements ready — run `python3 scripts/quality/ratchet_budget.py tighten`)"
        )
    else:
        print(f"ratchet-budget: OK ({len(oversized)} oversized files, 0 regressions)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
