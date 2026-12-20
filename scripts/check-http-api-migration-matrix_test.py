#!/usr/bin/env python3
"""用独立仓库样例验证迁移矩阵门禁的真实退出码。"""

from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


CHECK = Path(__file__).with_name("check-http-api-migration-matrix.py")
APPLICATION = "components/control-plane/internal/bootstrap/application"
TERMINAL = "GET /api/v1/workspaces/{workspaceId}/development-environments/{environmentId}/terminal/{path...}"
RETIRED = "GET /api/v1/workspaces/{workspaceId}/access"


class MigrationMatrixTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.write("scripts/check-http-api-migration-matrix.py", CHECK.read_text())
        self.write("api/openapi/http-api-migration-matrix.tsv",
                   "legacy_method\thttp_method\tpath\ttransport\nprobe\tGET\t/api/v1/probe\thttp\n")
        self.write("api/openapi/http-api-existing-route-matrix.tsv",
                   f"legacy_route\tdisposition\n{TERMINAL}\texception\n{RETIRED}\tendpoint\n")
        self.write("api/openapi/bundle/openapi.yaml", "paths:\n  /api/v1/probe:\n    get:\n")
        self.write("components/console/web/src/api/operation-map.ts", '  "probe": {\n')
        self.write("components/console/web/src/lib/http-api.ts", "export {};\n")
        self.write(f"{APPLICATION}/main.go", "package application\n")

    def write(self, name, source):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(source)

    def mount(self, pattern=TERMINAL, method="Handle", filename="routes_platform.go"):
        self.write(f"{APPLICATION}/{filename}",
                   f'package application\nfunc register() {{ mux.{method}("{pattern}", handler) }}\n')

    def check(self, expected_error=None):
        result = subprocess.run([sys.executable, str(self.root / "scripts" / CHECK.name)],
                                capture_output=True, text=True)
        if expected_error:
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn(expected_error, result.stderr)
        else:
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn("valid: 1 frozen operations", result.stdout)

    def test_helper_registration_accepts_handle_and_handle_func(self):
        for method in ("Handle", "HandleFunc"):
            with self.subTest(method=method):
                self.mount(method=method)
                self.check()

    def test_missing_test_only_and_inexact_routes_fail(self):
        self.check("declared protocol exception is not mounted")
        self.mount(filename="routes_platform_test.go")
        self.check("declared protocol exception is not mounted")
        for pattern in (TERMINAL.replace("GET ", "POST "), TERMINAL + "/extra"):
            with self.subTest(pattern=pattern):
                self.mount(pattern)
                self.check("declared protocol exception is not mounted")

    def test_comments_and_quoted_calls_are_not_mounts(self):
        fake = f'mux.Handle("{TERMINAL}", handler)'
        cases = (f"// {fake}\n", f"/* {fake} */", f"const example = `{fake}`",
                 'const example = "' + fake.replace('"', '\\"') + '"')
        for source in cases:
            with self.subTest(source=source):
                self.write(f"{APPLICATION}/routes_platform.go", "package application\n" + source)
                self.check("declared protocol exception is not mounted")

    def test_retired_routes_and_business_mutations_in_helpers_fail(self):
        self.mount()
        for pattern, expected in ((RETIRED, "retired business route remains mounted"),
                                  (RETIRED.split(" ", 1)[1], "retired business route remains mounted"),
                                  ("PATCH /api/v1/resource", "business PATCH/DELETE route remains mounted"),
                                  ("DELETE /api/v1/resource", "business PATCH/DELETE route remains mounted")):
            with self.subTest(pattern=pattern):
                self.mount(pattern, filename="routes_retired.go")
                self.check(expected)

    def test_unmounted_examples_do_not_reintroduce_retired_routes(self):
        self.mount()
        self.mount(RETIRED, filename="routes_retired_test.go")
        self.write(f"{APPLICATION}/examples.go", f'package application\n// mux.Handle("{RETIRED}", handler)\n')
        self.check()

    def test_raw_literal_and_comments_between_call_tokens(self):
        self.write(f"{APPLICATION}/routes_platform.go",
                   f"package application\nfunc register() {{ mux /* receiver */ . HandleFunc(\n`{TERMINAL}`, handler) }}\n")
        self.check()


if __name__ == "__main__":
    unittest.main()
