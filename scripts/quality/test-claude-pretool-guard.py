"""验证 Claude Code PreToolUse 守卫拦截绕过门禁及多 worktree 高风险切分支，同时放行正常命令。"""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("claude-pretool-guard.py")


class ClaudePretoolGuardTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="fusion-pretool-guard-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve() / "main"
        self.wt = Path(self.temp.name).resolve() / "wt-feature"
        self.root.mkdir(parents=True)
        for args in (
            ["init", "--quiet"],
            ["config", "user.name", "Guard Test"],
            ["config", "user.email", "guard@example.invalid"],
        ):
            subprocess.run(["git", *args], cwd=self.root, check=True, capture_output=True)
        (self.root / "README.md").write_text("hello\n")
        subprocess.run(["git", "add", "."], cwd=self.root, check=True, capture_output=True)
        subprocess.run(["git", "commit", "--quiet", "-m", "init"], cwd=self.root, check=True, capture_output=True)
        subprocess.run(["git", "branch", "other"], cwd=self.root, check=True, capture_output=True)
        subprocess.run(["git", "worktree", "add", "--quiet", "--detach", str(self.wt)], cwd=self.root, check=True, capture_output=True)

    def run_guard(self, command, cwd=None, tool_name="Bash"):
        payload = {
            "tool_name": tool_name,
            "tool_input": {"command": command},
            "cwd": str(cwd or self.root),
        }
        return subprocess.run(
            [sys.executable, str(SCRIPT)],
            input=json.dumps(payload),
            capture_output=True,
            text=True,
        )

    def test_blocks_gate_bypass_flags_and_env(self):
        blocked = [
            "git commit --no-verify -m 'skip'",
            "git commit -n -m 'skip'",
            "git commit -anm 'skip'",
            "git push --no-verify origin main",
            "LEFTHOOK=0 git push origin main",
            "HUSKY=0 git commit -m 'skip'",
            "git -c core.hooksPath=/dev/null push origin main",
            "echo ok && git push --no-verify",
            "git push --force origin main",
            "git push -f origin main",
            "git push --force-with-lease origin HEAD:main",
            "git push origin +HEAD:main",
            "git push origin +main",
            "git checkout --ignore-other-worktrees other",
        ]
        for cmd in blocked:
            with self.subTest(cmd=cmd):
                res = self.run_guard(cmd)
                self.assertEqual(res.returncode, 2, f"expected block for {cmd!r}, got stdout={res.stdout!r} stderr={res.stderr!r}")
                self.assertIn("PreToolUse Guard", res.stderr)

    def test_allows_legitimate_git_and_non_bash_commands(self):
        allowed = [
            "git status",
            "git commit -m 'explain why --no-verify is forbidden'",
            "git commit -m'-n is a message not flag'",
            "git push -n origin main",  # -n on git push means --dry-run, not --no-verify
            "git push origin HEAD:main",
            "git push --force-with-lease origin feat/safe-rebase",
            "git checkout -- README.md",
            "git checkout README.md",
            "git checkout other",  # clean primary worktree is allowed
            "git worktree add ../wt-new -b feat/new",
        ]
        for cmd in allowed:
            with self.subTest(cmd=cmd):
                res = self.run_guard(cmd)
                self.assertEqual(res.returncode, 0, f"unexpected block for {cmd!r}: {res.stderr}")

        non_bash = self.run_guard("git push --no-verify", tool_name="Read")
        self.assertEqual(non_bash.returncode, 0)

    def test_blocks_branch_switch_in_dirty_primary_worktree_with_siblings_only(self):
        (self.root / "README.md").write_text("dirty change\n")
        blocked_checkout = self.run_guard("git checkout other", cwd=self.root)
        self.assertEqual(blocked_checkout.returncode, 2)
        self.assertIn("git worktree add", blocked_checkout.stderr)

        blocked_switch = self.run_guard("git switch other", cwd=self.root)
        self.assertEqual(blocked_switch.returncode, 2)

        # 文件还原仍允许
        restore = self.run_guard("git checkout -- README.md", cwd=self.root)
        self.assertEqual(restore.returncode, 0, restore.stderr)

        # 在关联 worktree 内切分支允许
        (self.wt / "README.md").write_text("wt change\n")
        wt_switch = self.run_guard("git checkout -b wt-branch", cwd=self.wt)
        self.assertEqual(wt_switch.returncode, 0, wt_switch.stderr)


if __name__ == "__main__":
    unittest.main()
