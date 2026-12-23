#!/usr/bin/env python3
"""运行单个 Go 模块测试：按依赖图收敛受影响包、带 -trimpath 复用 GOCACHE，并对受影响重包与其余包重叠分片并发。"""

import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import run_go_sharded_pkg  # noqa: E402
import workers  # noqa: E402
import worktree_slots  # noqa: E402


DEFAULT_HEAVY_PACKAGES = (
    "internal/agentconversation",
    "internal/bootstrap/application",
    "internal/workdir/project",
)


def heavy_packages():
    override = os.environ.get("FUSION_GO_HEAVY_PKGS", "").strip()
    if override:
        return tuple(item.strip().strip("/") for item in override.split(",") if item.strip())
    return DEFAULT_HEAVY_PACKAGES


def _normalize_target(target):
    stripped = target.strip()
    if stripped == ".":
        return "."
    return stripped.removeprefix("./").rstrip("/")


def _format_target(rel):
    return "." if rel == "." else f"./{rel}"


def _relative_pkg_dir(dir_str, module_abs):
    pkg_path = Path(dir_str)
    try:
        rel = pkg_path.relative_to(module_abs)
    except ValueError:
        try:
            rel = pkg_path.resolve().relative_to(module_abs)
        except ValueError:
            return None
    rel_str = rel.as_posix()
    return "." if rel_str == "." else rel_str


def _list_module_packages(module_path):
    res = subprocess.run(["go", "list", "-f", "{{.Dir}}", "./..."], cwd=module_path, capture_output=True, text=True)
    if res.returncode != 0:
        return []
    module_abs = module_path.resolve()
    rels = []
    for line in res.stdout.splitlines():
        raw = line.strip()
        if not raw:
            continue
        rel = _relative_pkg_dir(raw, module_abs)
        if rel is not None:
            rels.append(rel)
    return rels


def _load_module_test_graph(module_path):
    """通过单次 go list -test -json 构建模块内每个包的完整传递测试依赖闭包（含 TestImports/XTestImports）。

    返回 (closures_by_rel, rel_by_import)，若 go list 失败或输出非结构化 JSON（如测试桩）则返回 (None, None)。
    """
    res = subprocess.run(
        ["go", "list", "-test", "-json=Dir,ImportPath,ForTest,Deps,TestImports,XTestImports", "./..."],
        cwd=module_path,
        capture_output=True,
        text=True,
    )
    if res.returncode != 0 or not res.stdout.strip():
        return None, None

    decoder = json.JSONDecoder()
    text = res.stdout
    idx = 0
    length = len(text)
    objects = []
    while idx < length:
        while idx < length and text[idx].isspace():
            idx += 1
        if idx >= length:
            break
        try:
            obj, idx = decoder.raw_decode(text, idx)
        except (ValueError, json.JSONDecodeError):
            return None, None
        if not isinstance(obj, dict):
            return None, None
        objects.append(obj)

    if not objects:
        return None, None

    module_abs = module_path.resolve()
    closures_by_rel = {}
    rel_by_import = {}
    deps_by_import = {}

    for obj in objects:
        raw_dir = obj.get("Dir")
        imp = obj.get("ImportPath", "")
        if not raw_dir or not imp:
            continue
        rel = _relative_pkg_dir(raw_dir, module_abs)
        if rel is None:
            continue
        for_test = obj.get("ForTest") or ""
        deps = set(obj.get("Deps") or ())
        test_imports = set(obj.get("TestImports") or ())
        xtest_imports = set(obj.get("XTestImports") or ())
        if not for_test and not imp.endswith(".test") and " [" not in imp:
            rel_by_import[imp] = rel
            deps_by_import[imp] = {imp} | deps
        bucket = closures_by_rel.setdefault(rel, set())
        if for_test:
            bucket.add(for_test)
        elif not imp.endswith(".test") and " [" not in imp:
            bucket.add(imp)
        bucket.update(deps)
        bucket.update(test_imports)
        bucket.update(xtest_imports)

    if not closures_by_rel or not rel_by_import:
        return None, None

    # 额外将同模块直接 TestImports/XTestImports 的传递 Deps 合并进来，防止某些构造不含合成 .test 对象。
    for rel, bucket in closures_by_rel.items():
        extra = set()
        for imp in bucket:
            if imp in deps_by_import:
                extra.update(deps_by_import[imp])
        bucket.update(extra)

    return closures_by_rel, rel_by_import


def _changed_package_imports(module_path, changed_rel_files):
    """解析变更文件所属 Go 包的 import path；存在非包根目录文件或无法定位时返回 None 表示保守全影响。"""
    pkg_dirs = set()
    for rel in changed_rel_files:
        clean = rel.strip().lstrip("./")
        if not clean or clean == "AGENTS.md" or clean.endswith("/AGENTS.md"):
            continue
        parent = Path(clean).parent.as_posix()
        if parent in ("", "."):
            if Path(clean).suffix != ".go" and clean not in {"go.mod", "go.sum"}:
                # 根目录非 Go 测试或配置文件可能被任意包读取
                return None
            pkg_dirs.add(".")
        else:
            pkg_dirs.add(parent)
    if not pkg_dirs:
        return None
    dirs_ordered = [_format_target(d) for d in sorted(pkg_dirs)]
    res = subprocess.run(["go", "list", "-f", "{{.ImportPath}}", *dirs_ordered], cwd=module_path, capture_output=True, text=True)
    if res.returncode != 0:
        return None
    imports = {line.strip() for line in res.stdout.splitlines() if line.strip()}
    return imports or None


def _is_heavy_affected(module_path, heavy_rel, changed_rel_files, shared, target_imports, closures_by_rel=None):
    if shared:
        return True
    prefix = heavy_rel + "/"
    for rel in changed_rel_files:
        clean = rel.strip().lstrip("./")
        if clean == heavy_rel or clean.startswith(prefix):
            return True
    if target_imports is None:
        return True
    if closures_by_rel is not None:
        closure = closures_by_rel.get(heavy_rel)
        if closure is None:
            return True
        return bool(closure & target_imports)
    res = subprocess.run(["go", "list", "-json", f"./{heavy_rel}"], cwd=module_path, capture_output=True, text=True)
    if res.returncode != 0:
        return True
    try:
        decoder = json.JSONDecoder()
        info, _ = decoder.raw_decode(res.stdout.lstrip())
    except (ValueError, json.JSONDecodeError):
        return True
    if not isinstance(info, dict):
        return True
    touched = {info.get("ImportPath", "")}
    for key in ("Deps", "TestImports", "XTestImports"):
        values = info.get(key) or []
        if isinstance(values, list):
            touched.update(values)
    return bool(touched & target_imports)


def _select_affected_targets(targets, changed_files, shared, shared_imports, target_imports, closures_by_rel):
    """在非 FUSION_FULL_TEST 模式下，将 ./... 精确收敛为传递受影响的包集合。"""
    if os.environ.get("FUSION_FULL_TEST") == "1":
        return targets, False
    if shared or "./..." not in targets:
        return targets, False
    if target_imports is None or closures_by_rel is None:
        return targets, False
    if not changed_files and not shared_imports:
        return targets, False

    affected_rels = {
        rel for rel, closure in closures_by_rel.items()
        if closure & target_imports
    }
    # 变更位于本模块内却未能映射到任何包（如特殊 build tag），保守回退到全量 ./...。
    if changed_files and not affected_rels:
        return targets, False

    narrowed = []
    seen = set()
    for t in targets:
        if t == "./...":
            for rel in sorted(affected_rels):
                formatted = _format_target(rel)
                if formatted not in seen:
                    seen.add(formatted)
                    narrowed.append(formatted)
        elif t not in seen:
            seen.add(t)
            narrowed.append(t)
    return narrowed, True


def _run_sharded_captured(module_path, pkg_rel, shards, parallel_per_shard, timeout, compile_parallel):
    script = Path(__file__).with_name("run_go_sharded_pkg.py")
    cmd = [
        sys.executable,
        str(script),
        str(module_path),
        pkg_rel,
        str(shards),
        str(parallel_per_shard),
        timeout,
        str(compile_parallel),
    ]
    res = subprocess.run(cmd, capture_output=True, text=True)
    return res.returncode, res.stdout, res.stderr


def _run_go_test(module_path, targets, pkg_p, parallel, timeout, capture=False):
    cmd = ["go", "test", "-race", "-trimpath", "-p", str(pkg_p), "-parallel", str(parallel), "-timeout", timeout, *targets]
    if capture:
        res = subprocess.run(cmd, cwd=module_path, capture_output=True, text=True)
        return res.returncode, res.stdout, res.stderr
    return subprocess.run(cmd, cwd=module_path).returncode


def _effective_budget(pkg_p, parallel, shards):
    """持有跨 worktree 槽位后按活跃 worktree 数动态收敛并发；显式 FUSION_GATE_WORKERS 时保持调用方参数。"""
    if os.environ.get("FUSION_GATE_WORKERS", "").strip():
        return pkg_p, parallel, shards
    return (
        min(pkg_p, workers.go_pkg_workers()),
        min(parallel, workers.gate_workers()),
        min(shards, workers.go_shard_count()),
    )


def run_module_tests(module_dir, targets, pkg_p, parallel, shards, timeout, changed_files, shared, shared_imports=None):
    module_path = Path(module_dir).resolve()
    shared_imports = [item.strip() for item in (shared_imports or []) if item and item.strip()]

    with worktree_slots.HeavySlot(module_path):
        pkg_p, parallel, shards = _effective_budget(pkg_p, parallel, shards)

        target_imports = None
        if not shared:
            if changed_files:
                local_imports = _changed_package_imports(module_path, changed_files)
                if local_imports is not None:
                    target_imports = set(local_imports) | set(shared_imports)
            elif shared_imports:
                target_imports = set(shared_imports)

        closures_by_rel = None
        if not shared and target_imports is not None and "./..." in targets:
            closures_by_rel, _ = _load_module_test_graph(module_path)

        effective_targets, narrowed = _select_affected_targets(
            targets, changed_files, shared, shared_imports, target_imports, closures_by_rel,
        )
        if narrowed and not effective_targets:
            return 0
        if narrowed and closures_by_rel is not None:
            print(
                f"go-test ({module_path.name}): 按依赖图收敛为 {len(effective_targets)}/{len(closures_by_rel)} 个受影响包",
                flush=True,
            )

        candidates = [pkg for pkg in heavy_packages() if (module_path / pkg).is_dir()]
        if parallel < 2 or not candidates:
            return _run_go_test(module_path, effective_targets, pkg_p, parallel, timeout)

        norm_targets = {_normalize_target(t) for t in effective_targets}
        has_all = "./..." in effective_targets
        matched_heavy = [pkg for pkg in candidates if has_all or pkg in norm_targets]
        if not matched_heavy:
            return _run_go_test(module_path, effective_targets, pkg_p, parallel, timeout)

        sharded_heavy = [
            pkg for pkg in matched_heavy
            if _is_heavy_affected(module_path, pkg, changed_files, shared, target_imports, closures_by_rel=closures_by_rel)
        ]
        if not sharded_heavy:
            return _run_go_test(module_path, effective_targets, pkg_p, parallel, timeout)

        sharded_set = set(sharded_heavy)
        remaining = []
        for t in effective_targets:
            if t == "./...":
                for rel in _list_module_packages(module_path):
                    if rel not in sharded_set:
                        remaining.append(_format_target(rel))
            elif _normalize_target(t) not in sharded_set:
                remaining.append(t)

        if not remaining and len(sharded_heavy) == 1:
            return run_go_sharded_pkg.run_sharded(
                str(module_path), f"./{sharded_heavy[0]}", shards, 2, timeout, compile_parallel=pkg_p,
            )

        tasks = len(sharded_heavy) + (1 if remaining else 0)
        results = []
        with ThreadPoolExecutor(max_workers=min(tasks, 4)) as executor:
            heavy_futures = [
                executor.submit(_run_sharded_captured, module_path, f"./{pkg}", shards, 2, timeout, pkg_p)
                for pkg in sharded_heavy
            ]
            rem_future = (
                executor.submit(_run_go_test, module_path, remaining, pkg_p, parallel, timeout, True)
                if remaining else None
            )
            for fut in heavy_futures:
                results.append(fut.result())
            if rem_future is not None:
                results.append(rem_future.result())

        failed = 0
        for code, out, err in results:
            if out:
                print(out, end="" if out.endswith("\n") else "\n", flush=True)
            if err:
                print(err, end="" if err.endswith("\n") else "\n", file=sys.stderr, flush=True)
            if code != 0:
                failed = 1
        return failed


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--module-dir", required=True)
    parser.add_argument("--pkg-p", type=int, required=True)
    parser.add_argument("--parallel", type=int, required=True)
    parser.add_argument("--shards", type=int, required=True)
    parser.add_argument("--timeout", default="20m")
    parser.add_argument("--shared", action="store_true")
    parser.add_argument("--shared-import", action="append", default=[])
    parser.add_argument("--changed-file", action="append", default=[])
    parser.add_argument("targets", nargs="+")
    args = parser.parse_args()
    return run_module_tests(
        args.module_dir, args.targets, args.pkg_p, args.parallel, args.shards,
        args.timeout, args.changed_file, args.shared, shared_imports=args.shared_import,
    )


if __name__ == "__main__":
    raise SystemExit(main())
