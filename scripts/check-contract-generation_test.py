#!/usr/bin/env python3
"""验证生成漂移门禁拒绝缺失、过期和多余文件，并且不改写工作区。"""
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class ContractGenerationTest(unittest.TestCase):
    def test_drift_is_rejected_without_writing(self):
        with tempfile.TemporaryDirectory() as temporary:
            fixture = Path(temporary)
            for name in ("contracts/proto", "contracts/gen", "tools"):
                shutil.copytree(ROOT / name, fixture / name)
            (fixture / "scripts").mkdir()
            check = fixture / "scripts/check-contract-generation.sh"
            shutil.copy2(ROOT / "scripts/check-contract-generation.sh", check)
            for name in ("buf.yaml", "buf.gen.yaml"):
                shutil.copy2(ROOT / name, fixture / name)
            generated = fixture / "contracts/gen/go/fusion/runner/v1/runner.pb.go"
            original = generated.read_bytes()
            clean = subprocess.run([str(check)], capture_output=True, text=True)
            self.assertEqual(clean.returncode, 0, clean.stdout + clean.stderr)
            for mutation in ("stale", "missing", "extra"):
                with self.subTest(mutation=mutation):
                    generated.write_bytes(original)
                    extra = generated.with_name("unexpected.go")
                    if mutation == "stale":
                        generated.write_bytes(original + b"\n// stale generation\n")
                    elif mutation == "missing":
                        generated.unlink()
                    else:
                        extra.write_text("package runnerv1\n")
                    before = self.generated_files(fixture)
                    result = subprocess.run([str(check)], capture_output=True, text=True)
                    self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.assertIn("generated Contract code is stale", result.stderr)
                    self.assertEqual(before, self.generated_files(fixture), "check modified the workspace")
                    extra.unlink(missing_ok=True)

    @staticmethod
    def generated_files(root):
        return {str(path.relative_to(root)): path.read_bytes()
                for path in (root / "contracts/gen").rglob("*") if path.is_file()}


if __name__ == "__main__":
    unittest.main()
