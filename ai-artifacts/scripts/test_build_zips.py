#!/usr/bin/env python3
"""Verify deterministic ZIP output and shared layer safety for ai-artifacts/scripts/build-zips.py."""

from __future__ import annotations

import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("build-zips.py")
ARTIFACTS_ROOT = SCRIPT.parent.parent

GOLDEN_OFFICE_DIGESTS = {
    ("en", "skymythos-docx"): "c9828a6261cc63756d35cf0ab1bd57cdb865328879d74ec49cf4e2b46597f615",
    ("en", "skymythos-pdf"): "611d5e8e3b28418e4528b01d0e2d6405e51b582d358b6dc9c8caf23ebbf81ac5",
    ("en", "skymythos-pptx"): "9c2fcbc3e1c2cdae79da07538737bf8b1cf5ff08ab815c10e8941023c45c32e7",
    ("en", "skymythos-xlsx"): "642be778bed4b343fa2d0e6ff66619ab7735719961e02668e3547441993d601e",
    ("zh-CN", "skymythos-docx"): "618158059a2ab6903496498eef50d3e70a49108d17103176146d0c6e688ae09d",
    ("zh-CN", "skymythos-pdf"): "8f4c7f42866bad57bd311857291aeade7ea6d607a194c0909319021e0ab05bb3",
    ("zh-CN", "skymythos-pptx"): "bc7d88101ab1d1c15e4576f6080fee559c64656eaeb6a77f9eb57dd682ea47c5",
    ("zh-CN", "skymythos-xlsx"): "2a15902f1259657ace63bd169f52d49cebb81f7c169a8c92b6cc6b3c0088fd55",
}


class BuildZipsTest(unittest.TestCase):
    def test_real_office_skill_zips_match_golden_hashes(self):
        with tempfile.TemporaryDirectory(prefix="fusion-build-zips-") as tmp:
            out_dir = Path(tmp)
            build = subprocess.run(
                [sys.executable, str(SCRIPT), "--output-dir", str(out_dir)],
                cwd=ARTIFACTS_ROOT.parent,
                capture_output=True,
                text=True,
            )
            self.assertEqual(build.returncode, 0, build.stdout + build.stderr)
            check = subprocess.run(
                [sys.executable, str(SCRIPT), "--output-dir", str(out_dir), "--check"],
                cwd=ARTIFACTS_ROOT.parent,
                capture_output=True,
                text=True,
            )
            self.assertEqual(check.returncode, 0, check.stdout + check.stderr)
            for (lang, name), expected in GOLDEN_OFFICE_DIGESTS.items():
                zip_path = out_dir / lang / "skills" / "zips" / f"{name}.zip"
                self.assertTrue(zip_path.is_file(), f"missing {zip_path}")
                actual = hashlib.sha256(zip_path.read_bytes()).hexdigest()
                self.assertEqual(actual, expected, f"hash drift on {lang}/{name}")

    def _create_mini_tree(self, root: Path):
        shutil.copy2(SCRIPT, root / "scripts/build-zips.py")
        (root / "shared/office-runtime/scripts/office").mkdir(parents=True, exist_ok=True)
        (root / "shared/office-runtime/scripts/office/base.py").write_text("print('ok')\n", encoding="utf-8")
        (root / "shared/office-skills/skymythos-docx").mkdir(parents=True, exist_ok=True)
        (root / "shared/office-skills/skymythos-docx/LICENSE.txt").write_text("Apache-2.0\n", encoding="utf-8")
        skill_dir = root / "en/skills/skymythos-docx"
        skill_dir.mkdir(parents=True, exist_ok=True)
        (skill_dir / "SKILL.md").write_text("---\nname: skymythos-docx\nversion: 1.0.0\n---\n# docx\n", encoding="utf-8")
        (root / "en/skills/catalog.json").write_text(
            json.dumps({
                "language": "en",
                "versions": {"skymythos-docx": "1.0.0"},
                "archives": {"skymythos-docx": "zips/skymythos-docx.zip"},
            }),
            encoding="utf-8",
        )

    def test_rejects_duplicate_file_between_shared_and_localized(self):
        with tempfile.TemporaryDirectory(prefix="fusion-build-zips-dup-") as tmp:
            root = Path(tmp) / "ai-artifacts"
            (root / "scripts").mkdir(parents=True)
            self._create_mini_tree(root)
            (root / "en/skills/skymythos-docx/LICENSE.txt").write_text("duplicate\n", encoding="utf-8")
            res = subprocess.run(
                [sys.executable, str(root / "scripts/build-zips.py"), "--output-dir", str(Path(tmp) / "out")],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("duplicate file", res.stderr)

    def test_rejects_symlink_in_shared_layer(self):
        with tempfile.TemporaryDirectory(prefix="fusion-build-zips-sym-") as tmp:
            root = Path(tmp) / "ai-artifacts"
            (root / "scripts").mkdir(parents=True)
            self._create_mini_tree(root)
            (root / "shared/office-runtime/scripts/office/link.py").symlink_to("base.py")
            res = subprocess.run(
                [sys.executable, str(root / "scripts/build-zips.py"), "--output-dir", str(Path(tmp) / "out")],
                capture_output=True,
                text=True,
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("symbolic links are forbidden", res.stderr)


if __name__ == "__main__":
    unittest.main()
