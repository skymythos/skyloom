#!/usr/bin/env python3
"""formal-verification Skill 的 Lean 4 单元与真实冒烟自测（兼容 Python 3.9）。"""

from __future__ import annotations

import json
from pathlib import Path
import sys
import tempfile
import unittest

SCRIPT_DIR = Path(__file__).resolve().parent
SKILL_ROOT = SCRIPT_DIR.parent
SMOKE_DIR = SKILL_ROOT / "examples" / "smoke_lean"

sys.path.insert(0, str(SCRIPT_DIR))
import run_lean  # noqa: E402


class RunLeanTest(unittest.TestCase):
    def test_parse_axiom_output_detects_sorry_and_clean(self) -> None:
        sample = (
            "'ok_thm' depends on axioms: [propext, Quot.sound]\n"
            "'bad_thm' depends on axioms: [propext, sorryAx]\n"
            "'pure_thm' does not depend on any axioms\n"
        )
        axioms, errors = run_lean.parse_axiom_output(sample)
        self.assertEqual(errors, [])
        self.assertEqual(axioms["ok_thm"], ["propext", "Quot.sound"])
        self.assertIn("sorryAx", axioms["bad_thm"])
        self.assertEqual(axioms["pure_thm"], [])

    def test_build_lemmas_mermaid_flags_untrusted(self) -> None:
        src = "axiom magic : False\ntheorem bad : True := trivial\n"
        audit = {"ok": False, "forbidden_axioms": ["declared_axiom:magic", "bad:magic"]}
        chart = run_lean.build_lemmas_mermaid(src, "Demo", audit)
        self.assertIn("flowchart TD", chart)
        self.assertIn("UNTRUSTED", chart)

    def test_real_lean_smoke_and_mutants_via_mise(self) -> None:
        with tempfile.TemporaryDirectory(prefix="fusion-lean-smoke-") as tmp:
            out_dir = Path(tmp)
            chart = out_dir / "lemmas.mmd"
            report = out_dir / "report.md"
            results = out_dir / "results.json"
            rc = run_lean.main(
                [
                    str(SMOKE_DIR / "PermissionAlgebra.lean"),
                    "--mutants-dir",
                    str(SMOKE_DIR / "mutants"),
                    "--chart-out",
                    str(chart),
                    "--report-out",
                    str(report),
                    "--json-out",
                    str(results),
                ]
            )
            self.assertEqual(rc, 0)
            data = json.loads(results.read_text(encoding="utf-8"))
            self.assertTrue(data["ok"])
            self.assertEqual(len(data["primary"]["theorems"]), 4)
            self.assertEqual(data["primary"]["forbidden_axioms"], [])
            self.assertEqual(len(data["mutants"]), 2)
            for item in data["mutants"]:
                self.assertTrue(item["caught"], item)
            self.assertIn("flowchart TD", chart.read_text(encoding="utf-8"))
            self.assertIn("VERIFIED", chart.read_text(encoding="utf-8"))
            self.assertIn("PASS", report.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
