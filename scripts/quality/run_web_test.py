#!/usr/bin/env python3
"""按变更范围运行前端测试：常规改动用 Vitest --changed 精确筛选，涉及全局配置或 FUSION_FULL_TEST=1 时回退全量分片并发。"""

from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_cache  # noqa: E402
from workers import web_workers  # noqa: E402
import worktree_slots  # noqa: E402

WEB_DIR = "components/console/web"
WEB_PREFIX = WEB_DIR + "/"
HEAVY_SPEC = "src/pages/workspace-chat-page.test.tsx"
REGEX_META_RE = re.compile(r"([\\^$.*+?()[\]{}|/])")
RELATED_FULL_THRESHOLD = 250

GLOBAL_WEB_TRIGGERS = {
    "package.json",
    "pnpm-lock.yaml",
    "pnpm-workspace.yaml",
    ".npmrc",
    ".nvmrc",
    ".node-version",
    "lefthook.yml",
    "scripts/quality/web-check.sh",
    "scripts/quality/run_web_test.py",
    "scripts/quality/check_cache.py",
    "scripts/quality/workers.py",
    "scripts/quality/worktree_slots.py",
}


def _changed_files(root, base):
    diff_out = subprocess.check_output(["git", "diff", "--name-only", base], cwd=root)
    other_out = subprocess.check_output(["git", "ls-files", "--others", "--exclude-standard"], cwd=root)
    paths = set(os.fsdecode(diff_out).splitlines()) | set(os.fsdecode(other_out).splitlines())
    return sorted(p for p in paths if p)


def _path_in_go_module(root, rel_path):
    if rel_path == "AGENTS.md" or rel_path.endswith("/AGENTS.md"):
        return False
    if rel_path.startswith(("go.work", "contracts/", "libraries/", "third_party/acp-go-sdk/")):
        return True
    if rel_path.endswith(("/go.mod", "/go.sum")) or rel_path in {"go.mod", "go.sum"}:
        return True
    cur = Path(rel_path).parent
    while str(cur) not in ("", "."):
        if (root / cur / "go.mod").is_file():
            return True
        cur = cur.parent
    return False


def has_go_changes(root, base):
    return any(_path_in_go_module(root, path) for path in _changed_files(root, base))


def is_go_test_active(root, base):
    try:
        if not has_go_changes(root, base):
            return False
        return not check_cache.is_cached_pass(
            "go-test", "go", ["scripts/quality/go-check.sh", "test", base],
        )
    except (OSError, subprocess.SubprocessError):
        return True


def _should_run_full_suite(root, changed):
    """凡涉及依赖、Vite/TS 配置、虚拟 i18n 插件、全局测试 setup、删除源码或显式 FUSION_FULL_TEST=1，均回退全量测试。"""
    if os.environ.get("FUSION_FULL_TEST") == "1":
        return True
    if not changed:
        return True
    has_web_src = False
    for path in changed:
        if path == "AGENTS.md" or path.endswith("/AGENTS.md"):
            continue
        if path in GLOBAL_WEB_TRIGGERS:
            return True
        if not path.startswith(WEB_PREFIX):
            continue
        sub = path[len(WEB_PREFIX):]
        if not sub.startswith("src/"):
            return True
        if sub.startswith(("src/lib/i18n/", "src/test/")):
            return True
        if not (root / path).exists():
            return True
        has_web_src = True
    return not has_web_src


def _discover_related_specs(root, base):
    """通过 vitest list --filesOnly --json --passWithNoTests --changed <base> 发现受影响的测试文件列表。

    若命令失败或输出非 JSON 数组（例如单测桩），返回 None 表示保守回退全量套件。
    """
    cmd = [
        "pnpm", "--dir", WEB_DIR, "exec", "vitest", "list",
        "--filesOnly", "--json", "--passWithNoTests", "--changed", base,
    ]
    res = subprocess.run(cmd, cwd=root, capture_output=True, text=True)
    if res.returncode != 0:
        return None
    raw = res.stdout.strip()
    if not raw:
        return None
    try:
        items = json.loads(raw)
    except ValueError:
        return None
    if not isinstance(items, list):
        return None
    web_root = (root / WEB_DIR).resolve()
    specs = []
    seen = set()
    for item in items:
        if not isinstance(item, dict) or not isinstance(item.get("file"), str):
            return None
        file_path = Path(item["file"])
        if file_path.is_absolute():
            try:
                rel = file_path.resolve().relative_to(web_root).as_posix()
            except ValueError:
                rel = file_path.as_posix()
        else:
            rel = file_path.as_posix().removeprefix("./")
        if rel not in seen:
            seen.add(rel)
            specs.append(rel)
    return sorted(specs)


def _js_regex_escape(value):
    return REGEX_META_RE.sub(r"\\\1", value)


def _list_heavy_tests(root):
    cmd = ["pnpm", "--dir", WEB_DIR, "exec", "vitest", "list", HEAVY_SPEC, "--json"]
    res = subprocess.run(cmd, cwd=root, capture_output=True, text=True)
    if res.returncode != 0:
        if res.stdout:
            print(res.stdout, end="", flush=True)
        if res.stderr:
            print(res.stderr, end="", file=sys.stderr, flush=True)
        raise SystemExit(res.returncode)
    items = json.loads(res.stdout)
    return [item["name"].replace(" > ", " ") for item in items]


def _chunk_buckets(names, shard_count):
    chunk_size = (len(names) + shard_count - 1) // shard_count
    return [names[i:i + chunk_size] for i in range(0, len(names), chunk_size)]


def _run_shard(root, idx, total, bucket):
    pattern = "^(?:" + "|".join(_js_regex_escape(name) for name in bucket) + ")$"
    cmd = ["pnpm", "--dir", WEB_DIR, "exec", "vitest", "run", "--maxWorkers=1", HEAVY_SPEC, "-t", pattern]
    started = time.monotonic()
    res = subprocess.run(cmd, cwd=root, capture_output=True, text=True)
    seconds = round(time.monotonic() - started, 2)
    return idx, total, len(bucket), seconds, res.returncode, res.stdout, res.stderr


def _format_shard_output(results, total_tests, elapsed):
    failed = 0
    out_lines = []
    err_lines = []
    for idx, total, count, seconds, code, stdout, stderr in results:
        status = "ok" if code == 0 else f"FAIL(exit={code})"
        out_lines.append(f"web-shard {idx}/{total} ({HEAVY_SPEC}, {count} tests): {status} {seconds}s")
        if code != 0:
            failed = 1
            if stdout:
                out_lines.append(stdout.rstrip("\n"))
            if stderr:
                err_lines.append(stderr.rstrip("\n"))
    if failed == 0:
        out_lines.append(f"ok  \t{HEAVY_SPEC} (sharded x{len(results)}, {total_tests} tests)\t{elapsed}s")
    return failed, out_lines, err_lines


def _run_heavy_sharded(root, shard_target):
    names = _list_heavy_tests(root)
    if not names:
        return 0, [], []
    shard_count = max(1, min(shard_target, len(names)))
    buckets = _chunk_buckets(names, shard_count)
    started = time.monotonic()
    with ThreadPoolExecutor(max_workers=len(buckets)) as executor:
        futures = [
            executor.submit(_run_shard, root, idx + 1, len(buckets), bucket)
            for idx, bucket in enumerate(buckets)
        ]
        results = [future.result() for future in futures]
    elapsed = round(time.monotonic() - started, 2)
    return _format_shard_output(results, len(names), elapsed)


def _run_remaining(root, rest_workers):
    cmd = ["pnpm", "--dir", WEB_DIR, "exec", "vitest", "run", "--exclude", HEAVY_SPEC, f"--maxWorkers={rest_workers}"]
    res = subprocess.run(cmd, cwd=root, capture_output=True, text=True)
    return res.returncode, res.stdout, res.stderr


def _run_selected_specs(root, specs, worker_limit):
    cmd = ["pnpm", "--dir", WEB_DIR, "exec", "vitest", "run", f"--maxWorkers={worker_limit}", *specs]
    res = subprocess.run(cmd, cwd=root, capture_output=True, text=True)
    return res.returncode, res.stdout, res.stderr


def _emit_output(text, stream):
    if text:
        print(text, end="" if text.endswith("\n") else "\n", file=stream, flush=True)


def _run_node_script_test(root, script_name):
    cmd = ["pnpm", "--dir", WEB_DIR, "run", script_name]
    res = subprocess.run(cmd, cwd=root, capture_output=True, text=True)
    return res.returncode, res.stdout, res.stderr


def _run_related_suite(root, related_specs, workers, heavy_exists):
    print(f"web-test: 按变更依赖图收敛为 {len(related_specs)} 个受影响 Vitest 测试文件", flush=True)
    has_heavy = HEAVY_SPEC in related_specs and heavy_exists and workers >= 2
    other_specs = [spec for spec in related_specs if spec != HEAVY_SPEC] if has_heavy else list(related_specs)
    shard_target = 3 if workers >= 6 else 2
    rest_workers = max(1, workers - (shard_target if workers >= 4 else 1)) if has_heavy else workers

    with ThreadPoolExecutor(max_workers=4) as executor:
        i18n_future = executor.submit(_run_node_script_test, root, "test:i18n-check")
        ui_lint_future = executor.submit(_run_node_script_test, root, "test:ui-lint")
        shard_future = executor.submit(_run_heavy_sharded, root, shard_target) if has_heavy else None
        specs_future = executor.submit(_run_selected_specs, root, other_specs, rest_workers) if other_specs else None

        i18n_code, i18n_out, i18n_err = i18n_future.result()
        ui_code, ui_out, ui_err = ui_lint_future.result()
        shard_code, shard_out, shard_err = shard_future.result() if shard_future else (0, [], [])
        specs_code, specs_out, specs_err = specs_future.result() if specs_future else (0, "", "")

    _emit_output(i18n_out, sys.stdout)
    _emit_output(i18n_err, sys.stderr)
    _emit_output(ui_out, sys.stdout)
    _emit_output(ui_err, sys.stderr)
    for line in shard_out:
        print(line, flush=True)
    for line in shard_err:
        print(line, file=sys.stderr, flush=True)
    _emit_output(specs_out, sys.stdout)
    _emit_output(specs_err, sys.stderr)
    return 1 if any(code != 0 for code in (i18n_code, ui_code, shard_code, specs_code)) else 0


def run_web_tests(root, base):
    with worktree_slots.HeavySlot(root):
        workers = web_workers(go_active=is_go_test_active(root, base))
        heavy_path = root / WEB_DIR / HEAVY_SPEC
        changed = _changed_files(root, base)

        if not _should_run_full_suite(root, changed):
            related_specs = _discover_related_specs(root, base)
            if related_specs is not None and len(related_specs) <= RELATED_FULL_THRESHOLD:
                return _run_related_suite(root, related_specs, workers, heavy_path.is_file())

        if workers < 2 or not heavy_path.is_file():
            return subprocess.run(
                ["pnpm", "--dir", WEB_DIR, "run", "test", f"--maxWorkers={workers}"],
                cwd=root,
            ).returncode

        shard_target = 3 if workers >= 6 else 2
        rest_workers = max(1, workers - (shard_target if workers >= 4 else 1))
        with ThreadPoolExecutor(max_workers=4) as executor:
            i18n_future = executor.submit(_run_node_script_test, root, "test:i18n-check")
            ui_lint_future = executor.submit(_run_node_script_test, root, "test:ui-lint")
            shard_future = executor.submit(_run_heavy_sharded, root, shard_target)
            rest_future = executor.submit(_run_remaining, root, rest_workers)
            i18n_code, i18n_out, i18n_err = i18n_future.result()
            ui_code, ui_out, ui_err = ui_lint_future.result()
            shard_code, shard_out, shard_err = shard_future.result()
            rest_code, rest_out, rest_err = rest_future.result()

        _emit_output(i18n_out, sys.stdout)
        _emit_output(i18n_err, sys.stderr)
        _emit_output(ui_out, sys.stdout)
        _emit_output(ui_err, sys.stderr)
        for line in shard_out:
            print(line, flush=True)
        for line in shard_err:
            print(line, file=sys.stderr, flush=True)
        _emit_output(rest_out, sys.stdout)
        _emit_output(rest_err, sys.stderr)
        return 1 if any(code != 0 for code in (i18n_code, ui_code, shard_code, rest_code)) else 0


def main():
    if len(sys.argv) != 2:
        raise SystemExit("用法：run_web_test.py <base>")
    root = Path(os.fsdecode(subprocess.check_output(["git", "rev-parse", "--show-toplevel"])).strip())
    return run_web_tests(root, sys.argv[1])


if __name__ == "__main__":
    raise SystemExit(main())
