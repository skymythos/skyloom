#!/usr/bin/env python3
"""check_runtime_tools.py 门禁回归测试。"""

import os
import shutil
import tempfile
import unittest
from pathlib import Path
import sys

SCRIPTS = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPTS))
import check_runtime_tools  # noqa: E402


def _write(root: Path, rel: str, content: str) -> None:
    target = root / rel
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_text(content, encoding="utf-8")


class RuntimeToolsGateTest(unittest.TestCase):
    def test_current_repository_passes(self) -> None:
        repo_root = str(SCRIPTS.parents[1])
        errors = check_runtime_tools.check_repository(repo_root)
        self.assertEqual(errors, [], "\n".join(errors))

    def test_rejects_unregistered_duplicate_tool_definitions(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            snippet = (
                "package sample\n"
                "var d = RuntimeToolDefinition{Name: \"skymythos_dup_tool\", Version: \"v1\"}\n"
            )
            _write(root, "components/control-plane/internal/a/a.go", snippet)
            _write(root, "components/control-plane/internal/b/b.go", snippet)
            errors = check_runtime_tools.check_repository(str(root))
            self.assertTrue(any("skymythos_dup_tool" in e for e in errors), errors)

    def test_rejects_legacy_fusion_tool_definition_and_mcp_name(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            _write(
                root,
                "components/control-plane/internal/a/tool.go",
                "package sample\nvar d = RuntimeToolDefinition{Name: \"fusion_new_tool\", Version: \"v1\"}\n",
            )
            _write(
                root,
                "libraries/harness/example/mcp.ts",
                "export const server = \"fusion-platform\";\n",
            )
            errors = check_runtime_tools.check_repository(str(root))
            self.assertTrue(any("fusion_new_tool" in e for e in errors), errors)
            self.assertTrue(any("fusion-platform" in e for e in errors), errors)

    def test_allows_unrelated_fusion_identifiers(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            _write(
                root,
                "components/control-plane/internal/a/ok.go",
                "package sample\nconst cookie = \"fusion_session\"\nconst store = \"fusion-platform-resource:k\"\n",
            )
            errors = check_runtime_tools.check_repository(str(root))
            self.assertEqual(errors, [], errors)


if __name__ == "__main__":
    unittest.main()
