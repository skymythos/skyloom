#!/usr/bin/env python3
"""用实际进程退出码验证合入前门禁。报告只写在临时目录。"""

import json
from pathlib import Path
import subprocess
import tempfile
import unittest

GATE = Path(__file__).with_name("merge-gate")
SHA = "0123456789abcdef0123456789abcdef01234567"
OTHER = "fedcba9876543210fedcba9876543210fedcba98"
SECTIONS = (
    "对用户的变化",
    "改动前后对比",
    "预览链接",
    "验证方式与日志",
    "风险与待决定事项",
)


class MergeGateTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)

    def write_report(self, name, payload):
        directory = self.root / "docs" / "verification"
        directory.mkdir(parents=True, exist_ok=True)
        text = json.dumps(payload, ensure_ascii=False, indent=2) + "\n"
        (directory / f"{name}.json").write_text(text, encoding="utf-8")

    def run_gate(self, sha, root=None, body_file=None, changed_files=None):
        command = [str(GATE), sha, "--root", str(self.root if root is None else root)]
        if body_file is not None:
            command.extend(["--body-file", str(body_file)])
        if changed_files is not None:
            command.extend(["--changed-files", str(changed_files)])
        return subprocess.run(
            command,
            cwd=self.root,
            capture_output=True,
            text=True,
            check=False,
        )

    def write_verified(self):
        self.write_report(SHA, {
            "sha": SHA,
            "conclusion": "VERIFIED",
            "approvals": ["reviewer-a"],
        })

    def write_body(self, titles):
        text = "".join(f"## {title}\n\n一行说明。\n\n" for title in titles)
        path = self.root / "pr-body.md"
        path.write_text(text, encoding="utf-8")
        return path

    def assert_rejected(self, result, reason):
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(result.stderr.strip(), reason)
        self.assertEqual(result.stdout, "")

    def test_verified_with_approval_exits_zero(self):
        self.write_report(SHA, {
            "sha": SHA,
            "conclusion": "VERIFIED",
            "approvals": ["reviewer-a", "reviewer-b"],
        })
        result = self.run_gate(SHA)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "")

    def test_not_verified_exits_nonzero(self):
        self.write_report(SHA, {
            "sha": SHA,
            "conclusion": "NOT VERIFIED",
            "approvals": ["reviewer-a"],
        })
        result = self.run_gate(SHA)
        self.assert_rejected(result, "结论不是 VERIFIED：NOT VERIFIED")

    def test_inconclusive_exits_nonzero(self):
        self.write_report(SHA, {
            "sha": SHA,
            "conclusion": "INCONCLUSIVE",
            "approvals": ["reviewer-a"],
        })
        result = self.run_gate(SHA)
        self.assert_rejected(result, "结论不是 VERIFIED：INCONCLUSIVE")

    def test_sha_mismatch_exits_nonzero(self):
        self.write_report(SHA, {
            "sha": OTHER,
            "conclusion": "VERIFIED",
            "approvals": ["reviewer-a"],
        })
        result = self.run_gate(SHA)
        self.assert_rejected(result, "sha 与报告不一致")

    def test_missing_approvals_exits_nonzero(self):
        self.write_report(SHA, {"sha": SHA, "conclusion": "VERIFIED"})
        result = self.run_gate(SHA)
        self.assert_rejected(result, "没有评审通过")

    def test_empty_approvals_exits_nonzero(self):
        self.write_report(SHA, {"sha": SHA, "conclusion": "VERIFIED", "approvals": []})
        result = self.run_gate(SHA)
        self.assert_rejected(result, "没有评审通过")

    def test_blank_approval_exits_nonzero(self):
        self.write_report(SHA, {"sha": SHA, "conclusion": "VERIFIED", "approvals": ["  "]})
        result = self.run_gate(SHA)
        self.assert_rejected(result, "没有评审通过")

    def test_non_string_approval_exits_nonzero(self):
        self.write_report(SHA, {"sha": SHA, "conclusion": "VERIFIED", "approvals": ["reviewer-a", 1]})
        result = self.run_gate(SHA)
        self.assert_rejected(result, "没有评审通过")

    def test_missing_report_exits_nonzero(self):
        result = self.run_gate(SHA)
        self.assert_rejected(result, "报告缺失")

    def test_other_filename_is_not_the_requested_report(self):
        self.write_report(OTHER, {
            "sha": OTHER,
            "conclusion": "VERIFIED",
            "approvals": ["reviewer-a"],
        })
        result = self.run_gate(SHA)
        self.assert_rejected(result, "报告缺失")

    def test_invalid_json_exits_nonzero(self):
        directory = self.root / "docs" / "verification"
        directory.mkdir(parents=True)
        (directory / f"{SHA}.json").write_text("{", encoding="utf-8")
        result = self.run_gate(SHA)
        self.assert_rejected(result, "报告无法解析")

    def test_non_object_report_exits_nonzero(self):
        directory = self.root / "docs" / "verification"
        directory.mkdir(parents=True)
        (directory / f"{SHA}.json").write_text("[]\n", encoding="utf-8")
        result = self.run_gate(SHA)
        self.assert_rejected(result, "报告无法解析")

    def test_short_sha_exits_nonzero(self):
        result = self.run_gate(SHA[:12])
        self.assert_rejected(result, "sha 不是完整 git sha")

    def test_missing_argument_exits_nonzero(self):
        result = subprocess.run([str(GATE)], capture_output=True, text=True, check=False)
        self.assertNotEqual(result.returncode, 0)
        self.assertNotEqual(result.stderr, "")

    def test_complete_body_exits_zero(self):
        self.write_verified()
        result = self.run_gate(SHA, body_file=self.write_body(SECTIONS))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, "")
        self.assertEqual(result.stderr, "")

    def test_repository_template_exits_zero(self):
        self.write_verified()
        template = GATE.resolve().parents[1] / ".github" / "pull_request_template.md"
        result = self.run_gate(SHA, body_file=template)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_each_missing_section_exits_nonzero(self):
        self.write_verified()
        for title in SECTIONS:
            with self.subTest(missing=title):
                titles = [item for item in SECTIONS if item != title]
                result = self.run_gate(SHA, body_file=self.write_body(titles))
                self.assert_rejected(result, f"缺少小节：{title}")

    def test_empty_body_exits_nonzero(self):
        self.write_verified()
        for text in ("", " \n\t\n"):
            with self.subTest(text=text):
                path = self.root / "pr-body.md"
                path.write_text(text, encoding="utf-8")
                result = self.run_gate(SHA, body_file=path)
                self.assert_rejected(result, "正文为空")

    def test_heading_hidden_in_comment_or_fence_is_missing(self):
        self.write_verified()
        hidden = "<!--\n## 对用户的变化\n-->\n"
        fenced = "```\n## 对用户的变化\n```\n"
        rest = "".join(f"## {title}\n\n一行说明。\n\n" for title in SECTIONS[1:])
        for text in (hidden + rest, fenced + rest):
            with self.subTest(text=text):
                path = self.root / "pr-body.md"
                path.write_text(text, encoding="utf-8")
                result = self.run_gate(SHA, body_file=path)
                self.assert_rejected(result, "缺少小节：对用户的变化")

    def test_wrong_section_order_exits_nonzero(self):
        self.write_verified()
        titles = list(SECTIONS)
        titles[0], titles[1] = titles[1], titles[0]
        result = self.run_gate(SHA, body_file=self.write_body(titles))
        self.assert_rejected(result, "小节顺序不对")

    def test_empty_body_does_not_hide_missing_report(self):
        path = self.root / "pr-body.md"
        path.write_text("", encoding="utf-8")
        result = self.run_gate(SHA, body_file=path)
        self.assert_rejected(result, "报告缺失")

    def write_changes(self, lines):
        path = self.root / "changed.txt"
        path.write_text("".join(f"{line}\n" for line in lines), encoding="utf-8")
        return path

    def write_run_body(self, journey="", evidence=""):
        parts = []
        for title in SECTIONS:
            if title == "对用户的变化":
                body = journey or "没有旅程编号。"
            elif title == "验证方式与日志":
                body = evidence or "没有脚本输出。"
            else:
                body = "一行说明。"
            parts.append(f"## {title}\n\n{body}\n\n")
        path = self.root / "pr-body.md"
        path.write_text("".join(parts), encoding="utf-8")
        return path

    def test_run_change_requires_journey_id(self):
        self.write_verified()
        changed = self.write_changes(["components/console/web/src/lib/fusion-agents/run-projection.ts"])
        result = self.run_gate(SHA, body_file=self.write_run_body(), changed_files=changed)
        self.assert_rejected(result, "未写明覆盖的旅程编号")

    def test_run_change_requires_script_output(self):
        self.write_verified()
        changed = self.write_changes(["components/control-plane/internal/agents/sandbox_lifecycle.go"])
        result = self.run_gate(SHA, body_file=self.write_run_body("覆盖 J4。"), changed_files=changed)
        self.assert_rejected(result, "未带上验收脚本输出")

    def test_journey_hidden_in_comment_or_fence_does_not_count(self):
        self.write_verified()
        changed = self.write_changes(["components/console/web/src/pages/fusion-agents/run-pages.tsx"])
        evidence = "python3 scripts/local-verify/accept/run.py\n退出码 1\n"
        for hidden in ("<!-- J4 -->", "```\nJ4\n```"):
            with self.subTest(hidden=hidden):
                result = self.run_gate(SHA, body_file=self.write_run_body(hidden, evidence), changed_files=changed)
                self.assert_rejected(result, "未写明覆盖的旅程编号")

    def test_script_output_inside_verification_fence_counts(self):
        self.write_verified()
        changed = self.write_changes(["components/control-plane/internal/agents/read_models_postgres.go"])
        evidence = "```\npython3 scripts/local-verify/accept/run.py J6\n退出码 1\n```\n"
        result = self.run_gate(SHA, body_file=self.write_run_body("覆盖 J6。", evidence), changed_files=changed)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_non_run_change_does_not_require_journey(self):
        self.write_verified()
        changed = self.write_changes(["README.md"])
        result = self.run_gate(SHA, body_file=self.write_body(SECTIONS), changed_files=changed)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stderr, "")

    def test_sources_do_not_call_github(self):
        for name in ("merge-gate", "check-pr-body"):
            text = GATE.with_name(name).read_text(encoding="utf-8")
            self.assertNotIn("github.com", text)
            self.assertNotIn("api.github", text)


if __name__ == "__main__":
    unittest.main()
