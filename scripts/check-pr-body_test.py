#!/usr/bin/env python3
"""检查 PR 正文脚本：五节、旅程编号和脚本输出。不访问 GitHub。"""

import subprocess
import tempfile
import unittest
from pathlib import Path

CHECK = Path(__file__).with_name("check-pr-body")
SECTIONS = (
    "对用户的变化",
    "改动前后对比",
    "预览链接",
    "验证方式与日志",
    "风险与待决定事项",
)


class CheckPrBodyTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)

    def write(self, name, text):
        path = self.root / name
        path.write_text(text, encoding="utf-8")
        return path

    def body(self, journey="覆盖 J1。", evidence="python3 scripts/local-verify/accept/run.py J1\n退出码 1\n"):
        parts = []
        for title in SECTIONS:
            if title == "对用户的变化":
                text = journey
            elif title == "验证方式与日志":
                text = evidence
            else:
                text = "一行说明。"
            parts.append(f"## {title}\n\n{text}\n\n")
        return self.write("body.md", "".join(parts))

    def changes(self, lines):
        return self.write("changed.txt", "".join(f"{line}\n" for line in lines))

    def run_check(self, body, changed=None):
        command = [str(CHECK), str(body)]
        if changed is not None:
            command.extend(["--changed-files", str(changed)])
        return subprocess.run(command, capture_output=True, text=True, check=False)

    def test_five_sections_still_pass(self):
        result = self.run_check(self.body())
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stderr, "")

    def test_run_file_without_journey_fails(self):
        changed = self.changes(["components/control-plane/internal/agents/sandbox.go"])
        result = self.run_check(self.body("没有编号。", "python3 scripts/local-verify/accept/run.py\n退出码 1\n"), changed)
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stderr.strip(), "未写明覆盖的旅程编号")

    def test_run_file_without_script_output_fails(self):
        changed = self.changes(["components/console/web/src/pages/fusion-agents/run-step-attempts.tsx"])
        result = self.run_check(self.body("覆盖 J5。", "只写了结论。"), changed)
        self.assertEqual(result.returncode, 1)
        self.assertEqual(result.stderr.strip(), "未带上验收脚本输出")

    def test_j10_counts_as_a_journey_id(self):
        changed = self.changes(["components/control-plane/internal/agents/sandbox.go"])
        result = self.run_check(self.body("覆盖 J10。"), changed)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_missing_section_wins_over_journey_error(self):
        changed = self.changes(["components/console/web/src/lib/fusion-agents/run-projection.ts"])
        path = self.write("body.md", "## 对用户的变化\n\n一行。\n")
        result = self.run_check(path, changed)
        self.assertEqual(result.stderr.strip(), "缺少小节：改动前后对比、预览链接、验证方式与日志、风险与待决定事项")


if __name__ == "__main__":
    unittest.main()