#!/usr/bin/env python3
"""Unit tests for scripts/quality/ratchet_budget.py."""

from __future__ import annotations

from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import ratchet_budget  # noqa: E402


class RatchetBudgetTest(unittest.TestCase):
    def _setup_repo(self) -> tuple[Path, Path]:
        tmp = tempfile.TemporaryDirectory(prefix="fusion-ratchet-")
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name) / "repo"
        pkg = root / "components/demo/internal/app"
        pkg.mkdir(parents=True)
        (pkg / "giant.go").write_text(
            "package app\n" + "".join(f"// line {i}\n" for i in range(520)),
            encoding="utf-8",
        )
        (pkg / "normal.go").write_text(
            "package app\n" + "".join(f"// line {i}\n" for i in range(490)),
            encoding="utf-8",
        )
        baseline_path = root / "scripts/quality/ratchet-baseline.json"
        rc = ratchet_budget.main(["init", "--root", str(root), "--baseline", str(baseline_path)])
        self.assertEqual(rc, 0)
        return root, baseline_path

    def test_blocks_growing_legacy_file_and_new_oversized_file(self):
        root, baseline_path = self._setup_repo()
        self.assertEqual(
            ratchet_budget.main(["check", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )
        # Adding 1 line to legacy giant.go must fail
        giant = root / "components/demo/internal/app/giant.go"
        giant.write_text(giant.read_text(encoding="utf-8") + "// one extra line\n", encoding="utf-8")
        self.assertNotEqual(
            ratchet_budget.main(["check", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )
        # Revert giant.go, push normal.go past 500 lines -> must fail
        giant.write_text("package app\n" + "".join(f"// line {i}\n" for i in range(520)), encoding="utf-8")
        normal = root / "components/demo/internal/app/normal.go"
        normal.write_text("package app\n" + "".join(f"// line {i}\n" for i in range(505)), encoding="utf-8")
        self.assertNotEqual(
            ratchet_budget.main(["check", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )

    def test_tighten_lowers_watermark_and_refuses_when_violated(self):
        root, baseline_path = self._setup_repo()
        giant = root / "components/demo/internal/app/giant.go"
        # Grow -> tighten must refuse
        giant.write_text(giant.read_text(encoding="utf-8") + "// bad growth\n", encoding="utf-8")
        self.assertNotEqual(
            ratchet_budget.main(["tighten", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )
        # Shrink below 500 -> tighten removes from oversized_files
        giant.write_text("package app\n" + "".join(f"// line {i}\n" for i in range(450)), encoding="utf-8")
        self.assertEqual(
            ratchet_budget.main(["tighten", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )
        updated = ratchet_budget.load_baseline(baseline_path)
        self.assertEqual(updated["oversized_files"], {})
        self.assertEqual(updated["metrics"]["oversized_files_count"], 0)

    def test_tracks_reliability_metrics_ratchet(self):
        root, baseline_path = self._setup_repo()
        sample = root / "components/demo/internal/app/sample.go"
        sample.write_text(
            "\n".join(
                [
                    "package app",
                    "import (",
                    '  "context"',
                    '  "io"',
                    '  "net/http"',
                    '  "strings"',
                    '  "time"',
                    ")",
                    "func run() {",
                    "  ctx := context.Background()",
                    "  _ = ctx",
                    "  client := &http.Client{Timeout: time.Second}",
                    "  _ = client",
                    '  _, _ = io.ReadAll(strings.NewReader("x"))',
                    "  go func() {}()",
                    "  _ = runHelper()",
                    "}",
                    "func runHelper() error { return nil }",
                    "",
                ]
            ),
            encoding="utf-8",
        )
        # Re-init with 1 violation of each kind, then verify tightening after cleanup
        baseline_path.unlink()
        self.assertEqual(
            ratchet_budget.main(["init", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )
        baseline = ratchet_budget.load_baseline(baseline_path)
        self.assertEqual(baseline["metrics"]["go_prod_raw_goroutines"], 1)
        self.assertEqual(baseline["metrics"]["go_prod_context_background"], 1)
        self.assertEqual(baseline["metrics"]["go_prod_raw_http_clients"], 1)
        self.assertEqual(baseline["metrics"]["go_prod_ignored_errors"], 1)
        self.assertEqual(baseline["metrics"]["go_prod_unbounded_readall"], 1)

        # Adding another raw goroutine must fail check
        sample.write_text(
            sample.read_text(encoding="utf-8") + "\nfunc extra() { go func() {}() }\n",
            encoding="utf-8",
        )
        self.assertNotEqual(
            ratchet_budget.main(["check", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )

        # Clean up reliability anti-patterns -> tighten succeeds to 0
        sample.write_text("package app\nfunc ok() {}\n", encoding="utf-8")
        self.assertEqual(
            ratchet_budget.main(["tighten", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )
        tightened = ratchet_budget.load_baseline(baseline_path)
        for key in (
            "go_prod_raw_goroutines",
            "go_prod_context_background",
            "go_prod_raw_http_clients",
            "go_prod_ignored_errors",
            "go_prod_unbounded_readall",
            "go_prod_time_after_calls",
        ):
            self.assertEqual(tightened["metrics"][key], 0)

    def test_tracks_go_timers_and_web_polling_ratchet(self):
        root, baseline_path = self._setup_repo()
        # Go time.After vs fakeclock exclusion
        go_timer = root / "components/demo/internal/app/timer.go"
        go_timer.write_text(
            "package app\nimport \"time\"\nfunc wait() { <-time.After(time.Second) }\n",
            encoding="utf-8",
        )
        fakeclock = root / "libraries/testkit/fakeclock/clock.go"
        fakeclock.parent.mkdir(parents=True)
        fakeclock.write_text(
            "package fakeclock\nfunc after() { <-time.After(1) }\n",
            encoding="utf-8",
        )
        # Web raw refetchInterval vs adaptivePollInterval vs false vs query-feedback
        web_src = root / "components/console/web/src/pages"
        web_src.mkdir(parents=True)
        (web_src / "poll.tsx").write_text(
            "\n".join(
                [
                    "const a = { refetchInterval: 5000 };",
                    "const b = { refetchInterval: adaptivePollInterval(5000) };",
                    "const c = { refetchInterval: false };",
                    "// refetchInterval: 1000",
                ]
            )
            + "\n",
            encoding="utf-8",
        )
        qf = root / "components/console/web/src/lib/query-feedback.ts"
        qf.parent.mkdir(parents=True)
        qf.write_text("export const x = { refetchInterval: 1000 };\n", encoding="utf-8")

        baseline_path.unlink()
        self.assertEqual(
            ratchet_budget.main(["init", "--root", str(root), "--baseline", str(baseline_path)]),
            0,
        )
        baseline = ratchet_budget.load_baseline(baseline_path)
        self.assertEqual(baseline["metrics"]["go_prod_time_after_calls"], 1)
        self.assertEqual(baseline["metrics"]["web_raw_refetch_intervals"], 1)


if __name__ == "__main__":
    unittest.main()
