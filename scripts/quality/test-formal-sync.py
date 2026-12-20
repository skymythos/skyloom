#!/usr/bin/env python3
"""Unit tests for scripts/quality/check_formal_sync.py."""

from __future__ import annotations

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import check_formal_sync  # noqa: E402


class FormalSyncTest(unittest.TestCase):
    def _init_fixture(self) -> tuple[tempfile.TemporaryDirectory, Path, str]:
        tmp = tempfile.TemporaryDirectory(prefix="fusion-formal-sync-")
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name) / "repo"
        (root / "src/pkg").mkdir(parents=True)
        (root / "src/pkg/core.go").write_text("package pkg\nfunc Core() int { return 1 }\n", encoding="utf-8")
        ver = root / "docs/verification/sample"
        (ver / "mutants").mkdir(parents=True)
        (ver / "Model.tla").write_text("---- MODULE Model ----\n====\n", encoding="utf-8")
        (ver / "Model.cfg").write_text("INVARIANT TypeOK\n", encoding="utf-8")
        (ver / "mutants/bad.cfg").write_text("INVARIANT FalseInv\n", encoding="utf-8")
        (ver / "Proof.lean").write_text("theorem ok : True := by trivial\n", encoding="utf-8")
        (ver / "lean_mutants").mkdir()
        (ver / "lean_mutants/bad.lean").write_text("theorem bad : False := by sorry\n", encoding="utf-8")

        for args in (
            ["init", "--quiet"],
            ["config", "user.name", "Formal Test"],
            ["config", "user.email", "formal@example.invalid"],
            ["add", "."],
            ["commit", "--quiet", "-m", "init"],
        ):
            subprocess.run(["git", *args], cwd=root, check=True, capture_output=True)
        head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()

        (ver / "README.md").write_text(f"# Sample\n\n- `sync_commit`: `{head}`\n", encoding="utf-8")
        manifest = {
            "id": "sample",
            "sync_commit": head,
            "specs": [
                {"engine": "tlc", "spec": "Model.tla", "config": "Model.cfg", "mutants_dir": "mutants"},
                {"engine": "lean4", "spec": "Proof.lean", "mutants_dir": "lean_mutants"},
            ],
            "covered_paths": ["src/pkg/core.go"],
            "covered_sha256": {},
        }
        (ver / "manifest.json").write_text(json.dumps(manifest), encoding="utf-8")
        check_formal_sync.stamp_directory(root, "sample", commit=head)
        return tmp, root, head

    def test_valid_manifest_passes(self):
        _, root, _ = self._init_fixture()
        count, errors = check_formal_sync.check_all(root)
        self.assertEqual(count, 1)
        self.assertEqual(errors, [])

    def test_covered_source_modification_blocks(self):
        _, root, _ = self._init_fixture()
        (root / "src/pkg/core.go").write_text("package pkg\nfunc Core() int { return 2 }\n", encoding="utf-8")
        _, errors = check_formal_sync.check_all(root)
        self.assertTrue(any("drifted" in e and "src/pkg/core.go" in e for e in errors), errors)

    def test_missing_covered_path_blocks(self):
        _, root, _ = self._init_fixture()
        (root / "src/pkg/core.go").unlink()
        _, errors = check_formal_sync.check_all(root)
        self.assertTrue(any("does not exist" in e for e in errors), errors)

    def test_lean_sorry_or_custom_axiom_blocks(self):
        _, root, _ = self._init_fixture()
        proof = root / "docs/verification/sample/Proof.lean"
        proof.write_text("theorem ok : False := by sorry\n", encoding="utf-8")
        _, errors = check_formal_sync.check_all(root)
        self.assertTrue(any("sorry" in e for e in errors), errors)

        proof.write_text("axiom fake : False\ntheorem ok : False := fake\n", encoding="utf-8")
        _, errors = check_formal_sync.check_all(root)
        self.assertTrue(any("axiom" in e for e in errors), errors)

    def test_missing_manifest_for_new_formal_dir_blocks(self):
        _, root, _ = self._init_fixture()
        orphan = root / "docs/verification/orphan"
        orphan.mkdir()
        (orphan / "Orphan.tla").write_text("---- MODULE Orphan ----\n====\n", encoding="utf-8")
        _, errors = check_formal_sync.check_all(root)
        self.assertTrue(any("orphan: missing manifest.json" in e for e in errors), errors)


if __name__ == "__main__":
    unittest.main()
