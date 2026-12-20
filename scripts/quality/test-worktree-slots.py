"""验证跨 worktree 重型槽位计数、SIGKILL 后内核自动释放与 workers.py 动态缩放。"""

import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest

SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))
import workers  # noqa: E402
import worktree_slots  # noqa: E402


class WorktreeSlotsTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="fusion-slots-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve() / "repo"
        self.root.mkdir(parents=True)
        for args in (
            ["init", "--quiet"],
            ["config", "user.name", "Slot Test"],
            ["config", "user.email", "slot@example.invalid"],
        ):
            subprocess.run(["git", *args], cwd=self.root, check=True, capture_output=True)
        (self.root / "README.md").write_text("slots\n")
        subprocess.run(["git", "add", "."], cwd=self.root, check=True, capture_output=True)
        subprocess.run(["git", "commit", "--quiet", "-m", "init"], cwd=self.root, check=True, capture_output=True)
        self.wt = Path(self.temp.name).resolve() / "wt2"
        subprocess.run(["git", "worktree", "add", "--quiet", "--detach", str(self.wt)], cwd=self.root, check=True, capture_output=True)

    def _spawn_holder(self, cwd, ready_file):
        code = (
            f"import sys, time; from pathlib import Path; sys.path.insert(0, {str(SCRIPTS)!r}); "
            f"import worktree_slots; "
            f"slot = worktree_slots.HeavySlot({str(cwd)!r}).__enter__(); "
            f"Path({str(ready_file)!r}).write_text(str(slot.slot_index)); "
            f"time.sleep(30)"
        )
        return subprocess.Popen([sys.executable, "-c", code], cwd=cwd)

    def _wait_ready(self, path, timeout=5.0):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if path.is_file() and path.read_text().strip():
                return int(path.read_text().strip())
            time.sleep(0.05)
        self.fail(f"holder did not acquire slot within {timeout}s")

    def test_cross_worktree_counting_and_sigkill_auto_release(self):
        self.assertEqual(worktree_slots.common_git_dir(self.root), worktree_slots.common_git_dir(self.wt))
        self.assertEqual(worktree_slots.active_slots(self.root), 1)

        ready1 = Path(self.temp.name) / "ready1"
        ready1b = Path(self.temp.name) / "ready1b"
        ready2 = Path(self.temp.name) / "ready2"
        p1 = self._spawn_holder(self.root, ready1)
        p1b = self._spawn_holder(self.root, ready1b)
        p2 = self._spawn_holder(self.wt, ready2)
        try:
            idx1 = self._wait_ready(ready1)
            idx1b = self._wait_ready(ready1b)
            idx2 = self._wait_ready(ready2)
            self.assertEqual(len({idx1, idx1b, idx2}), 3)
            # 同一 worktree 内的多个并发重型任务按 worktree 去重，只计 1 个；加上关联 worktree 共 2 个。
            self.assertEqual(worktree_slots.active_slots(self.root), 2)
            self.assertEqual(worktree_slots.active_slots(self.wt), 2)

            # 强制 SIGKILL 模拟进程异常崩溃，内核必须立刻释放 flock，不能残留死锁计数。
            os.kill(p1.pid, signal.SIGKILL)
            p1.wait(timeout=5)
            # p1b 仍持有主 worktree 槽位，因此活跃 worktree 数仍为 2
            self.assertEqual(worktree_slots.active_slots(self.wt), 2)

            os.kill(p1b.pid, signal.SIGKILL)
            p1b.wait(timeout=5)
            self.assertEqual(worktree_slots.active_slots(self.wt), 1)

            os.kill(p2.pid, signal.SIGKILL)
            p2.wait(timeout=5)
            self.assertEqual(worktree_slots.active_slots(self.root), 1)
        finally:
            for proc in (p1, p1b, p2):
                if proc.poll() is None:
                    proc.kill()
                    proc.wait(timeout=5)

    def test_workers_scale_down_with_active_worktrees(self):
        self.assertEqual(workers.web_workers(False, {}, cpu_count=12, mem_bytes=32 * 1024**3, active=1), 4)
        self.assertEqual(workers.web_workers(False, {}, cpu_count=12, mem_bytes=32 * 1024**3, active=2), 2)
        self.assertEqual(workers.web_workers(False, {}, cpu_count=12, mem_bytes=32 * 1024**3, active=3), 1)
        self.assertEqual(workers.go_shard_count({}, cpu_count=12, mem_bytes=32 * 1024**3, active=1), 4)
        self.assertEqual(workers.go_shard_count({}, cpu_count=12, mem_bytes=32 * 1024**3, active=2), 2)
        self.assertEqual(workers.go_shard_count({}, cpu_count=12, mem_bytes=32 * 1024**3, active=3), 2)
        self.assertEqual(workers.go_shard_gomaxprocs(shards=4, cpu_count=12, active=1), 3)
        self.assertEqual(workers.go_shard_gomaxprocs(shards=2, cpu_count=12, active=3), 2)
        # 显式 FUSION_GATE_WORKERS 覆盖优先级最高
        self.assertEqual(workers.web_workers(False, {"FUSION_GATE_WORKERS": "5"}, cpu_count=12, mem_bytes=32 * 1024**3, active=4), 5)


if __name__ == "__main__":
    unittest.main()
