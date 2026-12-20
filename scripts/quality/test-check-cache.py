"""验证真实 Git 工作区中的缓存失效、失败传播、并发和 hook 分层。"""

import os
import importlib.util
import json
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

SOURCE = Path(__file__).with_name("check_cache.py")
REAL_LEFTHOOK = shutil.which("lefthook")


class CheckCacheTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls._template_temp = tempfile.TemporaryDirectory(prefix="fusion-check-cache-tpl-")
        tpl = Path(cls._template_temp.name).resolve() / "repo"
        tpl.mkdir(parents=True, exist_ok=True)
        for name, content in {
            "contracts/input.go": "package input\n", "components/console/web/src/input.ts": "export {}\n",
            "pnpm-lock.yaml": "lockfileVersion: '9'\n", "go.work": "go 1.26\n",
            "scripts/quality/check_cache.py": SOURCE.read_text(),
            "check.py": 'import os,time\nfrom pathlib import Path\np=Path("calls")\np.write_text(p.read_text()+"x" if p.exists() else "x")\ntime.sleep(float(os.getenv("GATE_SLEEP", "0")))\nraise SystemExit(int(os.getenv("GATE_EXIT", "0")))\n',
            ".gitignore": "calls\n",
        }.items():
            path = tpl / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content)
        for args in (["init", "--quiet"], ["config", "user.name", "Gate Test"], ["config", "user.email", "gate@example.invalid"], ["add", "."], ["commit", "--quiet", "-m", "fixture"]):
            subprocess.run(["git", *args], cwd=tpl, check=True, capture_output=True)
        cls._template_repo = tpl

    @classmethod
    def tearDownClass(cls):
        cls._template_temp.cleanup()

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="fusion-check-cache-")
        self.addCleanup(self.temp.cleanup)
        self.root = (Path(self.temp.name).resolve() / "repo")
        shutil.copytree(self._template_repo, self.root, symlinks=True)

    def git(self, *args):
        return subprocess.run(["git", *args], cwd=self.root, check=True, capture_output=True)

    def command(self, scope="web"):
        return [sys.executable, "scripts/quality/check_cache.py", "test", scope, "--", sys.executable, "check.py"]

    def run_check(self, scope="web", extra=None):
        return subprocess.run(self.command(scope), cwd=self.root, env=dict(os.environ, **(extra or {})), capture_output=True, text=True)

    def calls(self):
        return (self.root / "calls").read_text()

    def test_success_is_reused_even_after_commit_and_unrelated_go_edit(self):
        self.assertEqual(self.run_check().returncode, 0)
        (self.root / "components/console/web/src/input.ts").write_text("export const value = 1\n")
        self.assertEqual(self.run_check().returncode, 0)
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "same verified tree")
        (self.root / "contracts/input.go").write_text("package changed\n")
        result = self.run_check(extra={"CODEX_TOOL_CALL_ID": "another-call", "CODEX_THREAD_ID": "another-session"})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("复用", result.stdout)
        self.assertEqual(self.calls(), "xx")

    def test_failure_is_not_cached_and_keeps_exit_code(self):
        self.assertEqual(self.run_check(extra={"GATE_EXIT": "7"}).returncode, 7)
        self.assertEqual(self.run_check(extra={"GATE_EXIT": "7"}).returncode, 7)
        self.assertEqual(self.run_check().returncode, 0)
        self.assertEqual(self.calls(), "xxx")

    def test_dependencies_rules_environment_and_untracked_source_invalidate(self):
        self.run_check()
        for name in ["pnpm-lock.yaml", "scripts/quality/check_cache.py", "components/console/web/src/new.ts"]:
            path = self.root / name
            path.write_text(path.read_text() + "\n" if path.exists() else "export {}\n")
            self.assertEqual(self.run_check().returncode, 0)
        self.assertEqual(self.run_check(extra={"VITE_TEST_FLAG": "1"}).returncode, 0)
        self.assertEqual(self.calls(), "xxxxx")

    def test_go_dependency_and_testdata_changes_invalidate(self):
        self.run_check("go")
        for name in ["go.work", "contracts/testdata.json"]:
            (self.root / name).write_text("changed\n")
            self.assertEqual(self.run_check("go").returncode, 0)
        self.assertEqual(self.calls(), "xxx")

    def test_mutating_inputs_during_check_cannot_pass(self):
        checker = self.root / "check.py"
        checker.write_text(checker.read_text().replace('raise SystemExit', 'Path("components/console/web/src/input.ts").write_text(str(time.time()))\nraise SystemExit'))
        result = self.run_check()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("已失效", result.stderr)
        self.assertNotEqual(self.run_check().returncode, 0)
        self.assertEqual(self.calls(), "xx")

    def test_parallel_checks_execute_once(self):
        env = dict(os.environ, GATE_SLEEP="0.2")
        first = subprocess.Popen(self.command(), cwd=self.root, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        second = subprocess.Popen(self.command(), cwd=self.root, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        self.assertEqual(first.communicate(timeout=20)[1], b"")
        self.assertEqual(second.communicate(timeout=20)[1], b"")
        self.assertEqual(first.returncode, 0)
        self.assertEqual(second.returncode, 0)
        self.assertEqual(self.calls(), "x")

    def test_corrupt_cache_is_a_miss(self):
        self.run_check()
        for content in ["invalid", "[]"]:
            for state in (self.root / ".git/quality-cache").glob("*/passed.json"):
                state.write_text(content)
            self.assertEqual(self.run_check().returncode, 0)
        self.assertEqual(self.calls(), "xxx")

    def test_success_is_summarized_and_complete_log_is_preserved(self):
        checker = self.root / "check.py"
        checker.write_text(checker.read_text().replace('raise SystemExit', 'print("detail-" * 10000)\nraise SystemExit'))
        result = self.run_check()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertLess(len(result.stdout), 1200)
        state = next((self.root / ".git/quality-cache").glob("*/passed.json"))
        log = state.with_name("output.log")
        self.assertEqual(log.read_text(), "detail-" * 10000 + "\n")
        self.assertEqual(json.loads(state.read_text())["output_bytes"], log.stat().st_size)
        self.assertIn(str(log.resolve()), result.stdout)
        log.unlink()
        self.assertEqual(self.run_check().returncode, 0)
        self.assertEqual(self.calls(), "xx", "missing evidence must not be reused")

    def test_failure_excerpt_keeps_full_log_and_exit_code(self):
        checker = self.root / "check.py"
        checker.write_text(checker.read_text().replace('raise SystemExit', 'print("FIRST\\n" + "detail-" * 10000 + "\\nLAST")\nraise SystemExit'))
        result = self.run_check(extra={"GATE_EXIT": "7"})
        self.assertEqual(result.returncode, 7)
        self.assertIn("FIRST", result.stdout)
        self.assertIn("LAST", result.stdout)
        self.assertLess(len(result.stdout), 7500)
        log = next((self.root / ".git/quality-cache").glob("*/output.log"))
        self.assertGreater(log.stat().st_size, 70000)
        self.assertFalse(log.with_name("passed.json").exists())

    def test_miss_explains_input_group_without_exposing_values(self):
        self.run_check()
        result = self.run_check(extra={"PRIVATE_TEST_OPTION": "fixture-secret-must-not-print"})
        self.assertEqual(result.returncode, 0)
        self.assertIn("environment", result.stdout)
        self.assertNotIn("fixture-secret-must-not-print", result.stdout)
        state = next((self.root / ".git/quality-cache").glob("*/passed.json"))
        self.assertNotIn("fixture-secret-must-not-print", state.read_text())

    @unittest.skipUnless(REAL_LEFTHOOK, "lefthook is not installed")
    def test_manual_git_hook_then_real_push_reuses_and_still_blocks_failure(self):
        remote = self.root.parent / (self.root.name + "-remote.git")
        self.addCleanup(lambda: shutil.rmtree(remote, ignore_errors=True))
        self.git("init", "--bare", "--quiet", str(remote))
        self.git("remote", "add", "origin", str(remote))
        (self.root / "lefthook.yml").write_text("pre-push:\n  jobs:\n    - name: cache-proof\n      run: " + shlex.join(self.command()) + "\n")
        self.git("add", "lefthook.yml")
        self.git("commit", "--quiet", "-m", "install fixture gate")
        self.git("branch", "-M", "main")
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")
        self.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
        self.git("checkout", "-b", "feature/cache-proof")
        installed = subprocess.run([REAL_LEFTHOOK, "install"], cwd=self.root, capture_output=True)
        self.assertEqual(installed.returncode, 0, installed.stderr)
        source = self.root / "components/console/web/src/input.ts"
        source.write_text("export const verified = true\n")
        self.git("hook", "run", "pre-push", "--", "--force")
        self.assertEqual(self.calls(), "x", "dirty-only worktree must still be checked")
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "commit already verified contents")
        pushed = self.git("push", "origin", "HEAD:main")
        self.assertEqual(self.calls(), "x")
        self.assertIn("复用", pushed.stdout.decode() + pushed.stderr.decode())
        source.write_text("export const changed = true\n")
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "changed source")
        self.git("push", "origin", "HEAD:main")
        self.assertEqual(self.calls(), "xx")
        source.write_text("export const changed = false\n")
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "failed gate must block this commit")
        failed_env = dict(os.environ, GATE_EXIT="7")
        for command in (["git", "hook", "run", "pre-push", "--", "--force"], ["git", "push", "origin", "HEAD:main"]):
            result = subprocess.run(command, cwd=self.root, env=failed_env, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.calls(), "xxxx", "failed checks must run again and block push")
        remote_head = self.git("ls-remote", "origin", "refs/heads/main").stdout.split()[0]
        self.assertNotEqual(remote_head, self.git("rev-parse", "HEAD").stdout.strip())

    def workflow(self):
        spec = importlib.util.spec_from_file_location("workflow", SOURCE.with_name("integration-workflow.py"))
        workflow = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(workflow)
        workflow.ROOT = self.root
        return workflow

    def test_workflow_snapshot_tracks_untracked_contents_modes_and_links(self):
        workflow = self.workflow()
        before = workflow.snapshot()
        source = self.root / "untracked.txt"
        source.write_text("one")
        added = workflow.snapshot()
        self.assertNotEqual(before, added)
        source.write_text("two")
        changed = workflow.snapshot()
        self.assertNotEqual(added, changed)
        source.chmod(0o755)
        self.assertNotEqual(changed, workflow.snapshot())
        source.unlink()
        self.assertEqual(before, workflow.snapshot())
        source.symlink_to("missing-one")
        linked = workflow.snapshot()
        source.unlink()
        source.symlink_to("missing-two")
        self.assertNotEqual(linked, workflow.snapshot())

    def test_regression_keeps_all_commands_and_reuses_only_pure_checks(self):
        workflow = self.workflow()
        steps = workflow.steps("regression", "base", self.root)
        expected = [("dependencies", ["pnpm", "install", "--frozen-lockfile"]), ("check", ["make", "check"]),
                    ("test", ["make", "test"]), ("postgres", ["make", "test-postgres"]), ("build", ["make", "build"])]
        self.assertEqual(len(steps), len(expected))
        for (name, command, cwd), (expected_name, leaf) in zip(steps, expected):
            self.assertEqual(name, expected_name)
            self.assertEqual(cwd, self.root)
            self.assertEqual(command[command.index("--") + 1:] if "--" in command else command, leaf)
        self.assertEqual(steps[0][1], expected[0][1])
        self.assertEqual(steps[3][1], expected[3][1])
        self.assertEqual(steps[4][1], expected[4][1])
        tools = self.root / "bin"
        tools.mkdir()
        (tools / "make").write_text('#!/bin/sh\nprintf x >> calls\n')
        (tools / "make").chmod(0o755)
        output = self.root / ".git/workflow-logs"
        output.mkdir()
        with mock.patch.dict(os.environ, PATH=str(tools) + os.pathsep + os.environ["PATH"]):
            for _ in range(2):
                result = workflow.execute("check", steps[1][1], self.root, output)
                self.assertEqual(result["status"], "PASS", Path(result["log"]).read_text())
        self.assertEqual(self.calls(), "x")
        # make build 生成交付产物；源码未变也可能需要恢复被删除的产物。
        with mock.patch.dict(os.environ, PATH=str(tools) + os.pathsep + os.environ["PATH"]):
            for _ in range(2):
                result = workflow.execute("build", steps[4][1], self.root, output)
                self.assertEqual(result["status"], "PASS")
        self.assertEqual(self.calls(), "xxx")

    def test_workflow_relative_output_stays_relative_to_callers_directory(self):
        workflow = self.workflow()
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")
        caller = self.root / ".git/caller"
        caller.mkdir()
        previous = Path.cwd()
        try:
            os.chdir(caller)
            with mock.patch.object(sys, "argv", ["workflow", "e2e", "--output", "report"]), \
                 mock.patch.object(workflow, "prerequisites", return_value="fixture blocked"):
                self.assertEqual(workflow.main(), 1)
            self.assertEqual(Path.cwd(), caller)
            report = json.loads((caller / "report/report.json").read_text())
            self.assertEqual(report["results"][0]["status"], "BLOCKED")
        finally:
            os.chdir(previous)

    def test_tool_update_and_environment_change_invalidate(self):
        tools = self.root / "bin"
        tools.mkdir()
        node = tools / "node"
        node.write_text("#!/bin/sh\nexit 0\n")
        node.chmod(0o755)
        env = {"PATH": str(tools) + os.pathsep + os.environ["PATH"]}
        self.run_check(extra=env)
        node.write_text("#!/bin/sh\n# new version\nexit 0\n")
        self.run_check(extra=env)
        self.run_check(extra=dict(env, UNKNOWN_TEST_OPTION="changed"))
        self.assertEqual(self.calls(), "xxx")

    def test_file_deletion_and_permission_change_invalidate(self):
        self.run_check()
        source = self.root / "components/console/web/src/input.ts"
        source.chmod(0o755)
        self.run_check()
        source.unlink()
        self.run_check()
        self.assertEqual(self.calls(), "xxx")

    def test_deadcode_binary_update_invalidates_repo_cache(self):
        tools = self.root / "bin"
        tools.mkdir()
        binary = tools / "deadcode"
        binary.write_text("#!/bin/sh\nexit 0\n")
        binary.chmod(0o755)
        extra = {"PATH": str(tools) + os.pathsep + os.environ["PATH"]}
        self.assertEqual(self.run_check("repo", extra).returncode, 0)
        self.assertEqual(self.run_check("repo", extra).returncode, 0)
        binary.write_text("#!/bin/sh\n# changed deadcode build\nexit 0\n")
        self.assertEqual(self.run_check("repo", extra).returncode, 0)
        self.assertEqual(self.calls(), "xx")

    def test_filtered_lint_tracks_baseline_tree_but_not_empty_commits(self):
        script = self.root / "scripts/quality/go-check.sh"
        script.write_text('#!/bin/sh\nprintf x >> calls\n')
        script.chmod(0o755)
        command = [sys.executable, "scripts/quality/check_cache.py", "lint", "go", "--", str(script.relative_to(self.root)), "lint", "HEAD"]
        def check():
            result = subprocess.run(command, cwd=self.root, capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
        check()
        (self.root / "docs").mkdir()
        (self.root / "docs/note.md").write_text("new baseline tree")
        self.git("add", "docs")
        self.git("commit", "--quiet", "-m", "change docs baseline")
        check()
        self.assertEqual(self.calls(), "x")
        (self.root / "contracts/input.go").write_text("package go_base_changed\n")
        self.git("add", "contracts/input.go")
        self.git("commit", "--quiet", "-m", "change go baseline")
        check()
        self.git("commit", "--quiet", "--allow-empty", "-m", "same tree")
        check()
        self.assertEqual(self.calls(), "xx")

    def test_manual_quick_workflow_does_not_run_full_race_tests(self):
        spec = importlib.util.spec_from_file_location("workflow", SOURCE.with_name("integration-workflow.py"))
        workflow = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(workflow)
        names = [name for name, command, root in workflow.steps("quick", "base", self.root)]
        self.assertNotIn("race", names)
        self.assertIn("lint", names)
        regression = [name for name, command, root in workflow.steps("regression", "base", self.root)]
        self.assertIn("test", regression)
        self.assertIn("build", regression)

    def test_hooks_stay_fast_and_heavy_checks_live_in_verify_and_nightly(self):
        config = (SOURCE.parents[2] / "lefthook.yml").read_text()
        self.assertIn("no_tty: true", config)
        self.assertIn("output:\n  - summary\n  - failure\n  - execution", config)
        self.assertNotIn("\npre-commit:", config)
        push = config.split("pre-push:", 1)[1]
        self.assertIn("fast-checks", push)
        self.assertNotIn("heavy-checks", push)
        self.assertIn('go-check.sh lint "$base"', push)
        self.assertIn('new-file-length.sh "$base"', push)
        self.assertIn('web-check.sh check "$base"', push)
        self.assertIn("scripts/check-agent-skills.sh", push)
        self.assertNotIn("{staged_files}", push)
        self.assertNotIn("--staged", push)
        self.assertNotIn("make check-quality-gates", push)
        self.assertNotIn("go-check.sh test", push)
        self.assertNotIn("go-check.sh build", push)
        self.assertNotIn("web-check.sh test", push)
        self.assertNotIn("web-check.sh build", push)
        self.assertNotIn("reachability.py", push)
        self.assertNotIn("python3 scripts/quality/web-check.sh", push)
        self.assertNotIn("mutation.sh", config)

        heavy = (SOURCE.parents[2] / "scripts/quality/verify-heavy.sh").read_text()
        self.assertIn("make check-quality-gates", heavy)
        self.assertIn("go-check.sh test", heavy)
        self.assertIn("go-check.sh build", heavy)
        self.assertIn("web-check.sh test", heavy)
        self.assertIn("web-check.sh build", heavy)
        self.assertIn("reachability.py check", heavy)

        makefile = (SOURCE.parents[2] / "Makefile").read_text()
        self.assertIn("git rev-parse --local-env-vars", makefile)
        self.assertIn("verify-heavy:", makefile)

        nightly = (SOURCE.parents[2] / ".github/workflows/nightly-quality.yml").read_text()
        self.assertIn("schedule:", nightly)
        self.assertIn("make check-quality-gates", nightly)
        self.assertIn("make check-reachability", nightly)
        self.assertIn("go test -race", nightly)
        self.assertIn("pnpm build:web", nightly)
        self.assertIn("scripts/quality/mutation.sh", nightly)

    def test_terminal_and_ide_session_variables_reuse_cache(self):
        self.assertEqual(self.run_check().returncode, 0)
        reused = self.run_check(extra={
            "TERM_SESSION_ID": "w0t1p0:123",
            "ITERM_SESSION_ID": "w0t0p0:1",
            "VSCODE_GIT_IPC_HANDLE": "/tmp/vscode-git.sock",
            "__MISE_SESSION": "random-subshell-token",
            "__MISE_DIFF": "diff-token",
            "ANTIGRAVITY_CSRF_TOKEN": "csrf-2",
            "LEFTHOOK": "1",
        })
        self.assertEqual(reused.returncode, 0)
        self.assertIn("复用", reused.stdout)
        self.assertEqual(self.calls(), "x")
        self.assertEqual(self.run_check(extra={"UNKNOWN_TEST_OPTION": "1"}).returncode, 0)
        self.assertEqual(self.calls(), "xx")

    def test_gates_and_reachability_scopes_ignore_unrelated_docs(self):
        self.assertEqual(self.run_check("gates").returncode, 0)
        (self.root / "context-kg").mkdir()
        (self.root / "context-kg/note.md").write_text("# doc\n")
        (self.root / "components/console/web/src/input.ts").write_text("export const a = 1\n")
        reused = self.run_check("gates")
        self.assertEqual(reused.returncode, 0)
        self.assertIn("复用", reused.stdout)
        (self.root / "scripts/demo.py").write_text("print(1)\n")
        self.assertEqual(self.run_check("gates").returncode, 0)
        self.assertEqual(self.calls(), "xx")

        self.assertEqual(self.run_check("reachability").returncode, 0)
        (self.root / "context-kg/note.md").write_text("# doc 2\n")
        (self.root / "docs").mkdir(exist_ok=True)
        (self.root / "docs/guide.md").write_text("# guide\n")
        reused_reach = self.run_check("reachability")
        self.assertEqual(reused_reach.returncode, 0)
        self.assertIn("复用", reused_reach.stdout)
        (self.root / "contracts/input.go").write_text("package changed\n")
        self.assertEqual(self.run_check("reachability").returncode, 0)
        self.assertEqual(self.calls(), "xxxx")

    def test_go_test_reuses_when_base_changes_only_outside_go_scope(self):
        script = self.root / "scripts/quality/go-check.sh"
        script.write_text('#!/bin/sh\nprintf x >> calls\n')
        script.chmod(0o755)
        def run_go_test(base):
            cmd = [sys.executable, "scripts/quality/check_cache.py", "go-test", "go", "--", str(script.relative_to(self.root)), "test", base]
            res = subprocess.run(cmd, cwd=self.root, capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            return res
        run_go_test("HEAD")
        (self.root / "components/console/web/src/input.ts").write_text("export const webOnly = true\n")
        self.git("add", "components/console/web/src/input.ts")
        self.git("commit", "--quiet", "-m", "web only commit")
        reused = run_go_test("HEAD")
        self.assertIn("复用", reused.stdout)
        self.assertEqual(self.calls(), "x")
        (self.root / "contracts/input.go").write_text("package go_changed\n")
        self.git("add", "contracts/input.go")
        self.git("commit", "--quiet", "-m", "go commit")
        miss = run_go_test("HEAD")
        self.assertIn("缓存未命中", miss.stdout)
        self.assertEqual(self.calls(), "xx")

    def test_is_cached_pass_and_run_web_test_normalization(self):
        spec = importlib.util.spec_from_file_location("check_cache", SOURCE)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        self.assertEqual(
            mod.normalize_command(["python3", "scripts/quality/run_web_test.py", "abc123"]),
            ["python3", "scripts/quality/run_web_test.py", "<base>"],
        )
        prev = os.getcwd()
        os.chdir(self.root)
        try:
            cmd = [sys.executable, "check.py"]
            self.assertFalse(mod.is_cached_pass("test", "web", cmd))
            self.assertEqual(self.run_check().returncode, 0)
            self.assertTrue(mod.is_cached_pass("test", "web", cmd))
            (self.root / "components/console/web/src/input.ts").write_text("export const changed = 2\n")
            self.assertFalse(mod.is_cached_pass("test", "web", cmd))
        finally:
            os.chdir(prev)

    def test_index_fingerprint_matches_slow_scan_across_mutations(self):
        spec = importlib.util.spec_from_file_location("check_cache", SOURCE)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        def assert_equal_both():
            for scope in ("repo", "go", "web"):
                self.assertEqual(
                    mod.source_fingerprint(scope, self.root),
                    mod._slow_source_fingerprint(scope, self.root),
                )
        assert_equal_both()
        target = self.root / "components/console/web/src/input.ts"
        target.write_text("export const v = 1\n")
        assert_equal_both()
        self.git("add", "components/console/web/src/input.ts")
        assert_equal_both()
        target.chmod(0o755)
        assert_equal_both()
        (self.root / "contracts/untracked.go").write_text("package extra\n")
        assert_equal_both()
        link = self.root / "contracts/sym.go"
        link.symlink_to("input.go")
        assert_equal_both()
        self.git("add", "contracts/sym.go")
        assert_equal_both()
        link.unlink()
        assert_equal_both()
        target.unlink()
        assert_equal_both()

    def test_prune_stale_cache_removes_old_hex_dirs_only(self):
        spec = importlib.util.spec_from_file_location("check_cache", SOURCE)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        cache_root = self.root / ".git/quality-cache"
        stale = cache_root / ("a" * 64)
        fresh = cache_root / ("b" * 64)
        keep = cache_root / ("c" * 64)
        helper = cache_root / "reachability-sections"
        for d in (stale, fresh, keep, helper):
            d.mkdir(parents=True, exist_ok=True)
        (stale / "passed.json").write_text("{}")
        (fresh / "passed.json").write_text("{}")
        (keep / "passed.json").write_text("{}")
        old_ts = 1_000_000_000
        os.utime(stale / "passed.json", (old_ts, old_ts))
        mod._prune_stale_cache(cache_root, keep, max_entries=64, max_age_days=14)
        self.assertFalse(stale.exists())
        self.assertTrue(fresh.exists())
        self.assertTrue(keep.exists())
        self.assertTrue(helper.exists())

    def test_if_changed_skips_unrelated_changes_runs_relevant_and_rejects_bad_base(self):
        base = self.git("rev-parse", "HEAD").stdout.decode().strip()

        def run_if_changed(scope, rev=base):
            cmd = [sys.executable, "scripts/quality/check_cache.py", "--if-changed", rev, "test", scope, "--", sys.executable, "check.py"]
            return subprocess.run(cmd, cwd=self.root, capture_output=True, text=True)

        # 无改动时跳过
        skipped = run_if_changed("reachability")
        self.assertEqual(skipped.returncode, 0, skipped.stderr)
        self.assertIn("跳过", skipped.stdout)
        self.assertFalse((self.root / "calls").exists())

        # 仅改文档或技能文件时，reachability 跳过；纯文档改动时 gates 也跳过
        (self.root / "context-kg").mkdir(exist_ok=True)
        (self.root / "context-kg/note.md").write_text("# doc\n")
        self.assertEqual(run_if_changed("reachability").returncode, 0)
        self.assertEqual(run_if_changed("gates").returncode, 0)
        self.assertFalse((self.root / "calls").exists())

        (self.root / ".agents/skills/demo").mkdir(parents=True, exist_ok=True)
        (self.root / ".agents/skills/demo/SKILL.md").write_text("---\nname: demo\n---\n")
        skipped_skill = run_if_changed("reachability")
        self.assertEqual(skipped_skill.returncode, 0, skipped_skill.stderr)
        self.assertIn("跳过", skipped_skill.stdout)
        self.assertFalse((self.root / "calls").exists())

        # 相关 Go 文件变动（含已提交与未提交）立即执行并正常缓存
        (self.root / "contracts/input.go").write_text("package changed\n")
        ran = run_if_changed("reachability")
        self.assertEqual(ran.returncode, 0, ran.stderr)
        self.assertEqual(self.calls(), "x")
        self.git("add", "contracts/input.go")
        self.git("commit", "--quiet", "-m", "go change")
        reused = run_if_changed("reachability")
        self.assertEqual(reused.returncode, 0, reused.stderr)
        self.assertIn("复用", reused.stdout)
        self.assertEqual(self.calls(), "x")

        # 无效基点不能静默跳过
        bad = run_if_changed("reachability", rev="missing-rev-base")
        self.assertNotEqual(bad.returncode, 0)

    def test_module_agents_and_ignore_do_not_invalidate_caches(self):
        spec = importlib.util.spec_from_file_location("check_cache", SOURCE)
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        ignored_paths = [
            ".ignore",
            "components/control-plane/AGENTS.md",
            "components/console/web/AGENTS.md",
            "components/agent-runner/AGENTS.md",
        ]
        for path in ignored_paths:
            for scope in ("web", "go", "gates", "reachability"):
                self.assertFalse(mod.included(path, scope), f"{path} should be excluded from {scope}")
        self.assertFalse(mod.included("docs/verification/sample/check.py", "gates"))
        self.assertTrue(mod.included("scripts/check_demo.py", "gates"))
        # Go-only / Web-only 门禁脚本域划分互不误失效
        self.assertTrue(mod.included("scripts/quality/go-check.sh", "go"))
        self.assertFalse(mod.included("scripts/quality/go-check.sh", "web"))
        self.assertTrue(mod.included("scripts/quality/web-check.sh", "web"))
        self.assertFalse(mod.included("scripts/quality/web-check.sh", "go"))

    def test_cross_worktree_cas_reuse_and_isolation(self):
        wt = Path(self.temp.name).resolve() / "wt-sibling"
        self.git("worktree", "add", "--quiet", "--detach", str(wt))
        # 构造不同 prunedAt 的 node_modules/.modules.yaml 与不同 agy-plugin-cli-* PATH，验证跨 worktree 仍 100% 命中共享 CAS。
        for target, pruned_at in ((self.root, "1700000000000"), (wt, "1799999999999")):
            nm = target / "node_modules"
            nm.mkdir(exist_ok=True)
            (nm / ".modules.yaml").write_text(f"layoutVersion: 5\nprunedAt: {pruned_at}\nstoreDir: /store\n")

        shared_calls = Path(self.temp.name).resolve() / "shared-calls"
        for target in (self.root, wt):
            (target / "check.py").write_text(
                f'from pathlib import Path\np=Path({str(shared_calls)!r})\n'
                'p.write_text(p.read_text()+"x" if p.exists() else "x")\n'
            )

        env_main = dict(os.environ, PATH="/tmp/agy-plugin-cli-aaa" + os.pathsep + os.environ["PATH"], FUSION_GATE_WORKERS="2")
        env_wt = dict(os.environ, PATH="/tmp/agy-plugin-cli-bbb" + os.pathsep + os.environ["PATH"], FUSION_GATE_WORKERS="6", GIT_DIR=str(self.root / ".git/worktrees/wt-sibling"))

        r1 = subprocess.run(self.command("web"), cwd=self.root, env=env_main, capture_output=True, text=True)
        self.assertEqual(r1.returncode, 0, r1.stderr)
        r2 = subprocess.run(self.command("web"), cwd=wt, env=env_wt, capture_output=True, text=True)
        self.assertEqual(r2.returncode, 0, r2.stderr)
        self.assertIn("复用", r2.stdout)
        self.assertEqual(shared_calls.read_text(), "x")

        # 关联 worktree 改动源码后独立 miss 且不覆盖主 worktree 的 CAS 条目
        (wt / "components/console/web/src/input.ts").write_text("export const v = 2;\n")
        r3 = subprocess.run(self.command("web"), cwd=wt, env=env_wt, capture_output=True, text=True)
        self.assertEqual(r3.returncode, 0, r3.stderr)
        self.assertEqual(shared_calls.read_text(), "xx")

        r4 = subprocess.run(self.command("web"), cwd=self.root, env=env_main, capture_output=True, text=True)
        self.assertEqual(r4.returncode, 0, r4.stderr)
        self.assertIn("复用", r4.stdout)
        self.assertEqual(shared_calls.read_text(), "xx")


if __name__ == "__main__":
    unittest.main()
