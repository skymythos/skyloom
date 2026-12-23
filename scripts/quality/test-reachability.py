"""覆盖基线增量、扫描失败、跨平台保守合并及真实入口的门禁接线。"""

import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import reachability
from reachability_go import classify, functions
from reachability_api_routes import declarations, routes


class ReachabilityTest(unittest.TestCase):
    def test_new_issue_blocks_even_when_caller_deletion_exposes_unchanged_callee(self):
        report = {"sections": {"go": {"findings": [{"id": "callee", "blocking": True},
                                                   {"id": "candidate", "blocking": False}]}}}
        new, resolved = reachability.compare(report, {"schemaVersion": 1, "issues": ["old"]})
        self.assertEqual(new, ["callee"])
        self.assertEqual(resolved, ["old"])
        self.assertEqual(reachability.compare(report, {"schemaVersion": 1, "issues": ["callee"]})[0], [])

    def test_invalid_baseline_is_not_a_clean_result(self):
        with self.assertRaises(ValueError):
            reachability.compare({"sections": {}}, {})

    def test_go_requires_both_targets_tests_and_internal_ownership(self):
        internal = {"id": "internal", "file": "components/demo/internal/a.go"}
        public = {"id": "public", "file": "libraries/demo/a.go"}
        tested = {"id": "tested", "file": "components/demo/internal/tested.go"}
        target_only = {"id": "platform", "file": "components/demo/internal/platform.go"}
        production = {"internal": internal, "public": public, "tested": tested}
        tests = {"internal": internal, "public": public}
        results = {"linux/amd64": {"production": {**production, "platform": target_only}, "tests": tests},
                   "linux/arm64": {"production": production, "tests": tests}}
        report = {item["id"]: item for item in classify(results)}
        self.assertTrue(report["internal"]["blocking"])
        for key in ["public", "tested", "platform"]:
            self.assertFalse(report[key]["blocking"])

    def test_go_json_normalizes_positions_and_excludes_tests_and_third_party(self):
        root = Path("/repo")
        data = [{"Path": "example", "Funcs": [
            {"Name": "unused", "Position": {"File": "/repo/components/a.go", "Line": 2}},
            {"Name": "test", "Position": {"File": "components/a_test.go", "Line": 3}},
            {"Name": "vendor", "Position": {"File": "third_party/a.go", "Line": 4}},
        ]}]
        self.assertEqual(list(functions(data, root)), ["go:example:unused"])
        self.assertEqual(functions(None, root), {})

    def test_knip_report_schema_failure_is_not_no_findings(self):
        with self.assertRaises(ValueError):
            reachability.knip_items({"unexpected": []})
        with self.assertRaises(ValueError):
            reachability.knip_items([])
        report = {"issues": [{"file": "src/a.ts", "owners": [], "files": [{"name": "src/a.ts"}]}]}
        self.assertEqual(len(reachability.knip_items(report)), 1)

    def test_knip_duplicate_groups_preserve_each_declaration(self):
        report = {"issues": [{"file": "src/a.ts", "duplicates": [[{"name": "one", "line": 1}, {"name": "two", "line": 2}]]}]}
        self.assertEqual(set(reachability.knip_items(report)), {"web:duplicates:src/a.ts:one", "web:duplicates:src/a.ts:two"})
        for invalid in ([{}], [["invalid"]]):
            with self.assertRaises(ValueError):
                reachability.knip_items({"issues": [{"file": "src/a.ts", "duplicates": invalid}]})

    def test_tool_error_and_malformed_json_propagate(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for code, stdout in [(2, '{"issues":[]}'), (0, "not-json")]:
                result = subprocess.CompletedProcess([], code, stdout, "tool failed")
                with patch("reachability.subprocess.run", return_value=result):
                    with self.assertRaises((RuntimeError, ValueError)):
                        reachability.json_command(["tool"], root, root, "scan", issue_exit=True)

    def test_scan_error_preserves_other_reports_and_marks_failure(self):
        with tempfile.TemporaryDirectory() as directory:
            with patch("reachability.subprocess.check_output", return_value="revision\n"), \
                    patch("reachability.fingerprint", return_value="stable"), \
                    patch("reachability.scan_web", side_effect=RuntimeError("parse failed")), \
                    patch("reachability.scan_go", return_value={"findings": []}), \
                    patch("reachability.json_command", return_value={"findings": [], "operations": []}):
                report = reachability.collect(Path(directory), Path(directory))
            self.assertEqual(report["status"], "failed")
            self.assertIn("go", report["sections"])
            self.assertEqual(len(report["errors"]), 1)

    def test_inputs_changed_during_analysis_invalidate_the_whole_report(self):
        with tempfile.TemporaryDirectory() as directory:
            with patch("reachability.subprocess.check_output", return_value="revision\n"), \
                    patch("reachability.fingerprint", side_effect=["before", "after"]), \
                    patch("reachability.scan_web", return_value={"findings": []}), \
                    patch("reachability.scan_go", return_value={"findings": []}), \
                    patch("reachability.json_command", return_value={"findings": [], "operations": []}):
                report = reachability.collect(Path(directory), Path(directory))
            self.assertEqual(report["status"], "failed")
            self.assertIn("已失效", report["errors"][0])

    def test_go_registration_helpers_ignore_comments_and_quoted_fake_calls(self):
        source = '''// mux.Handle("GET /fake", handler)
        text := `mux.Handle("GET /also-fake", handler)`
        mux.Handle("GET /real", handler)
        handleAll(mux, []string{"/shared", "/second"}, handler)
        handleEachWrapped(mux, []string{"POST /wrapped"}, wrap, handler)
        '''
        self.assertEqual(routes(source), ["/second", "/shared", "GET /real", "POST /wrapped"])

    def test_handler_route_tables_keep_prefixes_and_method_evidence(self):
        source = '''const apiPrefix = "/api/v1/"
        // "fake": http.MethodGet
        var operations = map[string]route{
          apiPrefix + "chat/get": {http.MethodGet, h.read},
          apiPrefix + "chat/save": {http.MethodPost, h.save},
        }'''
        self.assertEqual(declarations(source), ["GET /api/v1/chat/get", "POST /api/v1/chat/save"])

    def test_local_and_ci_use_the_same_failing_check_entry(self):
        root = reachability.ROOT
        hook = (root / "lefthook.yml").read_text().split("pre-push:")[1]
        self.assertNotIn("reachability.py", hook)
        heavy = (root / "scripts/quality/verify-heavy.sh").read_text()
        self.assertIn("reachability.py check", heavy)
        for workflow_path in (".github/workflows/reachability.yml", ".github/workflows/nightly-quality.yml"):
            workflow = (root / workflow_path).read_text()
            self.assertIn("make check-reachability", workflow)
            self.assertIn("if: ${{ !cancelled() }}", workflow)
            self.assertNotIn("continue-on-error", workflow)
            self.assertNotIn("|| true", workflow)

    def _init_git_repo(self, root):
        subprocess.run(["git", "init", "--quiet"], cwd=root, check=True)
        subprocess.run(["git", "config", "user.name", "Test"], cwd=root, check=True)
        subprocess.run(["git", "config", "user.email", "t@example.invalid"], cwd=root, check=True)
        (root / "contracts").mkdir(exist_ok=True)
        (root / "contracts/a.go").write_text("package a\n")
        (root / "components/console/web/src").mkdir(parents=True, exist_ok=True)
        (root / "components/console/web/src/a.ts").write_text("export {}\n")
        (root / ".gitignore").write_text("out/\n")
        subprocess.run(["git", "add", "."], cwd=root, check=True)
        subprocess.run(["git", "commit", "--quiet", "-m", "init"], cwd=root, check=True)

    def test_section_caches_reuse_unchanged_web_or_go_domains(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            out = root / "out"
            out.mkdir()
            self._init_git_repo(root)
            calls = {"web": 0, "go": 0}

            def fake_web(r, o):
                calls["web"] += 1
                (o / "knip-production.json").write_text('{"issues":[]}')
                return {"findings": [], "version": "1"}

            def fake_go(r, o):
                calls["go"] += 1
                return {"findings": []}

            with patch("reachability.scan_web", fake_web), \
                    patch("reachability.scan_go", fake_go), \
                    patch("reachability._ORIG_SCAN_WEB", fake_web), \
                    patch("reachability._ORIG_SCAN_GO", fake_go), \
                    patch("reachability.json_command", return_value={"findings": [], "operations": []}):
                prev = Path.cwd()
                import os
                os.chdir(root)
                try:
                    r1 = reachability.collect(root, out)
                    self.assertEqual(r1["status"], "complete")
                    self.assertEqual(calls, {"web": 1, "go": 1})

                    # 纯前端改动命中 go 子域缓存
                    (root / "components/console/web/src/a.ts").write_text("export const x = 1\n")
                    (out / "knip-production.json").unlink()
                    r2 = reachability.collect(root, out)
                    self.assertEqual(r2["status"], "complete")
                    self.assertEqual(calls, {"web": 2, "go": 1})
                    self.assertTrue((out / "knip-production.json").is_file())

                    # 纯 Go 改动命中 web 子域缓存并恢复 knip-production.json
                    (root / "contracts/a.go").write_text("package b\n")
                    (out / "knip-production.json").unlink()
                    r3 = reachability.collect(root, out)
                    self.assertEqual(r3["status"], "complete")
                    self.assertEqual(calls, {"web": 2, "go": 2})
                    self.assertTrue((out / "knip-production.json").is_file())

                    # 子域缓存损坏自动重跑
                    (root / ".git/quality-cache/reachability-sections/web/cache.json").write_text("{corrupt")
                    r4 = reachability.collect(root, out)
                    self.assertEqual(r4["status"], "complete")
                    self.assertEqual(calls, {"web": 3, "go": 2})

                    # 扫描期间源码变化不写入子域缓存
                    def mutating_go(r, o):
                        calls["go"] += 1
                        (r / "contracts/a.go").write_text("package mutated\n")
                        return {"findings": []}

                    (root / "contracts/a.go").write_text("package before_mut\n")
                    with patch("reachability.scan_go", mutating_go), patch("reachability._ORIG_SCAN_GO", mutating_go):
                        r5 = reachability.collect(root, out)
                    self.assertEqual(r5["status"], "failed")
                    r6 = reachability.collect(root, out)
                    self.assertEqual(r6["status"], "complete")
                    self.assertEqual(calls["go"], 4)
                finally:
                    os.chdir(prev)

    def test_go_targets_override_scans_requested_subset_with_isolated_cache(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            out = root / "out"
            out.mkdir()
            self._init_git_repo(root)
            seen = []

            def fake_web(r, o):
                (o / "knip-production.json").write_text('{"issues":[]}')
                return {"findings": [], "version": "1"}

            def fake_go(r, o, targets=None):
                seen.append(targets)
                return {"findings": [], "targets": list(targets or ("linux/amd64", "linux/arm64"))}

            with patch("reachability.scan_web", fake_web), \
                    patch("reachability.scan_go", fake_go), \
                    patch("reachability._ORIG_SCAN_WEB", fake_web), \
                    patch("reachability._ORIG_SCAN_GO", fake_go), \
                    patch("reachability.json_command", return_value={"findings": [], "operations": []}):
                prev = Path.cwd()
                import os
                os.chdir(root)
                try:
                    r_single = reachability.collect(root, out, go_targets=("linux/amd64",))
                    self.assertEqual(r_single["status"], "complete")
                    self.assertEqual(r_single["sections"]["go"]["targets"], ["linux/amd64"])
                    # 再次单平台扫描命中专属缓存，不重复调用
                    r_single2 = reachability.collect(root, out, go_targets=("linux/amd64",))
                    self.assertEqual(r_single2["status"], "complete")
                    # 默认双平台扫描使用独立缓存，不能误复用单平台缓存
                    r_full = reachability.collect(root, out)
                    self.assertEqual(r_full["status"], "complete")
                    self.assertEqual(seen, [("linux/amd64",), None])
                finally:
                    os.chdir(prev)

        with self.assertRaises(ValueError):
            reachability.normalize_targets(["invalid-target"])

    def test_verify_heavy_uses_if_changed_and_single_target_fast_mode(self):
        heavy = (reachability.ROOT / "scripts/quality/verify-heavy.sh").read_text()
        self.assertIn('--if-changed "$base" gate-tests gates', heavy)
        self.assertIn('--if-changed "$base" reachability reachability', heavy)
        self.assertIn("reachability.py check --go-targets linux/amd64", heavy)

    def test_scan_web_blocks_test_only_zombie_prod_file_but_ignores_test_helpers(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            (root / "node_modules/knip").mkdir(parents=True)
            (root / "node_modules/knip/package.json").write_text('{"version":"6.43.0"}')
            (root / "package.json").write_text('{"devDependencies":{"knip":"6.43.0"}}')
            out = root / "out"
            out.mkdir()

            def fake_json(cmd, r, o, name, issue_exit=False):
                if name == "knip-all":
                    return {"issues": []}
                return {
                    "issues": [
                        {"file": "components/console/web/src/components/zombie.ts", "files": [{"name": ""}]},
                        {"file": "components/console/web/src/test/helper.ts", "files": [{"name": ""}]},
                    ]
                }

            with patch("reachability.json_command", side_effect=fake_json):
                result = reachability.scan_web(root, out)
            by_file = {item["file"]: item for item in result["findings"]}
            self.assertTrue(by_file["components/console/web/src/components/zombie.ts"]["blocking"])
            self.assertFalse(by_file["components/console/web/src/test/helper.ts"]["blocking"])


if __name__ == "__main__":
    unittest.main()
