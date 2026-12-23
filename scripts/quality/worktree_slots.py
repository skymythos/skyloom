#!/usr/bin/env python3
"""基于 --git-common-dir 与 fcntl.flock 的跨 worktree 重型任务槽位协调器（按 worktree 去重，进程崩溃内核自动释放）。"""

from contextlib import suppress
import fcntl
import hashlib
import logging
import os
from pathlib import Path
import subprocess

LOG = logging.getLogger(__name__)

DEFAULT_MAX_SLOTS = 32


def common_git_dir(root=None):
    cwd = Path(root).resolve() if root is not None else Path.cwd()
    try:
        raw = subprocess.check_output(
            ["git", "rev-parse", "--git-common-dir"],
            cwd=cwd,
            stderr=subprocess.DEVNULL,
        )
        path = Path(os.fsdecode(raw).strip())
        if not path.is_absolute():
            path = (cwd / path).resolve()
        return path
    except (OSError, subprocess.SubprocessError):
        return None


def worktree_id(root=None):
    """返回当前 worktree 顶层目录的稳定指纹，使同一 worktree 内多个并行重型任务不会重复计为多个 worktree。"""
    cwd = Path(root).resolve() if root is not None else Path.cwd()
    try:
        raw = subprocess.check_output(
            ["git", "rev-parse", "--show-toplevel"],
            cwd=cwd,
            stderr=subprocess.DEVNULL,
        )
        top = str(Path(os.fsdecode(raw).strip()).resolve())
    except (OSError, subprocess.SubprocessError):
        top = str(cwd)
    return hashlib.sha256(top.encode("utf-8")).hexdigest()[:16]


def slots_dir(root=None):
    git_common = common_git_dir(root)
    if git_common is None:
        return None
    return git_common / "quality-slots"


def active_slots(root=None, max_slots=DEFAULT_MAX_SLOTS):
    """统计当前宿主机同一仓库下正在占用重型槽位的活跃 worktree 数（按 worktree 去重，至少返回 1）。"""
    directory = slots_dir(root)
    if directory is None or not directory.is_dir():
        return 1
    active_worktrees = set()
    for idx in range(max_slots):
        lock_path = directory / f"slot-{idx}.lock"
        if not lock_path.exists():
            continue
        try:
            fd = os.open(str(lock_path), os.O_RDWR)
        except OSError:
            continue
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
            fcntl.flock(fd, fcntl.LOCK_UN)
        except BlockingIOError:
            try:
                os.lseek(fd, 0, os.SEEK_SET)
                data = os.read(fd, 128).decode("ascii", errors="ignore")
                first_line = data.splitlines()[0].strip() if data.strip() else ""
                active_worktrees.add(first_line or f"slot-{idx}")
            except OSError:
                active_worktrees.add(f"slot-{idx}")
        except OSError as exc:
            LOG.debug("worktree slot probe failed for slot %d: %s", idx, exc)
        finally:
            os.close(fd)
    return max(1, len(active_worktrees))


class HeavySlot:
    """在重型测试/扫描期间登记当前 worktree 的活跃槽位，供 workers.py 按活跃 worktree 数动态收敛并发。"""

    def __init__(self, root=None, max_slots=DEFAULT_MAX_SLOTS):
        self.root = root
        self.max_slots = max_slots
        self._fd = None
        self.slot_index = None

    def _write_identity(self, fd):
        wt_id = worktree_id(self.root)
        try:
            os.lseek(fd, 0, os.SEEK_SET)
            os.ftruncate(fd, 0)
            os.write(fd, f"{wt_id}\n{os.getpid()}\n".encode("ascii"))
        except OSError as exc:
            LOG.debug("worktree slot identity write failed: %s", exc)

    def __enter__(self):
        directory = slots_dir(self.root)
        if directory is None:
            return self
        try:
            directory.mkdir(parents=True, exist_ok=True)
        except OSError:
            return self
        for idx in range(self.max_slots):
            lock_path = directory / f"slot-{idx}.lock"
            try:
                fd = os.open(str(lock_path), os.O_CREAT | os.O_RDWR, 0o600)
            except OSError:
                continue
            try:
                fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                self._fd = fd
                self.slot_index = idx
                self._write_identity(fd)
                return self
            except BlockingIOError:
                os.close(fd)
            except OSError:
                os.close(fd)
        # 所有非阻塞槽位已满时，在最后一个槽位阻塞排队，防止无限超卖。
        fallback = directory / f"slot-{self.max_slots - 1}.lock"
        try:
            fd = os.open(str(fallback), os.O_CREAT | os.O_RDWR, 0o600)
            fcntl.flock(fd, fcntl.LOCK_EX)
            self._fd = fd
            self.slot_index = self.max_slots - 1
            self._write_identity(fd)
        except OSError as exc:
            LOG.debug("worktree fallback slot acquire failed: %s", exc)
        return self

    def __exit__(self, exc_type, exc, tb):
        if self._fd is not None:
            with suppress(OSError):
                fcntl.flock(self._fd, fcntl.LOCK_UN)
            with suppress(OSError):
                os.close(self._fd)
            self._fd = None
        return False
