#!/usr/bin/env python3
"""按 CPU 与内存计算门禁默认并发数，并支持 FUSION_GATE_WORKERS 显式覆盖。"""

import os
from pathlib import Path
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import worktree_slots  # noqa: E402

LOW_MEMORY_BYTES = 16 * 1024**3
HIGH_MEMORY_BYTES = 32 * 1024**3


def _darwin_mem_bytes():
    try:
        out = subprocess.check_output(["sysctl", "-n", "hw.memsize"], text=True, timeout=5).strip()
        value = int(out)
        return value if value > 0 else None
    except (OSError, ValueError, subprocess.SubprocessError):
        return None


def _linux_mem_bytes():
    try:
        for line in Path("/proc/meminfo").read_text().splitlines():
            if line.startswith("MemTotal:"):
                fields = line.split()
                if len(fields) >= 2:
                    return int(fields[1]) * 1024
    except (OSError, ValueError):
        return None
    return None


def system_memory_bytes():
    if sys.platform == "darwin":
        return _darwin_mem_bytes()
    if sys.platform.startswith("linux"):
        return _linux_mem_bytes()
    return None


def _override(env=None):
    mapping = os.environ if env is None else env
    raw = mapping.get("FUSION_GATE_WORKERS", "").strip()
    if not raw:
        return None
    try:
        value = int(raw)
    except ValueError as error:
        raise SystemExit(f"FUSION_GATE_WORKERS 必须是正整数，收到：{raw!r}") from error
    if value < 1:
        raise SystemExit(f"FUSION_GATE_WORKERS 必须 >= 1，收到：{raw!r}")
    return value


def _hw(cpu_count=None, mem_bytes=None):
    cpus = cpu_count if cpu_count is not None else (os.cpu_count() or 2)
    memory = system_memory_bytes() if mem_bytes is None else mem_bytes
    return cpus, memory


def _active_worktrees(active=None):
    if active is not None:
        return max(1, int(active))
    return worktree_slots.active_slots()


def _scale_for_worktrees(base, active, floor=1):
    if active <= 1:
        return base
    return max(floor, base // active)


def gate_workers(env=None, cpu_count=None, mem_bytes=None, active=None):
    override = _override(env)
    if override is not None:
        return override

    cpus, memory = _hw(cpu_count, mem_bytes)
    if memory is not None and memory < LOW_MEMORY_BYTES:
        base = 2
    else:
        base = min(max(2, cpus // 4), 4)
    return _scale_for_worktrees(base, _active_worktrees(active), floor=1)


def web_workers(go_active=True, env=None, cpu_count=None, mem_bytes=None, active=None):
    override = _override(env)
    if override is not None:
        return override

    cpus, memory = _hw(cpu_count, mem_bytes)
    if memory is not None and memory < LOW_MEMORY_BYTES:
        base = 2
    elif go_active or (memory is not None and memory < HIGH_MEMORY_BYTES):
        base = min(max(2, cpus // 4), 4)
    else:
        base = min(max(2, cpus // 3), 6)
    return _scale_for_worktrees(base, _active_worktrees(active), floor=1)


def go_pkg_workers(env=None, cpu_count=None, mem_bytes=None, active=None):
    override = _override(env)
    if override is not None:
        return min(override, 4)

    cpus, memory = _hw(cpu_count, mem_bytes)
    if memory is None or memory < HIGH_MEMORY_BYTES:
        base = 2
    else:
        base = min(max(2, cpus // 4), 4)
    return _scale_for_worktrees(base, _active_worktrees(active), floor=1)


def go_shard_count(env=None, cpu_count=None, mem_bytes=None, active=None):
    override = _override(env)
    if override is not None:
        return override

    cpus, memory = _hw(cpu_count, mem_bytes)
    if memory is not None and memory < LOW_MEMORY_BYTES:
        base = 2
    elif memory is None or memory < HIGH_MEMORY_BYTES:
        base = min(max(2, cpus // 4), 4)
    else:
        base = min(max(4, cpus // 3), 6)
    return _scale_for_worktrees(base, _active_worktrees(active), floor=2)


def go_shard_gomaxprocs(shards=2, cpu_count=None, active=None):
    cpus, _ = _hw(cpu_count, 0)
    slots = _active_worktrees(active)
    return max(2, cpus // max(2, max(1, int(shards)) * slots))


def go_module_workers(env=None, cpu_count=None, mem_bytes=None, active=None):
    override = _override(env)
    if override is not None:
        return min(override, 3)

    cpus, memory = _hw(cpu_count, mem_bytes)
    if memory is not None and memory < LOW_MEMORY_BYTES:
        base = 1
    elif memory is None or memory < HIGH_MEMORY_BYTES:
        base = 2
    else:
        base = min(max(2, cpus // 6), 3)
    return _scale_for_worktrees(base, _active_worktrees(active), floor=1)


def deadcode_go_parallel(env=None, cpu_count=None, mem_bytes=None, active=None):
    override = _override(env)
    if override is not None:
        return max(2, override)

    cpus, memory = _hw(cpu_count, mem_bytes)
    if memory is None or memory < HIGH_MEMORY_BYTES:
        base = 2
    else:
        base = min(max(2, cpus // 4), 4)
    return _scale_for_worktrees(base, _active_worktrees(active), floor=2)


def gate_test_workers(env=None, cpu_count=None, mem_bytes=None, active=None):
    override = _override(env)
    if override is not None:
        return override

    cpus, memory = _hw(cpu_count, mem_bytes)
    if memory is not None and memory < LOW_MEMORY_BYTES:
        base = 2
    elif memory is None or memory < HIGH_MEMORY_BYTES:
        base = min(max(2, cpus // 3), 4)
    else:
        base = min(max(4, cpus // 2), 8)
    return _scale_for_worktrees(base, _active_worktrees(active), floor=2)


def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else "gate"
    dispatch = {
        "gate": gate_workers,
        "go-pkg": go_pkg_workers,
        "go-shard": go_shard_count,
        "go-module": go_module_workers,
        "deadcode": deadcode_go_parallel,
        "gate-test": gate_test_workers,
    }
    fn = dispatch.get(mode)
    if fn is None:
        raise SystemExit(f"未知的并发模式：{mode}")
    print(fn())


if __name__ == "__main__":
    main()
