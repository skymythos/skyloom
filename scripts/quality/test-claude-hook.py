"""用真实 Git worktree 验证质量 hook 选择会话目录，并保留失败门禁。"""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


SOURCE = Path(__file__).with_name("claude-hook.sh")


class ClaudeHookTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="fusion-hook-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        self.main = self.root / "main"
        self.worktree = self.root / "worktree"
        self.log = self.root / "checks.log"
        self.git("init", "--quiet", str(self.main))
        self.git("config", "user.name", "Hook Test")
        self.git("config", "user.email", "hook-test@example.invalid")
        scripts = self.main / "scripts/quality"
        scripts.mkdir(parents=True)
        shutil.copyfile(SOURCE, scripts / "claude-hook.sh")
        shutil.copyfile(SOURCE.with_name("claude-stop-check.py"), scripts / "claude-stop-check.py")
        shutil.copyfile(SOURCE.with_name("check_cache.py"), scripts / "check_cache.py")
        check = scripts / "go-check.sh"
        check.write_text(
            '#!/usr/bin/env bash\n'
            'printf "%s|%s|%s\\n" "$PWD" "$1" "${3:-}" >> "$HOOK_LOG"\n'
            'if [ "$1" = lint ]; then exit "${HOOK_LINT_EXIT:-${HOOK_CHECK_EXIT:-0}}"; fi\n'
            'exit "${HOOK_CHECK_EXIT:-0}"\n'
        )
        check.chmod(0o755)
        (self.main / "sample.go").write_text("package sample\n")
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "test fixture")
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")
        self.git("worktree", "add", "--quiet", "--detach", str(self.worktree))

    def git(self, *args):
        subprocess.run(
            ["git", *args], cwd=self.main if self.main.exists() else self.root,
            check=True, capture_output=True,
        )

    def hook(self, action, payload, failure=False, extra_env=None):
        env = os.environ.copy()
        env.update({
            "CLAUDE_PROJECT_DIR": str(self.main),
            "GIT_DIR": str(self.main / ".git"),
            "GIT_WORK_TREE": str(self.main),
            "HOOK_LOG": str(self.log),
            "HOOK_CHECK_EXIT": "1" if failure else "0",
        })
        env.update(extra_env or {})
        result = subprocess.run(
            ["bash", str(self.main / "scripts/quality/claude-hook.sh"), action],
            cwd=self.main, env=env, input=json.dumps(payload),
            capture_output=True, text=True,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        return result

    def test_stop_uses_session_worktree_despite_main_git_environment(self):
        self.hook("stop", {"cwd": str(self.worktree)})
        self.assertEqual(self.log.read_text().splitlines(), [
            f"{self.worktree}|lint|",
        ])

    def test_stop_resolves_session_subdirectory(self):
        self.hook("stop", {"cwd": str(self.worktree / "scripts")})
        self.assertEqual(self.log.read_text().splitlines()[0], f"{self.worktree}|lint|")

    def test_post_edit_does_not_interrupt_editing(self):
        self.hook("post-edit", {
            "cwd": str(self.worktree),
            "tool_input": {"file_path": str(self.worktree / "sample.go")},
        }, failure=True)
        self.assertFalse(self.log.exists())

    def test_stop_still_blocks_failed_quality_check(self):
        result = self.hook("stop", {"cwd": str(self.worktree)}, failure=True)
        self.assertEqual(json.loads(result.stdout)["decision"], "block")
        self.assertEqual(self.log.read_text().splitlines(), [
            f"{self.worktree}|lint|",
        ])
        self.assertNotIn("test：", json.loads(result.stdout)["reason"])

    def test_successful_content_is_checked_once(self):
        payload = {"cwd": str(self.worktree), "session_id": "same"}
        self.hook("stop", payload)
        self.hook("stop", payload)
        self.assertEqual(len(self.log.read_text().splitlines()), 1)

    def test_new_content_is_rechecked_even_after_stop_was_blocked(self):
        payload = {"cwd": str(self.worktree), "session_id": "repair"}
        self.hook("stop", payload, failure=True)
        (self.worktree / "sample.go").write_text("package repaired\n")
        result = self.hook("stop", dict(payload, stop_hook_active=True), failure=True)
        self.assertEqual(json.loads(result.stdout)["decision"], "block")
        self.assertEqual(len(self.log.read_text().splitlines()), 2)
        (self.worktree / "sample.go").write_text("package fixed\n")
        result = self.hook("stop", dict(payload, stop_hook_active=True))
        self.assertEqual(result.stdout, "")
        self.assertEqual(len(self.log.read_text().splitlines()), 3)

    def test_unchanged_failure_does_not_rerun_or_claim_success(self):
        payload = {"cwd": str(self.worktree)}
        self.hook("stop", payload, failure=True)
        result = self.hook("stop", dict(payload, stop_hook_active=True), failure=True)
        self.assertIn("未通过", json.loads(result.stdout)["systemMessage"])
        self.assertEqual(len(self.log.read_text().splitlines()), 1)

    def test_next_user_turn_retries_unchanged_failure(self):
        payload = {"cwd": str(self.worktree)}
        self.hook("stop", payload, failure=True)
        self.hook("stop", payload)
        self.assertEqual(len(self.log.read_text().splitlines()), 2)

    def test_sessions_and_identical_worktrees_share_cas_while_divergent_worktrees_isolate(self):
        self.hook("stop", {"cwd": str(self.worktree), "session_id": "one"})
        self.hook("stop", {"cwd": str(self.worktree), "session_id": "two"})
        # 相同源码树跨 worktree 复用共享 --git-common-dir CAS 缓存
        self.hook("stop", {"cwd": str(self.main), "session_id": "one"})
        self.assertEqual(len(self.log.read_text().splitlines()), 1)
        # 主 worktree 源码分叉后独立触发检查，且不污染关联 worktree 的缓存
        (self.main / "sample.go").write_text("package diverged\n")
        self.hook("stop", {"cwd": str(self.main), "session_id": "one"})
        self.assertEqual(len(self.log.read_text().splitlines()), 2)
        self.hook("stop", {"cwd": str(self.worktree), "session_id": "three"})
        self.assertEqual(len(self.log.read_text().splitlines()), 2)

    def test_untracked_and_non_go_test_inputs_invalidate_success(self):
        payload = {"cwd": str(self.worktree)}
        self.hook("stop", payload)
        (self.worktree / "contracts").mkdir(exist_ok=True)
        (self.worktree / "contracts/testdata.json").write_text('{"value": 1}')
        self.hook("stop", payload)
        (self.worktree / "contracts/testdata.json").write_text('{"value": 2}')
        self.hook("stop", payload)
        (self.worktree / "sample.go").unlink()
        self.hook("stop", payload)
        self.assertEqual(len(self.log.read_text().splitlines()), 4)

    def test_stop_runs_only_fast_lint(self):
        result = self.hook("stop", {"cwd": str(self.worktree)}, extra_env={"HOOK_LINT_EXIT": "1"})
        reason = json.loads(result.stdout)["reason"]
        self.assertIn("lint：退出码 1", reason)
        self.assertNotIn("test：", reason)

    def test_dependency_configuration_invalidates_success(self):
        payload = {"cwd": str(self.worktree)}
        self.hook("stop", payload)
        (self.worktree / "go.work").write_text("go 1.25.0\n")
        self.hook("stop", payload)
        self.hook("stop", payload, extra_env={"GOFLAGS": "-tags=example"})
        self.assertEqual(len(self.log.read_text().splitlines()), 3)

    def test_changes_during_check_cannot_be_cached_as_success(self):
        checker = self.worktree / "scripts/quality/go-check.sh"
        checker.write_text(checker.read_text().replace(
            'then exit',
            'then printf "package changed\\n" >> sample.go; exit',
        ))
        result = self.hook("stop", {"cwd": str(self.worktree)})
        self.assertIn("结果已失效", json.loads(result.stdout)["reason"])

    def test_missing_base_reports_unverified(self):
        self.git("update-ref", "-d", "refs/remotes/origin/main")
        result = self.hook("stop", {"cwd": str(self.worktree)})
        self.assertIn("未完成", json.loads(result.stdout)["reason"])
        result = self.hook("stop", {"cwd": str(self.worktree), "stop_hook_active": True})
        self.assertIn("未完成", json.loads(result.stdout)["systemMessage"])
        self.assertFalse(self.log.exists())

    def test_project_registers_only_lightweight_pretool_guard_and_never_disables_hooks(self):
        settings = json.loads((SOURCE.parents[2] / ".claude/settings.json").read_text())
        self.assertNotIn("_disable_hooks", settings)
        self.assertFalse(settings.get("disableAllHooks", False))
        hooks = settings.get("hooks", {})
        self.assertNotIn("Stop", hooks)
        self.assertNotIn("PostToolUse", hooks)
        pretool = hooks.get("PreToolUse", [])
        self.assertEqual(len(pretool), 1)
        self.assertEqual(pretool[0].get("matcher"), "Bash")
        commands = [item.get("command", "") for item in pretool[0].get("hooks", [])]
        self.assertTrue(any("claude-pretool-guard.py" in cmd for cmd in commands))

    def test_missing_cwd_keeps_invocation_directory(self):
        self.hook("stop", {})
        self.assertEqual(self.log.read_text().splitlines()[0], f"{self.main}|lint|")


if __name__ == "__main__":
    unittest.main()
