"""用小型仓库和可记录的工具验证门禁实际调度、失败传播及缓存。"""

import os
import json
import textwrap
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPTS = Path(__file__).parent
REAL_PNPM = shutil.which("pnpm")
REAL_LEFTHOOK = shutil.which("lefthook")


class LocalGatesTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls._template_temp = tempfile.TemporaryDirectory(prefix="fusion-local-gates-tpl-")
        tpl = Path(cls._template_temp.name).resolve() / "repo"
        tpl.mkdir(parents=True, exist_ok=True)
        for relative in ["scripts/quality", "bin", "components/demo/internal/example", "components/console/web", "contracts"]:
            (tpl / relative).mkdir(parents=True, exist_ok=True)
        for name in ["go-check.sh", "web-check.sh", "new-file-length.sh", "verify-heavy.sh", "check_cache.py", "workers.py", "worktree_slots.py", "run_go_sharded_pkg.py", "run_go_module_test.py", "run_web_test.py", "ratchet_budget.py", "check_formal_sync.py"]:
            shutil.copy2(SCRIPTS / name, tpl / "scripts/quality" / name)
        shutil.copy2(SCRIPTS.parent / "check-agent-skills.sh", tpl / "scripts/check-agent-skills.sh")
        for relative in ["components/demo/go.mod", "contracts/go.mod"]:
            (tpl / relative).write_text("module example.invalid/demo\n")
        (tpl / "components/demo/internal/example/input.go").write_text("package example\n")
        (tpl / "contracts/input.go").write_text("package contracts\n")
        (tpl / "components/console/web/package.json").write_text('{}')
        (tpl / ".gitignore").write_text("calls\n__pycache__/\n")
        for name in ["go", "pnpm", "golangci-lint"]:
            tool = tpl / "bin" / name
            if name == "go":
                tool.write_text(
                    '#!/bin/sh\n'
                    'BIN_DIR=$(dirname "$0")\n'
                    'ROOT_DIR=$(dirname "$BIN_DIR")\n'
                    'if [ "$1" = env ]; then printf \'{"GOBIN":"%s","GOPATH":"%s/go","GOROOT":"%s"}\\n\' "$BIN_DIR" "$ROOT_DIR" "$ROOT_DIR"; exit 0; fi\n'
                    'if [ "$1" = list ]; then printf "%s\\n" "$PWD/components/demo" "$PWD/contracts"; exit 0; fi\n'
                    'printf "%s|%s|%s\\n" "$PWD" "go" "$*" >> "$FUSION_GATE_LOG"\n'
                    'exit "${FUSION_GATE_EXIT:-0}"\n'
                )
            else:
                tool.write_text(
                    '#!/bin/sh\n'
                    'printf "%s|%s|%s\\n" "$PWD" "' + name + '" "$*" >> "$FUSION_GATE_LOG"\n'
                    'exit "${FUSION_GATE_EXIT:-0}"\n'
                )
            tool.chmod(0o755)
        for args in (["init", "--quiet"], ["config", "user.name", "Gate Test"], ["config", "user.email", "gate@example.invalid"], ["add", "."], ["commit", "--quiet", "-m", "fixture"], ["update-ref", "refs/remotes/origin/main", "HEAD"]):
            subprocess.run(["git", *args], cwd=tpl, check=True, capture_output=True)
        cls._template_repo = tpl

    @classmethod
    def tearDownClass(cls):
        cls._template_temp.cleanup()

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="fusion-local-gates-")
        self.addCleanup(self.temp.cleanup)
        self.root = (Path(self.temp.name).resolve() / "repo")
        shutil.copytree(self._template_repo, self.root, symlinks=True)
        self.env = dict(os.environ, PATH=str(self.root / "bin") + os.pathsep + os.environ["PATH"],
                        FUSION_GATE_LOG=str(self.root / "calls"), FUSION_GATE_WORKERS="2")
        self.env["GOLANGCI_LINT"] = str(self.root / "bin/golangci-lint")

    def git(self, *args):
        return subprocess.run(["git", *args], cwd=self.root, check=True, capture_output=True)

    def run_script(self, name, *args, extra=None):
        return subprocess.run(["bash", f"scripts/quality/{name}", *args], cwd=self.root, env=dict(self.env, **(extra or {})), capture_output=True, text=True)

    def calls(self):
        path = self.root / "calls"
        return path.read_text().splitlines() if path.exists() else []

    def run_push_job(self, name, extra=None):
        config = (SCRIPTS.parents[1] / "lefthook.yml").read_text()
        section = config.split(f"          - name: {name}\n", 1)[1].split("          - name:", 1)[0]
        block = textwrap.dedent(section.split("            run: |\n", 1)[1])
        return subprocess.run(["bash", "-c", block], cwd=self.root, env=dict(self.env, **(extra or {})), capture_output=True, text=True)

    @unittest.skipUnless(REAL_PNPM, "pnpm is not installed")
    def test_real_pnpm_forwards_worker_limit_to_test_script(self):
        package = self.root / "components/console/web"
        (package / "package.json").write_text(json.dumps({"scripts": {"test": "node args.cjs"}}))
        (package / "args.cjs").write_text('require("fs").writeFileSync("args.json", JSON.stringify(process.argv.slice(2)))')
        result = subprocess.run([REAL_PNPM, "--dir", str(package), "run", "test", "--maxWorkers=2"], cwd=self.root, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(json.loads((package / "args.json").read_text()), ["--maxWorkers=2"])

    def test_actual_web_fast_push_and_heavy_verify_jobs(self):
        (self.root / "components/console/web/package.json").write_text('{"private":true}')
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "committed web change")
        fast = self.run_push_job("web-check-fast")
        self.assertEqual(fast.returncode, 0, fast.stdout + fast.stderr)
        self.assertEqual(len(self.calls()), 1)
        self.assertTrue(self.calls()[0].endswith("--dir components/console/web check"))

        result = self.run_script("verify-heavy.sh", "web-verify")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(len(self.calls()), 3)
        self.assertTrue(self.calls()[1].endswith("--dir components/console/web run test --maxWorkers=2"))
        self.assertTrue(self.calls()[2].endswith("--dir components/console/web build"))
        result = self.run_script("verify-heavy.sh", "web-verify", extra={"FUSION_GATE_EXIT": "5"})
        self.assertEqual(result.returncode, 5, result.stdout + result.stderr)
        self.assertEqual(len(self.calls()), 4)
        self.assertTrue(self.calls()[-1].endswith("--dir components/console/web check"))

    def test_actual_go_fast_push_and_heavy_verify_jobs(self):
        (self.root / "components/demo/internal/example/input.go").write_text("package changed\n")
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "committed go change")
        fast = self.run_push_job("go-lint-fast")
        self.assertEqual(fast.returncode, 0, fast.stdout + fast.stderr)
        base = self.git("rev-parse", "origin/main").stdout.decode().strip()
        self.assertEqual(len(self.calls()), 1)
        self.assertTrue(self.calls()[0].endswith(f"run --allow-parallel-runners --new-from-rev={base} ./internal/example"))

        result = self.run_script("verify-heavy.sh", "go-verify")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(len(self.calls()), 3)
        self.assertTrue(self.calls()[1].endswith("test -race -trimpath -p 2 -parallel 2 -timeout 20m ./..."))
        self.assertTrue(self.calls()[2].endswith("build -trimpath -p 2 -o /dev/null ./..."))
        result = self.run_script("verify-heavy.sh", "go-verify", extra={"FUSION_GATE_EXIT": "5"})
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(len(self.calls()), 4)
        self.assertIn("|golangci-lint|", self.calls()[-1])

    def test_lint_uses_the_module_for_a_standalone_example(self):
        module = self.root / "examples/standalone"
        module.mkdir(parents=True)
        (module / "go.mod").write_text("module example.invalid/standalone\n")
        (module / "input.go").write_text("package standalone\n")
        linter = self.root / "bin/golangci-lint"
        linter.write_text('#!/bin/sh\n[ "$GOWORK" = off ] || exit 19\n')
        result = self.run_script("go-check.sh", "lint", "HEAD", "examples/standalone/input.go", extra={"GOWORK": str(self.root / "go.work")})
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_push_rejects_committed_long_new_file_without_staged_changes(self):
        path = self.root / "components/demo/long.go"
        path.write_text("// line\n" * 501)
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "long new file")
        result = self.run_push_job("new-file-length")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("501", result.stdout)
        path.write_text("package demo\n")
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "fix long file")
        result = self.run_push_job("new-file-length")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        orval = self.root / "components/console/web/src/client.schemas.ts"
        orval.parent.mkdir(parents=True, exist_ok=True)
        orval.write_text("/**\n * Generated by orval\n * Do not edit manually.\n */\n" + "export type T = string;\n" * 510)
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "add generated orval schemas")
        result = self.run_push_job("new-file-length")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_push_agent_skills_failure_blocks_and_repair_passes(self):
        invalid = self.root / ".claude/skills/invalid"
        invalid.mkdir(parents=True)
        (invalid / "SKILL.md").write_text("# Invalid skill\n")
        result = self.run_push_job("agent-skills")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        shutil.rmtree(invalid)
        result = self.run_push_job("agent-skills")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    @unittest.skipUnless(REAL_LEFTHOOK, "lefthook is not installed")
    def test_missing_quality_python_fails_before_any_push_job(self):
        source = SCRIPTS.parents[1]
        for name in ("Makefile", "lefthook.yml", "go.mod"):
            shutil.copy2(source / name, self.root / name)
        shutil.copytree(source / "tools", self.root / "tools")
        shutil.copy2(SCRIPTS / "requirements.txt", self.root / "scripts/quality")
        for command in (["make", "check-quality-gates"], [REAL_LEFTHOOK, "run", "pre-push", "--force"]):
            with self.subTest(command=command):
                result = subprocess.run(command, cwd=self.root, env=self.env, capture_output=True, text=True)
                output = result.stdout + result.stderr
                self.assertNotEqual(result.returncode, 0, output)
                self.assertIn("请运行 make quality-python", output)
                self.assertNotIn("gate-tests", output)
                self.assertEqual(self.calls(), [])

    @unittest.skipUnless(REAL_LEFTHOOK, "lefthook is not installed")
    def test_real_commit_does_not_run_quality_gates(self):
        shutil.copy2(SCRIPTS.parents[1] / "lefthook.yml", self.root / "lefthook.yml")
        # 旧安装的 pre-commit 包装脚本仍可能存在；空配置必须让它正常退出。
        hook = self.root / ".git/hooks/pre-commit"
        hook.write_text(f'#!/bin/sh\nexec "{REAL_LEFTHOOK}" run pre-commit "$@"\n')
        hook.chmod(0o755)
        (self.root / "components/demo/internal/example/input.go").write_text("package changed\n")
        self.git("add", ".")
        result = subprocess.run(["git", "commit", "--quiet", "-m", "local iteration"], cwd=self.root,
                                env=dict(self.env, FUSION_GATE_EXIT="5"), capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.calls(), [])

    def test_go_module_runs_full_tests_and_build(self):
        path = "components/demo/internal/example/input.go"
        for action, expected in [("test", "test -race -trimpath -p 2 -parallel 2 -timeout 20m ./..."), ("build", "build -trimpath -p 2 -o /dev/null ./...")]:
            result = self.run_script("go-check.sh", action, "HEAD", path)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertTrue(self.calls()[-1].endswith(expected))

    def test_shared_contracts_and_dependencies_expand_consumers(self):
        for path in ["contracts/input.go", "components/demo/go.mod", "go.work"]:
            result = self.run_script("go-check.sh", "test", "HEAD", path)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertTrue(any("/components/demo|go|test -race -trimpath -p 2 -parallel 2 -timeout 20m ./..." in line for line in self.calls()))
            self.assertTrue(any("/contracts|go|test -race -trimpath -p 2 -parallel 2 -timeout 20m ./..." in line for line in self.calls()))
        self.assertEqual(len(self.calls()), 6)

    def test_deleted_go_source_still_checks_its_module(self):
        path = self.root / "components/demo/internal/example/input.go"
        path.unlink()
        self.assertEqual(self.run_script("go-check.sh", "test", "HEAD").returncode, 0)
        self.assertTrue(self.calls()[-1].endswith("test -race -trimpath -p 2 -parallel 2 -timeout 20m ./..."))

    def test_go_failure_and_missing_base_block(self):
        result = self.run_script("go-check.sh", "test", "HEAD", "components/demo/internal/example/input.go", extra={"FUSION_GATE_EXIT": "1"})
        self.assertNotEqual(result.returncode, 0)
        self.assertNotEqual(self.run_script("go-check.sh", "test", "missing-base").returncode, 0)

    def test_web_skips_unrelated_change_and_runs_check_test_build_once(self):
        (self.root / "contracts/input.go").write_text("package changed\n")
        for action in ["check", "test", "build"]:
            self.assertEqual(self.run_script("web-check.sh", action, "HEAD").returncode, 0)
        self.assertEqual(self.calls(), [])
        (self.root / "components/console/web/package.json").write_text('{"private":true,"scripts":{"build:bundle":"vite build"}}')
        for action in ["check", "test", "build"]:
            for _ in range(2):
                result = self.run_script("web-check.sh", action, "HEAD")
                self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(self.calls()), 3)
        self.assertTrue(self.calls()[0].endswith("--dir components/console/web check"))
        self.assertTrue(self.calls()[1].endswith("--dir components/console/web run test --maxWorkers=2"))
        self.assertTrue(self.calls()[2].endswith("--dir components/console/web run build:bundle"))

    def test_web_build_runs_full_build_without_cached_web_check(self):
        (self.root / "components/console/web/package.json").write_text('{"private":true,"scripts":{"build:bundle":"vite build"}}')
        result = self.run_script("web-check.sh", "build", "HEAD")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(self.calls()), 1)
        self.assertTrue(self.calls()[0].endswith("--dir components/console/web build"))

    def test_failed_web_build_is_not_cached(self):
        (self.root / "components/console/web/package.json").write_text('{"private":true}')
        for _ in range(2):
            result = self.run_script("web-check.sh", "build", "HEAD", extra={"FUSION_GATE_EXIT": "5"})
            self.assertEqual(result.returncode, 5, result.stderr)
        self.assertEqual(len(self.calls()), 2)

    def test_adaptive_workers_bounds_and_override(self):
        sys.path.insert(0, str(SCRIPTS))
        try:
            import workers
            self.assertEqual(workers.gate_workers({}, cpu_count=18, mem_bytes=128 * 1024**3, active=1), 4)
            self.assertEqual(workers.gate_workers({}, cpu_count=12, mem_bytes=32 * 1024**3, active=1), 3)
            self.assertEqual(workers.gate_workers({}, cpu_count=8, mem_bytes=32 * 1024**3, active=1), 2)
            self.assertEqual(workers.gate_workers({}, cpu_count=18, mem_bytes=8 * 1024**3, active=1), 2)
            self.assertEqual(workers.gate_workers({"FUSION_GATE_WORKERS": "5"}, cpu_count=2, mem_bytes=4 * 1024**3, active=1), 5)
            self.assertEqual(workers.web_workers(True, {}, cpu_count=18, mem_bytes=128 * 1024**3, active=1), 4)
            self.assertEqual(workers.web_workers(False, {}, cpu_count=18, mem_bytes=128 * 1024**3, active=1), 6)
            self.assertEqual(workers.web_workers(False, {}, cpu_count=18, mem_bytes=24 * 1024**3, active=1), 4)
            self.assertEqual(workers.web_workers(False, {}, cpu_count=18, mem_bytes=8 * 1024**3, active=1), 2)
            self.assertEqual(workers.web_workers(False, {"FUSION_GATE_WORKERS": "5"}, cpu_count=2, mem_bytes=4 * 1024**3, active=1), 5)
            self.assertEqual(workers.go_pkg_workers({}, cpu_count=18, mem_bytes=128 * 1024**3, active=1), 4)
            self.assertEqual(workers.go_pkg_workers({}, cpu_count=18, mem_bytes=24 * 1024**3, active=1), 2)
            self.assertEqual(workers.go_pkg_workers({"FUSION_GATE_WORKERS": "5"}, cpu_count=2, mem_bytes=4 * 1024**3, active=1), 4)
            self.assertEqual(workers.go_shard_count({}, cpu_count=18, mem_bytes=128 * 1024**3, active=1), 6)
            self.assertEqual(workers.go_shard_count({}, cpu_count=18, mem_bytes=24 * 1024**3, active=1), 4)
            self.assertEqual(workers.go_shard_count({}, cpu_count=18, mem_bytes=8 * 1024**3, active=1), 2)
            self.assertEqual(workers.go_module_workers({}, cpu_count=18, mem_bytes=128 * 1024**3, active=1), 3)
            self.assertEqual(workers.go_module_workers({}, cpu_count=18, mem_bytes=24 * 1024**3, active=1), 2)
            self.assertEqual(workers.go_module_workers({}, cpu_count=18, mem_bytes=8 * 1024**3, active=1), 1)
            self.assertEqual(workers.deadcode_go_parallel({}, cpu_count=18, mem_bytes=128 * 1024**3, active=1), 4)
            self.assertEqual(workers.deadcode_go_parallel({}, cpu_count=18, mem_bytes=24 * 1024**3, active=1), 2)
            self.assertEqual(workers.gate_test_workers({}, cpu_count=18, mem_bytes=128 * 1024**3, active=1), 8)
            self.assertEqual(workers.gate_test_workers({}, cpu_count=12, mem_bytes=24 * 1024**3, active=1), 4)
            self.assertEqual(workers.gate_test_workers({}, cpu_count=18, mem_bytes=8 * 1024**3, active=1), 2)
            for bad in ("0", "-1", "abc"):
                with self.assertRaises(SystemExit):
                    workers.gate_workers({"FUSION_GATE_WORKERS": bad})
        finally:
            sys.path.pop(0)
        (self.root / "components/console/web/package.json").write_text('{"private":true}')
        self.assertEqual(self.run_script("go-check.sh", "test", "HEAD", "components/demo/internal/example/input.go",
                                         extra={"FUSION_GATE_WORKERS": "5"}).returncode, 0)
        self.assertTrue(self.calls()[-1].endswith("test -race -trimpath -p 4 -parallel 5 -timeout 20m ./..."))
        self.assertEqual(self.run_script("go-check.sh", "build", "HEAD", "components/demo/internal/example/input.go",
                                         extra={"FUSION_GATE_WORKERS": "5"}).returncode, 0)
        self.assertTrue(self.calls()[-1].endswith("build -trimpath -p 5 -o /dev/null ./..."))
        self.assertEqual(self.run_script("web-check.sh", "test", "HEAD", extra={"FUSION_GATE_WORKERS": "5"}).returncode, 0)
        self.assertTrue(self.calls()[-1].endswith("--dir components/console/web run test --maxWorkers=5"))

    def test_sharded_heavy_package_splits_across_processes_and_propagates_failure(self):
        pkg = self.root / "components/demo/internal/agentconversation"
        pkg.mkdir(parents=True)
        (pkg / "sample_test.go").write_text("package agentconversation\n")
        fake_go = self.root / "bin/go"
        fake_go.write_text(textwrap.dedent("""\
            #!/bin/sh
            if [ "$1" = env ]; then
              printf '{"GOBIN":"%s","GOPATH":"%s","GOROOT":"%s"}\\n' "$(dirname "$0")" "$PWD/go" "$PWD"
              exit 0
            fi
            if [ "$1" = list ]; then
              if [ "$2" = "-m" ]; then
                printf "%s\\n" "$PWD/components/demo" "$PWD/contracts"
              else
                printf "%s\\n" "$PWD/internal/agentconversation" "$PWD/internal/example"
              fi
              exit 0
            fi
            if [ "$1" = test ] && echo "$*" | grep -q -- " -c "; then
              out=""
              prev=""
              for arg in "$@"; do
                if [ "$prev" = "-o" ]; then out="$arg"; fi
                prev="$arg"
              done
              cat <<'EOF' > "$out"
            #!/bin/sh
            if [ "$1" = "-test.list" ]; then
              printf "TestOne\\nTestTwo\\nTestThree\\nTestMain\\nok\\n"
              exit 0
            fi
            printf "%s|%s\\n" "$PWD" "$*" >> "$FUSION_GATE_LOG"
            if [ -n "${SHARD_FAIL_TEST:-}" ] && echo "$*" | grep -q "$SHARD_FAIL_TEST"; then
              echo "simulated shard failure" >&2
              exit 3
            fi
            exit 0
            EOF
              chmod +x "$out"
              exit 0
            fi
            printf "%s|%s|%s\\n" "$PWD" "go" "$*" >> "$FUSION_GATE_LOG"
            exit "${FUSION_GATE_EXIT:-0}"
        """))
        fake_go.chmod(0o755)
        self.git("add", "components/demo/internal/agentconversation/sample_test.go")
        self.git("commit", "--quiet", "-m", "add heavy package fixture")

        res = self.run_script("go-check.sh", "test", "HEAD", "components/demo/internal/agentconversation/sample_test.go")
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        shard_calls = [line for line in self.calls() if "-test.run=" in line]
        self.assertEqual(len(shard_calls), 2)
        combined = "\n".join(shard_calls)
        for name in ("TestOne", "TestTwo", "TestThree"):
            self.assertIn(name, combined)
        self.assertNotIn("TestMain", combined)

        self.assertEqual(self.run_script("go-check.sh", "test", "HEAD", "components/demo/go.mod").returncode, 0)
        self.assertTrue(any(line.endswith("test -race -trimpath -p 2 -parallel 2 -timeout 20m ./internal/example") for line in self.calls()))

        # 相同测试二进制与环境再次运行分片时命中共享 shard pass cache，不再重复执行测试分片。
        before_cache_calls = len(self.calls())
        cached = subprocess.run(
            [sys.executable, "scripts/quality/run_go_sharded_pkg.py", "components/demo", "./internal/agentconversation", "2", "2", "20m"],
            cwd=self.root, env=self.env, capture_output=True, text=True,
        )
        self.assertEqual(cached.returncode, 0, cached.stdout + cached.stderr)
        self.assertIn("cached shard pass", cached.stdout)
        self.assertEqual(len(self.calls()), before_cache_calls)

        failed = subprocess.run(
            [sys.executable, "scripts/quality/run_go_sharded_pkg.py", "components/demo", "./internal/agentconversation", "2", "2", "5m"],
            cwd=self.root, env=dict(self.env, SHARD_FAIL_TEST="TestTwo"), capture_output=True, text=True,
        )
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn("simulated shard failure", failed.stderr)

    def test_heavy_package_skips_sharding_when_unrelated_package_changes(self):
        pkg = self.root / "components/demo/internal/agentconversation"
        pkg.mkdir(parents=True)
        (pkg / "sample_test.go").write_text("package agentconversation\n")
        fake_go = self.root / "bin/go"
        fake_go.write_text(textwrap.dedent("""\
            #!/bin/sh
            if [ "$1" = env ]; then
              printf '{"GOBIN":"%s","GOPATH":"%s","GOROOT":"%s"}\\n' "$(dirname "$0")" "$PWD/go" "$PWD"
              exit 0
            fi
            if [ "$1" = list ] && [ "$2" = "-f" ] && [ "$3" = "{{.ImportPath}}" ]; then
              printf "example.invalid/demo/internal/example\\n"
              exit 0
            fi
            if [ "$1" = list ] && [ "$2" = "-json" ]; then
              printf '{"ImportPath":"example.invalid/demo/internal/agentconversation","Deps":["fmt"],"TestImports":[],"XTestImports":[]}\\n'
              exit 0
            fi
            if [ "$1" = list ]; then
              printf "%s\\n" "$PWD/internal/agentconversation" "$PWD/internal/example"
              exit 0
            fi
            printf "%s|%s|%s\\n" "$PWD" "go" "$*" >> "$FUSION_GATE_LOG"
            exit 0
        """))
        fake_go.chmod(0o755)
        self.git("add", "components/demo/internal/agentconversation/sample_test.go")
        self.git("commit", "--quiet", "-m", "add unrelated heavy package")
        res = self.run_script("go-check.sh", "test", "HEAD", "components/demo/internal/example/input.go")
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        # 未受影响的 heavy package 保留走原生 go test -race -trimpath，不触发 -c 分片以复用 Go test cache。
        self.assertTrue(any(line.endswith("test -race -trimpath -p 2 -parallel 2 -timeout 20m ./...") for line in self.calls()))
        self.assertFalse(any("-test.run=" in line for line in self.calls()))

    def test_sharded_web_heavy_file_splits_and_propagates_failure(self):
        heavy = self.root / "components/console/web/src/pages/workspace-chat-page.test.tsx"
        heavy.parent.mkdir(parents=True, exist_ok=True)
        heavy.write_text("// stub heavy spec\n")
        fake_pnpm = self.root / "bin/pnpm"
        fake_pnpm.write_text(textwrap.dedent("""\
            #!/bin/sh
            case "$*" in
              *"exec vitest list"*"--json"*)
                printf '[{"name":"Suite > case (1)"},{"name":"Suite > case (2)"},{"name":"Other > case [3]"}]\\n'
                exit 0
                ;;
            esac
            printf "%s|%s\\n" "$PWD" "$*" >> "$FUSION_GATE_LOG"
            if [ -n "${WEB_SHARD_FAIL:-}" ] && echo "$*" | grep -Fq "$WEB_SHARD_FAIL"; then
              echo "simulated web shard failure" >&2
              exit 4
            fi
            exit 0
        """))
        fake_pnpm.chmod(0o755)
        self.git("add", "components/console/web/src/pages/workspace-chat-page.test.tsx")
        self.git("commit", "--quiet", "-m", "add heavy web spec")
        (self.root / "components/console/web/package.json").write_text('{"private":true}')

        failed = self.run_script("web-check.sh", "test", "HEAD", extra={"WEB_SHARD_FAIL": "case \\(2\\)"})
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn("simulated web shard failure", failed.stdout + failed.stderr)

        passed = self.run_script("web-check.sh", "test", "HEAD")
        self.assertEqual(passed.returncode, 0, passed.stdout + passed.stderr)
        reused = self.run_script("web-check.sh", "test", "HEAD")
        self.assertEqual(reused.returncode, 0, reused.stderr)
        self.assertIn("复用", reused.stdout)

        calls = self.calls()
        shard_calls = [line for line in calls if "src/pages/workspace-chat-page.test.tsx -t " in line]
        self.assertGreaterEqual(len(shard_calls), 4)
        combined = "\n".join(shard_calls)
        self.assertIn("Suite case \\(1\\)", combined)
        self.assertIn("Other case \\[3\\]", combined)
        self.assertNotIn(" > ", combined)
        self.assertTrue(any(line.endswith("--dir components/console/web run test:i18n-check") for line in calls))
        self.assertTrue(any(line.endswith("--dir components/console/web run test:ui-lint") for line in calls))
        self.assertTrue(any("--exclude src/pages/workspace-chat-page.test.tsx --maxWorkers=1" in line for line in calls))

    def test_module_agents_skip_go_and_web_checks(self):
        shutil.copy2(SCRIPTS / "changed-go-modules.sh", self.root / "scripts/quality/changed-go-modules.sh")
        (self.root / "components/agent-runner").mkdir(parents=True, exist_ok=True)
        (self.root / "components/agent-runner/go.mod").write_text("module example.invalid/runner\n")
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "add runner module")
        base = self.git("rev-parse", "HEAD").stdout.decode().strip()

        (self.root / "components/console/web/AGENTS.md").write_text("# Web module\n")
        (self.root / "components/demo/AGENTS.md").write_text("# Demo module\n")

        self.assertEqual(self.run_script("web-check.sh", "check", base).returncode, 0)
        self.assertEqual(self.run_script("go-check.sh", "test", base).returncode, 0)
        self.assertEqual(self.calls(), [])

        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "module docs only")
        changed = self.run_script("changed-go-modules.sh", base)
        self.assertEqual(changed.returncode, 0, changed.stderr)
        self.assertEqual(json.loads(changed.stdout), [])

    def test_web_check_does_not_skip_on_large_changed_file_list(self):
        base = self.git("rev-parse", "HEAD").stdout.decode().strip()
        many_dir = self.root / "components/console/web/src/generated_many"
        many_dir.mkdir(parents=True, exist_ok=True)
        for i in range(1800):
            (many_dir / f"model_with_long_name_{i:04d}.ts").write_text("export type X = number;\n")
        res = self.run_script("web-check.sh", "check", base)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertTrue(any(line.endswith("--dir components/console/web check") for line in self.calls()))

    def test_go_transitive_affected_packages_and_full_override(self):
        for rel in ("components/demo/internal/model", "components/demo/internal/helper", "components/demo/internal/bootstrap/application", "components/demo/internal/leaf"):
            (self.root / rel).mkdir(parents=True, exist_ok=True)
            (self.root / rel / "a.go").write_text("package a\n")
        fake_go = self.root / "bin/go"
        fake_go.write_text(textwrap.dedent("""\
            #!/bin/sh
            if [ "$1" = env ]; then
              printf '{"GOBIN":"%s","GOPATH":"%s","GOROOT":"%s"}\\n' "$(dirname "$0")" "$PWD/go" "$PWD"
              exit 0
            fi
            if [ "$1" = list ] && [ "$2" = "-f" ] && [ "$3" = "{{.ImportPath}}" ]; then
              printf "example.invalid/demo/internal/model\\n"
              exit 0
            fi
            if [ "$1" = list ] && [ "$2" = "-test" ]; then
              cat <<EOF
            {"Dir":"$PWD/internal/model","ImportPath":"example.invalid/demo/internal/model","Deps":[]}
            {"Dir":"$PWD/internal/helper","ImportPath":"example.invalid/demo/internal/helper","Deps":["example.invalid/demo/internal/model"]}
            {"Dir":"$PWD/internal/bootstrap/application","ImportPath":"example.invalid/demo/internal/bootstrap/application","Deps":[],"TestImports":["example.invalid/demo/internal/helper"]}
            {"Dir":"$PWD/internal/leaf","ImportPath":"example.invalid/demo/internal/leaf","Deps":[]}
            EOF
              exit 0
            fi
            if [ "$1" = list ]; then
              printf "%s\\n" "$PWD/internal/model" "$PWD/internal/helper" "$PWD/internal/bootstrap/application" "$PWD/internal/leaf"
              exit 0
            fi
            if [ "$1" = test ] && echo "$*" | grep -q -- " -c "; then
              out=""
              prev=""
              for arg in "$@"; do
                if [ "$prev" = "-o" ]; then out="$arg"; fi
                prev="$arg"
              done
              cat <<'EOF' > "$out"
            #!/bin/sh
            if [ "$1" = "-test.list" ]; then printf "TestA\\nTestB\\n"; exit 0; fi
            printf "%s|%s\\n" "$PWD" "$*" >> "$FUSION_GATE_LOG"
            exit 0
            EOF
              chmod +x "$out"
              exit 0
            fi
            printf "%s|%s|%s\\n" "$PWD" "go" "$*" >> "$FUSION_GATE_LOG"
            exit 0
        """))
        fake_go.chmod(0o755)
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "add transitive graph fixture")

        # 改 model + 同模块根目录 AGENTS.md：AGENTS.md 不破坏依赖图收敛，仍排除无关 leaf。
        res = self.run_script("go-check.sh", "test", "HEAD", "components/demo/internal/model/a.go", "components/demo/AGENTS.md")
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        calls_text = "\n".join(self.calls())
        self.assertIn("./internal/helper ./internal/model", calls_text)
        self.assertIn("-test.run=", calls_text)
        self.assertNotIn("./internal/leaf", calls_text)

        # FUSION_FULL_TEST=1 时恢复全量测试（包含 leaf）。
        (self.root / "calls").unlink()
        full_res = self.run_script("go-check.sh", "test", "HEAD", "components/demo/internal/model/a.go", extra={"FUSION_FULL_TEST": "1"})
        self.assertEqual(full_res.returncode, 0, full_res.stdout + full_res.stderr)
        self.assertIn("./internal/leaf", "\n".join(self.calls()))

    def test_web_related_mode_and_full_fallback(self):
        heavy = self.root / "components/console/web/src/pages/workspace-chat-page.test.tsx"
        page = self.root / "components/console/web/src/pages/demo-page.tsx"
        i18n = self.root / "components/console/web/src/lib/i18n/zh.ts"
        for p in (heavy, page, i18n):
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text("export {}\n")
        fake_pnpm = self.root / "bin/pnpm"
        fake_pnpm.write_text(textwrap.dedent("""\
            #!/bin/sh
            case "$*" in
              *"vitest list --filesOnly --json"*)
                printf '%s\\n' "${FAKE_RELATED_JSON:-[]}"
                exit 0
                ;;
              *"vitest list"*"--json"*)
                printf '[{"name":"S > a"},{"name":"S > b"}]\\n'
                exit 0
                ;;
            esac
            printf "%s|%s\\n" "$PWD" "$*" >> "$FUSION_GATE_LOG"
            exit 0
        """))
        fake_pnpm.chmod(0o755)
        self.git("add", ".")
        self.git("commit", "--quiet", "-m", "add web related fixtures")
        base = self.git("rev-parse", "HEAD").stdout.decode().strip()

        # 普通页面改动且未命中 heavy spec：仅跑相关测试文件，不触发重包分片。
        page.write_text("export const x = 1;\n")
        rel_json = json.dumps([{"file": str(self.root / "components/console/web/src/pages/demo-page.test.tsx")}])
        res = self.run_script("web-check.sh", "test", base, extra={"FAKE_RELATED_JSON": rel_json, "FUSION_GATE_WORKERS": "4"})
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        calls = self.calls()
        self.assertTrue(any("vitest run --maxWorkers=4 src/pages/demo-page.test.tsx" in line for line in calls))
        self.assertFalse(any("workspace-chat-page.test.tsx -t " in line for line in calls))

        # 0 个相关测试文件：跳过 Vitest，但仍运行 i18n-check 与 ui-lint。
        (self.root / "calls").unlink()
        page.write_text("export const x = 2;\n")
        zero = self.run_script("web-check.sh", "test", base, extra={"FAKE_RELATED_JSON": "[]", "FUSION_GATE_WORKERS": "4"})
        self.assertEqual(zero.returncode, 0, zero.stdout + zero.stderr)
        calls = self.calls()
        self.assertTrue(any("run test:i18n-check" in line for line in calls))
        self.assertTrue(any("run test:ui-lint" in line for line in calls))
        self.assertFalse(any("vitest run" in line for line in calls))

        # 涉及 src/lib/i18n/ 虚拟插件：强制回退全量分片套件，且 rest_workers = max(1, 4 - 2) = 2。
        (self.root / "calls").unlink()
        i18n.write_text("export const zh = {};\n")
        full = self.run_script("web-check.sh", "test", base, extra={"FAKE_RELATED_JSON": "[]", "FUSION_GATE_WORKERS": "4"})
        self.assertEqual(full.returncode, 0, full.stdout + full.stderr)
        calls = self.calls()
        self.assertTrue(any("--exclude src/pages/workspace-chat-page.test.tsx --maxWorkers=2" in line for line in calls))
        self.assertTrue(any("workspace-chat-page.test.tsx -t " in line for line in calls))

    def test_push_ratchet_budget_blocks_growth_and_passes_after_fix(self):
        self.assertEqual(subprocess.run([sys.executable, "scripts/quality/ratchet_budget.py", "init"], cwd=self.root, capture_output=True).returncode, 0)
        self.assertEqual(self.run_push_job("ratchet-budget").returncode, 0)
        path = self.root / "components/demo/internal/example/input.go"
        path.write_text("package example\n" + "// line\n" * 505)
        self.assertNotEqual(self.run_push_job("ratchet-budget").returncode, 0)
        path.write_text("package example\n")
        self.assertEqual(self.run_push_job("ratchet-budget").returncode, 0)

    def test_push_formal_sync_blocks_orphan_model_and_passes_when_stamped(self):
        ver = self.root / "docs/verification/sample"
        (ver / "mutants").mkdir(parents=True)
        (ver / "Model.tla").write_text("---- MODULE Model ----\n====\n")
        (ver / "Model.cfg").write_text("INVARIANT TypeOK\n")
        (ver / "mutants/bad.cfg").write_text("INVARIANT Bad\n")
        self.assertNotEqual(self.run_push_job("formal-sync").returncode, 0)
        head = self.git("rev-parse", "HEAD").stdout.decode().strip()
        (ver / "README.md").write_text(f"# Sample\n- `sync_commit`: `{head}`\n")
        (ver / "manifest.json").write_text(json.dumps({
            "id": "sample",
            "sync_commit": head,
            "specs": [{"engine": "tlc", "spec": "Model.tla", "config": "Model.cfg", "mutants_dir": "mutants"}],
            "covered_paths": ["components/demo/internal/example/input.go"],
            "covered_sha256": {},
        }))
        self.assertEqual(subprocess.run([sys.executable, "scripts/quality/check_formal_sync.py", "stamp", "sample"], cwd=self.root, capture_output=True).returncode, 0)
        self.assertEqual(self.run_push_job("formal-sync").returncode, 0)


if __name__ == "__main__":
    unittest.main()
