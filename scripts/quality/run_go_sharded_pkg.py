#!/usr/bin/env python3
"""将重型 Go 包编译为单个带 -race -trimpath 的测试二进制并按顶层测试名分片到多个独立进程并发执行。"""

from concurrent.futures import ThreadPoolExecutor
from contextlib import suppress
import hashlib
import json
import logging
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tempfile
import time

LOG = logging.getLogger(__name__)

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_cache  # noqa: E402
import workers  # noqa: E402
import worktree_slots  # noqa: E402

# 这些重型集成包在运行时会通过子进程编译/启动仓内其它目录，缓存键必须同时覆盖对应目录内容。
EXTRA_FIXTURE_DIRS = {
    "internal/bootstrap/application": (
        "components/agent-runner",
        "components/helpers/mcp-proxy",
        "libraries/agentruntime",
        "libraries/harness/agentruntime",
    ),
    "internal/agentconversation": (
        "libraries/agentruntime",
        "libraries/harness/agentruntime",
    ),
}

SHARD_VOLATILE_ENV_EXTRA = {
    "FUSION_FIXTURE_BIN_DIR",
    "FUSION_NO_SHARD_CACHE",
    "GOMAXPROCS",
}


def compile_test_binary(module_dir, pkg_rel_path, binary_path, compile_parallel=None):
    cmd = ["go", "test", "-race", "-trimpath"]
    if compile_parallel and compile_parallel > 0:
        cmd.append(f"-p={compile_parallel}")
    cmd += ["-c", "-o", str(binary_path), pkg_rel_path]
    result = subprocess.run(cmd, cwd=module_dir, capture_output=True, text=True)
    if result.returncode != 0:
        if result.stdout:
            print(result.stdout, end="", flush=True)
        if result.stderr:
            print(result.stderr, end="", file=sys.stderr, flush=True)
        raise SystemExit(result.returncode)


def list_top_level_tests(binary_path, pkg_cwd):
    result = subprocess.run([str(binary_path), "-test.list", "^Test"], cwd=pkg_cwd, capture_output=True, text=True)
    if result.returncode != 0:
        if result.stdout:
            print(result.stdout, end="", flush=True)
        if result.stderr:
            print(result.stderr, end="", file=sys.stderr, flush=True)
        raise SystemExit(result.returncode)
    tests = []
    for line in result.stdout.splitlines():
        name = line.strip()
        if name.startswith("Test") and name != "TestMain":
            tests.append(name)
    return tests


def shard_buckets(tests, shards):
    ordered = sorted(tests)
    count = max(1, min(shards, len(ordered))) if ordered else 0
    return [ordered[index::count] for index in range(count)]


def _repo_root(start_dir):
    try:
        raw = subprocess.check_output(
            ["git", "rev-parse", "--show-toplevel"],
            cwd=start_dir,
            stderr=subprocess.DEVNULL,
        )
        return Path(os.fsdecode(raw).strip()).resolve()
    except (OSError, subprocess.SubprocessError):
        return None


def _hash_file(digest, path):
    with open(path, "rb") as handle:
        while True:
            chunk = handle.read(1024 * 1024)
            if not chunk:
                break
            digest.update(chunk)


def _hash_non_go_package_files(digest, pkg_cwd):
    entries = []
    for dirpath, dirnames, filenames in os.walk(pkg_cwd):
        dirnames[:] = sorted(d for d in dirnames if d != ".git")
        for filename in sorted(filenames):
            if filename.endswith(".go"):
                continue
            full = Path(dirpath) / filename
            rel = full.relative_to(pkg_cwd).as_posix()
            entries.append((rel, full))
    for rel, full in sorted(entries):
        digest.update(rel.encode() + b"\0")
        try:
            st = os.lstat(full)
        except OSError:
            digest.update(b"<missing>\0")
            continue
        digest.update(str(st.st_mode).encode() + b"\0")
        if stat.S_ISLNK(st.st_mode):
            digest.update(os.fsencode(os.readlink(full)) + b"\0")
        elif stat.S_ISREG(st.st_mode):
            _hash_file(digest, full)
            digest.update(b"\0")


def _hash_git_subtrees(digest, repo_root, subtrees):
    existing = [sub for sub in subtrees if (repo_root / sub).exists()]
    if not existing:
        return
    try:
        stage_entries = subprocess.check_output(
            ["git", "ls-files", "-s", "-z", "--", *existing],
            cwd=repo_root,
            stderr=subprocess.DEVNULL,
        ).split(b"\0")
        dirty_raw = subprocess.check_output(
            ["git", "-c", "core.filemode=true", "diff-files", "--name-only", "-z", "--", *existing],
            cwd=repo_root,
            stderr=subprocess.DEVNULL,
        ).split(b"\0")
        others_raw = subprocess.check_output(
            ["git", "ls-files", "--others", "--exclude-standard", "-z", "--", *existing],
            cwd=repo_root,
            stderr=subprocess.DEVNULL,
        ).split(b"\0")
    except (OSError, subprocess.SubprocessError):
        digest.update(b"<git-unavailable>\0")
        return

    tracked = {}
    for entry in stage_entries:
        if not entry or b"\t" not in entry:
            continue
        meta, raw_path = entry.split(b"\t", 1)
        parts = meta.split(b" ")
        if len(parts) >= 2:
            tracked[raw_path] = (parts[0], parts[1])
    dirty = set(dirty_raw) - {b""}
    all_paths = sorted((set(tracked) | set(others_raw)) - {b""})
    for raw in all_paths:
        name = os.fsdecode(raw)
        path = repo_root / name
        digest.update(raw + b"\0")
        try:
            st = os.lstat(path)
        except OSError:
            digest.update(b"<missing>\0")
            continue
        digest.update(str(st.st_mode).encode() + b"\0")
        entry = tracked.get(raw)
        if entry is not None and raw not in dirty and entry[0] != b"120000" and stat.S_ISREG(st.st_mode):
            digest.update(entry[1] + b"\0")
        elif stat.S_ISLNK(st.st_mode):
            digest.update(os.fsencode(os.readlink(path)) + b"\0")
        elif stat.S_ISREG(st.st_mode):
            _hash_file(digest, path)
            digest.update(b"\0")


def _shard_cache_key(module_path, pkg_rel_path, binary_path, pkg_cwd, timeout):
    if os.environ.get("FUSION_NO_SHARD_CACHE") == "1":
        return None, None
    git_common = worktree_slots.common_git_dir(module_path)
    if git_common is None:
        return None, None
    repo_root = _repo_root(module_path)
    if repo_root is None:
        return None, None
    norm_pkg = pkg_rel_path.strip().removeprefix("./").rstrip("/")
    try:
        mod_rel = module_path.relative_to(repo_root).as_posix()
    except ValueError:
        mod_rel = module_path.name
    pkg_id = f"{mod_rel}/{norm_pkg}" if mod_rel not in ("", ".") else norm_pkg

    digest = hashlib.sha256()
    digest.update(b"fusion-go-shard-v1\0")
    digest.update(pkg_id.encode() + b"\0")
    digest.update(str(timeout).encode() + b"\0")
    _hash_file(digest, binary_path)
    digest.update(b"\0")
    _hash_non_go_package_files(digest, pkg_cwd)
    extra_dirs = EXTRA_FIXTURE_DIRS.get(norm_pkg)
    if extra_dirs:
        _hash_git_subtrees(digest, repo_root, extra_dirs)

    env = {}
    for key, value in os.environ.items():
        if check_cache.is_volatile_env(key) or key in SHARD_VOLATILE_ENV_EXTRA:
            continue
        env[key] = check_cache._normalize_path_env(value) if key == "PATH" else value
    digest.update(json.dumps(env, sort_keys=True).encode())

    slug = hashlib.sha256(pkg_id.encode()).hexdigest()[:16]
    cache_dir = git_common / "quality-cache" / "go-heavy" / slug
    return cache_dir, digest.hexdigest()


def _prune_shard_cache(cache_dir, keep_name, max_entries=16, max_age_days=14):
    try:
        cutoff = time.time() - max_age_days * 86400
        entries = []
        for item in cache_dir.iterdir():
            if not item.is_file() or item.name == keep_name or not item.name.endswith(".json"):
                continue
            try:
                entries.append((item.stat().st_mtime, item))
            except OSError:
                continue
        entries.sort(key=lambda pair: pair[0], reverse=True)
        for index, (mtime, item) in enumerate(entries):
            if index >= max_entries or mtime < cutoff:
                with suppress(OSError):
                    item.unlink()
    except OSError as exc:
        LOG.debug("shard cache prune skipped: %s", exc)


def run_shard(index, total, binary_path, pkg_cwd, bucket, parallel_per_shard, timeout, fixture_bin_dir, shard_gomaxprocs):
    pattern = "^(" + "|".join(re.escape(name) for name in bucket) + ")$"
    cmd = [
        str(binary_path),
        f"-test.parallel={parallel_per_shard}",
        f"-test.timeout={timeout}",
        f"-test.run={pattern}",
    ]
    env = dict(os.environ)
    env["FUSION_FIXTURE_BIN_DIR"] = str(fixture_bin_dir)
    if not env.get("GOMAXPROCS"):
        env["GOMAXPROCS"] = str(shard_gomaxprocs)
    started = time.monotonic()
    result = subprocess.run(cmd, cwd=pkg_cwd, env=env, capture_output=True, text=True)
    seconds = round(time.monotonic() - started, 2)
    return index, total, len(bucket), seconds, result.returncode, result.stdout, result.stderr


def run_sharded(module_dir, pkg_rel_path, shards, parallel_per_shard, timeout, compile_parallel=None):
    module_path = Path(module_dir).resolve()
    pkg_cwd = (module_path / pkg_rel_path).resolve()
    started = time.monotonic()
    with tempfile.TemporaryDirectory(prefix="fusion-go-shard-") as temp_dir:
        temp_path = Path(temp_dir)
        binary_path = temp_path / "pkg.test"
        fixture_bin_dir = temp_path / "fixtures"
        fixture_bin_dir.mkdir(parents=True, exist_ok=True)

        compile_test_binary(module_path, pkg_rel_path, binary_path, compile_parallel=compile_parallel)
        cache_dir, cache_key = _shard_cache_key(module_path, pkg_rel_path, binary_path, pkg_cwd, timeout)
        if cache_dir is not None and cache_key is not None:
            cache_file = cache_dir / f"{cache_key}.json"
            if cache_file.is_file():
                try:
                    record = json.loads(cache_file.read_text())
                    if isinstance(record, dict) and record.get("key") == cache_key and record.get("passed") is True:
                        test_count = record.get("tests", "?")
                        total_seconds = round(time.monotonic() - started, 2)
                        print(f"ok  \t{pkg_rel_path} (cached shard pass, {test_count} tests)\t{total_seconds}s", flush=True)
                        return 0
                except (OSError, ValueError) as exc:
                    LOG.debug("shard cache read missed %s: %s", cache_file, exc)

        tests = list_top_level_tests(binary_path, pkg_cwd)
        if not tests:
            print(f"{pkg_rel_path}: [no tests to run]", flush=True)
            return 0
        buckets = shard_buckets(tests, shards)
        shard_gomaxprocs = workers.go_shard_gomaxprocs(len(buckets))
        with ThreadPoolExecutor(max_workers=len(buckets)) as executor:
            futures = [
                executor.submit(
                    run_shard,
                    idx + 1,
                    len(buckets),
                    binary_path,
                    pkg_cwd,
                    bucket,
                    parallel_per_shard,
                    timeout,
                    fixture_bin_dir,
                    shard_gomaxprocs,
                )
                for idx, bucket in enumerate(buckets)
            ]
            results = [future.result() for future in futures]

        failed = 0
        for idx, total, count, seconds, code, stdout, stderr in results:
            status = "ok" if code == 0 else f"FAIL(exit={code})"
            print(f"shard {idx}/{total} ({pkg_rel_path}, {count} tests): {status} {seconds}s", flush=True)
            if code != 0:
                failed = 1
                if stdout:
                    print(stdout, end="" if stdout.endswith("\n") else "\n", flush=True)
                if stderr:
                    print(stderr, end="" if stderr.endswith("\n") else "\n", file=sys.stderr, flush=True)

        if failed == 0 and cache_dir is not None and cache_key is not None:
            # 确认执行期间包内非 Go 文件和子进程夹具目录未变化后再写入通过缓存。
            _, after_key = _shard_cache_key(module_path, pkg_rel_path, binary_path, pkg_cwd, timeout)
            if after_key == cache_key:
                try:
                    cache_dir.mkdir(parents=True, exist_ok=True)
                    tmp_cache = cache_dir / f".{cache_key}.{os.getpid()}.tmp"
                    tmp_cache.write_text(json.dumps({
                        "key": cache_key,
                        "passed": True,
                        "pkg": pkg_rel_path,
                        "tests": len(tests),
                        "written_at": time.time(),
                    }, sort_keys=True))
                    os.replace(tmp_cache, cache_dir / f"{cache_key}.json")
                    _prune_shard_cache(cache_dir, f"{cache_key}.json")
                except OSError as exc:
                    LOG.debug("shard cache write skipped for %s: %s", pkg_rel_path, exc)

    total_seconds = round(time.monotonic() - started, 2)
    if failed == 0:
        print(f"ok  \t{pkg_rel_path} (sharded x{len(buckets)}, {len(tests)} tests)\t{total_seconds}s", flush=True)
    return failed


def main():
    if len(sys.argv) not in (6, 7):
        raise SystemExit("用法：run_go_sharded_pkg.py <module_dir> <pkg_rel_path> <shards> <parallel_per_shard> <timeout> [compile_parallel]")
    module_dir, pkg_rel_path, shards_raw, parallel_raw, timeout = sys.argv[1:6]
    compile_parallel = None
    try:
        shards = int(shards_raw)
        parallel_per_shard = int(parallel_raw)
        if len(sys.argv) == 7:
            compile_parallel = int(sys.argv[6])
    except ValueError as error:
        raise SystemExit(f"shards、parallel_per_shard 和 compile_parallel 必须是正整数：{error}") from error
    if shards < 1 or parallel_per_shard < 1 or (compile_parallel is not None and compile_parallel < 1):
        raise SystemExit("shards、parallel_per_shard 和 compile_parallel 必须 >= 1")
    return run_sharded(module_dir, pkg_rel_path, shards, parallel_per_shard, timeout, compile_parallel=compile_parallel)


if __name__ == "__main__":
    raise SystemExit(main())
