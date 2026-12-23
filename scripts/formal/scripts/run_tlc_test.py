#!/usr/bin/env python3
"""formal-verification Skill 的单元与真实 TLC 冒烟自测（兼容 Python 3.9）。"""

from __future__ import annotations

import json
from pathlib import Path
import sys
import tempfile
import unittest

SCRIPT_DIR = Path(__file__).resolve().parent
SKILL_ROOT = SCRIPT_DIR.parent
SMOKE_DIR = SKILL_ROOT / "examples" / "smoke"

sys.path.insert(0, str(SCRIPT_DIR))
import run_tlc  # noqa: E402


class RunTLCTest(unittest.TestCase):
    def test_parse_tlc_output_pass(self) -> None:
        sample = (
            "Model checking completed. No error has been found.\n"
            "1,353 states generated, 462 distinct states found, 0 states left on queue.\n"
            "The depth of the complete state graph search is 23.\n"
        )
        parsed = run_tlc.parse_tlc_output(sample)
        self.assertTrue(parsed["ok"])
        self.assertEqual(parsed["states"], 1353)
        self.assertEqual(parsed["distinct"], 462)
        self.assertEqual(parsed["depth"], 23)
        self.assertEqual(parsed["violation"], "")

    def test_parse_tlc_output_violation_and_trace(self) -> None:
        sample = (
            "Error: Invariant NoDoubleOwner is violated.\n"
            "State 1: <Initial predicate>\n"
            "/\\ owner = \"none\"\n"
            "/\\ active = {}\n"
            "State 2: <Acquire line 20>\n"
            "/\\ owner = \"r1\"\n"
            "/\\ active = {\"r1\"}\n"
            "6 states generated, 5 distinct states found, 1 states left on queue.\n"
        )
        parsed = run_tlc.parse_tlc_output(sample)
        self.assertFalse(parsed["ok"])
        self.assertEqual(parsed["violation"], "NoDoubleOwner")
        self.assertEqual(parsed["violation_kind"], "invariant")
        self.assertEqual(len(parsed["trace"]), 2)
        self.assertEqual(parsed["trace"][0]["step"], "1")

    def test_parse_tlc_output_marks_parse_error_not_model_violation(self) -> None:
        sample = "Error: Parsing or semantic analysis failed.\n"
        parsed = run_tlc.parse_tlc_output(sample)
        self.assertFalse(parsed["ok"])
        self.assertEqual(parsed["violation_kind"], "error")
        self.assertNotIn(parsed["violation_kind"], ("invariant", "temporal", "deadlock"))

    def test_dot_to_mermaid_renders_edges(self) -> None:
        dot = (
            'digraph DiskGraph {\n'
            '1 [label="owner = none\\nactive = {}"];\n'
            '2 [label="owner = r1\\nactive = {r1}"];\n'
            '1 -> 2 [label="Acquire"];\n'
            '}\n'
        )
        chart = run_tlc.dot_to_mermaid(dot, "LeaseLock")
        self.assertIn("stateDiagram-v2", chart)
        self.assertIn("S0 --> S1 : Acquire", chart)

    def test_real_smoke_spec_and_mutant_via_mise(self) -> None:
        with tempfile.TemporaryDirectory(prefix="fusion-formal-smoke-") as tmp:
            out_dir = Path(tmp)
            chart = out_dir / "chart.mmd"
            report = out_dir / "report.md"
            results = out_dir / "results.json"
            rc = run_tlc.main(
                [
                    str(SMOKE_DIR / "LeaseLock.tla"),
                    str(SMOKE_DIR / "LeaseLock.cfg"),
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
            self.assertGreater(data["primary"]["distinct"], 0)
            self.assertEqual(len(data["mutants"]), 1)
            self.assertTrue(data["mutants"][0]["caught"])
            self.assertEqual(data["mutants"][0]["violation"], "NoDoubleOwner")
            self.assertGreater(len(data["mutants"][0]["trace"]), 0)
            self.assertIn("stateDiagram-v2", chart.read_text(encoding="utf-8"))
            self.assertIn("NoDoubleOwner", report.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
