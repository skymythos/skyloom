#!/usr/bin/env python3
"""Unit tests for scripts/quality/web_bundle_budget.py."""

from __future__ import annotations

from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import web_bundle_budget  # noqa: E402


class WebBundleBudgetTest(unittest.TestCase):
    def _create_dist(self) -> tuple[Path, Path, Path]:
        tmp = tempfile.TemporaryDirectory(prefix="fusion-web-budget-")
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name) / "repo"
        dist = root / "components/console/web/dist"
        assets = dist / "assets"
        assets.mkdir(parents=True)
        (dist / "index.html").write_text(
            '<script type="module" src="/assets/index-1.js"></script>'
            '<link rel="modulepreload" href="/assets/vendor-1.js">'
            '<link rel="stylesheet" href="/assets/index-1.css">',
            encoding="utf-8",
        )
        (assets / "index-1.js").write_bytes(b"x" * 1000)
        (assets / "vendor-1.js").write_bytes(b"v" * 2000)
        (assets / "index-1.css").write_bytes(b"c" * 500)
        (assets / "editor.api-1.js").write_bytes(b"m" * 9000)
        (assets / "index-1.js.gz").write_bytes(b"g" * 400)
        baseline = root / "scripts/quality/web-bundle-budget-baseline.json"
        rc = web_bundle_budget.main(["init", "--root", str(root), "--dist", str(dist), "--baseline", str(baseline)])
        self.assertEqual(rc, 0)
        return root, dist, baseline

    def test_detects_bundle_bloat_and_tightens(self):
        root, dist, baseline = self._create_dist()
        self.assertEqual(
            web_bundle_budget.main(["check", "--root", str(root), "--dist", str(dist), "--baseline", str(baseline)]),
            0,
        )
        # Grow non-editor chunk significantly -> fail check
        (dist / "assets/vendor-1.js").write_bytes(b"v" * 3500)
        self.assertNotEqual(
            web_bundle_budget.main(["check", "--root", str(root), "--dist", str(dist), "--baseline", str(baseline)]),
            0,
        )
        # Shrink below baseline -> tighten succeeds
        (dist / "assets/vendor-1.js").write_bytes(b"v" * 1500)
        self.assertEqual(
            web_bundle_budget.main(["tighten", "--root", str(root), "--dist", str(dist), "--baseline", str(baseline)]),
            0,
        )

    def test_allow_missing_dist_skips_cleanly(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            rc = web_bundle_budget.main(["check", "--root", str(root), "--allow-missing-dist"])
            self.assertEqual(rc, 0)


if __name__ == "__main__":
    unittest.main()
