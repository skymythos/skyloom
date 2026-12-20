#!/usr/bin/env python3
"""并行执行门禁自身回归测试，对重型测试文件按方法分片并发，并按固定顺序汇报结果。"""

import ast
from concurrent.futures import ThreadPoolExecutor
import importlib.util
from pathlib import Path
import subprocess
import sys
import time
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from workers import gate_test_workers  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]

GATE_TESTS = [
    ("claude-hook", [sys.executable, "scripts/quality/test-claude-hook.py"]),
    ("check-cache", [sys.executable, "scripts/quality/test-check-cache.py"]),
    ("python-compat", [sys.executable, "scripts/quality/test-python-compat.py"]),
    ("local-gates", [sys.executable, "scripts/quality/test-local-gates.py"]),
    ("agent-skills", [sys.executable, "scripts/quality/test-agent-skills.py"]),
    ("context-kg-lint", [sys.executable, "-m", "unittest", "discover", "-s", "scripts/context-kg/tests"]),
    ("reachability", [sys.executable, "scripts/quality/test-reachability.py"]),
    ("http-operation-ids", [sys.executable, "scripts/generate-http-operation-ids_test.py"]),
    ("wait-sessions", ["node", "--test", "scripts/quality/wait-sessions.test.mjs"]),
    ("reachability-api", ["node", "--test", "scripts/quality/reachability-api.test.mjs"]),
    ("runtime-tools", [sys.executable, "scripts/quality/test-runtime-tools.py"]),
    ("build-zips", [sys.executable, "ai-artifacts/scripts/test_build_zips.py"]),
    ("formal-sync", [sys.executable, "scripts/quality/test-formal-sync.py"]),
    ("ratchet-budget", [sys.executable, "scripts/quality/test-ratchet-budget.py"]),
    ("web-bundle-budget", [sys.executable, "scripts/quality/test-web-bundle-budget.py"]),
    ("package-cohesion", [sys.executable, "scripts/quality/test-package-cohesion.py"]),
    ("worktree-slots", [sys.executable, "scripts/quality/test-worktree-slots.py"]),
    ("claude-pretool-guard", [sys.executable, "scripts/quality/test-claude-pretool-guard.py"]),
    ("fast-file-cache", [sys.executable, "scripts/quality/test-fast-file-cache.py"]),
    ("actions-billing-gate", ["bash", "scripts/quality/actions-billing-gate_test.sh"]),
]

SHARDABLE = {
    "claude-hook": "scripts/quality/test-claude-hook.py",
    "check-cache": "scripts/quality/test-check-cache.py",
    "local-gates": "scripts/quality/test-local-gates.py",
}


def _discover_test_methods(rel_path):
    path = ROOT / rel_path
    tree = ast.parse(path.read_text(encoding="utf-8"), filename=str(path))
    methods = []
    for node in tree.body:
        if not isinstance(node, ast.ClassDef):
            continue
        is_testcase = any(
            (isinstance(base, ast.Attribute) and base.attr == "TestCase")
            or (isinstance(base, ast.Name) and base.id == "TestCase")
            for base in node.bases
        )
        if not is_testcase:
            continue
        for item in node.body:
            if isinstance(item, ast.FunctionDef) and item.name.startswith("test_"):
                methods.append(f"{node.name}.{item.name}")
    return methods


def _run_shard_entry(rel_path, test_names):
    file_path = (ROOT / rel_path).resolve()
    sys.path.insert(0, str(file_path.parent))
    spec = importlib.util.spec_from_file_location("_gate_shard_mod", file_path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    loader = unittest.TestLoader()
    suite = loader.loadTestsFromNames(test_names, module=module)
    runner = unittest.TextTestRunner(verbosity=1)
    result = runner.run(suite)
    return 0 if result.wasSuccessful() else 1


def _run_one(command):
    started = time.monotonic()
    result = subprocess.run(command, cwd=ROOT, capture_output=True, text=True)
    return started, time.monotonic(), result.returncode, result.stdout, result.stderr


def main():
    if len(sys.argv) >= 4 and sys.argv[1] == "--run-shard":
        return _run_shard_entry(sys.argv[2], sys.argv[3:])

    max_workers = min(24, max(2, gate_test_workers()))
    shard_count = min(4, max(2, max_workers // 2))
    script_self = str(Path(__file__).resolve())

    jobs = {}
    with ThreadPoolExecutor(max_workers=max_workers) as executor:
        for name, command in GATE_TESTS:
            rel_path = SHARDABLE.get(name)
            if rel_path:
                methods = _discover_test_methods(rel_path)
                if len(methods) >= shard_count:
                    buckets = [methods[i::shard_count] for i in range(shard_count) if methods[i::shard_count]]
                    jobs[name] = [
                        executor.submit(_run_one, [sys.executable, script_self, "--run-shard", rel_path, *bucket])
                        for bucket in buckets
                    ]
                    continue
            jobs[name] = [executor.submit(_run_one, command)]

        failed = 0
        for name, _ in GATE_TESTS:
            outcomes = [fut.result() for fut in jobs[name]]
            wall = round(max(end for _, end, _, _, _ in outcomes) - min(start for start, _, _, _, _ in outcomes), 2)
            bad = [item for item in outcomes if item[2] != 0]
            status = "PASS" if not bad else f"FAIL(exit={bad[0][2]})"
            print(f"gate-test {name}: {status} ({wall}s)", flush=True)
            if bad:
                failed = 1
                for _, _, code, stdout, stderr in bad:
                    if stdout:
                        print(stdout, end="" if stdout.endswith("\n") else "\n", flush=True)
                    if stderr:
                        print(stderr, end="" if stderr.endswith("\n") else "\n", file=sys.stderr, flush=True)
    return failed


if __name__ == "__main__":
    raise SystemExit(main())
