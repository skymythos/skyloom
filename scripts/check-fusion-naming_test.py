#!/usr/bin/env python3
"""验证本地 fork 保留精确上游身份，错误身份和未登记模块仍阻断。"""

from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


CHECK = Path(__file__).with_name("check-fusion-naming.py")
SDK_MODULES = {
    "examples/feishu-temporal-showcase/temporal/go.mod": "example.com/fusion-temporal-showcase",
    "third_party/acp-go-sdk/go.mod": "github.com/coder/acp-go-sdk",
    "third_party/acp-go-sdk/cmd/generate/go.mod": "github.com/coder/acp-go-sdk/cmd/generate",
}


class FusionNamingTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        subprocess.run(["git", "init", "-q", str(self.root)], check=True, capture_output=True)
        self.write("scripts/check-fusion-naming.py", CHECK.read_text())
        for name, module in SDK_MODULES.items():
            self.write(name, f"module {module}\n")

    def write(self, name, contents):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(contents)

    def check(self, invalid=None):
        result = subprocess.run([sys.executable, str(self.root / "scripts" / CHECK.name)],
                                capture_output=True, text=True)
        if invalid:
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn(f"Go module 与目录不一致：{invalid}", result.stderr)
        else:
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_exact_upstream_modules_pass(self):
        self.check()

    def test_incorrect_vendor_module_identity_fails(self):
        for name, module in SDK_MODULES.items():
            with self.subTest(module=name):
                self.write(name, "module example.test/wrong\n")
                self.check(name)
                self.write(name, f"module {module}\n")
                self.check()

    def test_additional_modules_are_not_exempt(self):
        name = "third_party/acp-go-sdk/extra/go.mod"
        self.write(name, "module github.com/coder/acp-go-sdk/extra\n")
        self.check(name)


if __name__ == "__main__":
    unittest.main()
