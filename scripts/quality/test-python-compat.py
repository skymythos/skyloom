"""验证 Python 兼容检查能识别常见高版本特性，并覆盖当前仓库。"""

from pathlib import Path
import sys
import subprocess
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import python_compat


ROOT = Path(__file__).resolve().parents[2]


class PythonCompatTest(unittest.TestCase):
    def messages(self, source):
        return [message for _, message in python_compat.violations(source)]

    def test_zip_strict_is_rejected(self):
        self.assertTrue(any("zip(strict=" in message for message in self.messages("zip(a, b, strict=True)\n")))

    def test_match_statement_is_rejected(self):
        messages = self.messages("match value:\n    case 1:\n        pass\n")
        self.assertTrue(any("match" in message or "无法解析" in message for message in messages))

    def test_tomllib_is_rejected(self):
        self.assertTrue(any("tomllib" in message for message in self.messages("import tomllib\n")))

    def test_pep604_requires_future_annotations(self):
        annotation = "def choose(value: int | None):\n    return value\n"
        self.assertTrue(any("PEP 604" in message for message in self.messages(annotation)))
        self.assertFalse(any("PEP 604" in message for message in self.messages("from __future__ import annotations\n" + annotation)))

    def test_portable_code_passes(self):
        source = "from typing import Optional\n\ndef choose(a, b):\n    assert len(a) == len(b)\n    return [Optional[int]] if zip(a, b) else []\n"
        self.assertEqual(self.messages(source), [])

    def test_worktree_tracks_additions_and_skips_deleted_files(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory)
            subprocess.run(["git","init","-q",str(root)],check=True)
            (root/"deleted.py").write_text("pass\n")
            subprocess.run(["git","-C",str(root),"add","deleted.py"],check=True)
            (root/"deleted.py").unlink()
            (root/"added.py").write_text("pass\n")
            self.assertEqual(python_compat.tracked_python_files(root),["added.py"])

    def test_repository_is_compatible(self):
        files = python_compat.tracked_python_files(ROOT)
        self.assertTrue(files)
        self.assertEqual(python_compat.check(ROOT, files), 0)

    def test_allowlist_entries_exist(self):
        for filename in python_compat.ALLOW_NEWER:
            self.assertTrue((ROOT / filename).is_file(), filename)


if __name__ == "__main__":
    unittest.main()
