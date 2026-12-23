#!/usr/bin/env python3
"""锁定三个已知显示错误的断言。"""

import unittest

import bugs


class BugsTest(unittest.TestCase):
    def test_failed_list_rejects_earlier_success(self):
        error = bugs.list_failure_error("failed", bugs.SUCCESS, "共收集", [bugs.SUCCESS])
        self.assertEqual(error, f"列表行显示了更早步骤的成功摘要：{bugs.SUCCESS}")

    def test_failed_list_accepts_failure_reason(self):
        self.assertIsNone(bugs.list_failure_error("failed", "步骤「撰写摘要」失败：502", "失败", [bugs.SUCCESS]))

    def test_repeated_code_and_raw_headline(self):
        page = "运行失败：sandbox_lost（sandbox_lost）"
        self.assertIn("sandbox_lost", bugs.repeated_code_error(page, "sandbox_lost"))
        self.assertIn("运行失败：sandbox_lost", bugs.raw_code_headline_error(page, "sandbox_lost"))

    def test_open_attempt_and_hidden_timeline(self):
        self.assertIn("没有结束时间", bugs.open_attempt_error([{"number": 1, "status": "running", "finishedAt": ""}]))
        self.assertIsNone(bugs.open_attempt_error([{"number": 1, "status": "failed", "finishedAt": "2026-10-13T00:00:09Z"}]))
        self.assertIn("失败尝试有 2 次", bugs.timeline_error("“撰写”失败", 2))
        self.assertIn("没有时间", bugs.attempt_times_error("#1 失败 upstream"))

    def test_queued_running_with_zero_duration_fails(self):
        error = bugs.queued_shown_as_running_error("queued", "运行中\n正在运行\n0ms")
        self.assertEqual(error, "排队的运行被显示成「运行中」，总耗时 0ms")
        self.assertIsNone(bugs.queued_shown_as_running_error("queued", "排队中\n1.2s"))

    def test_raw_json_and_failed_step_count(self):
        page = '步骤输出\n{"headline": "ACCEPT_JSON_HEADLINE", "items": 3}'
        self.assertEqual(bugs.raw_json_output_error(page), "步骤输出以原始 JSON 展示")
        self.assertIsNone(bugs.raw_json_output_error("标题 ACCEPT_JSON_HEADLINE"))
        self.assertIn("2 / 2", bugs.completed_count_error("进度 2 / 2", 1, 2))
        self.assertIsNone(bugs.completed_count_error("进度 1 / 2", 1, 2))

    def test_admission_generic_400_fails(self):
        invalid = {"code": "cowork.invalid", "info": "invalid Cowork request"}
        unavailable = {"code": "cowork.unavailable", "info": "Automation execution service is temporarily unavailable."}
        credential = {"code": "cowork.workspace_credential_required", "info": "缺少 Workspace Key"}
        self.assertIn("未发布修订被收成 HTTP 400 invalid", bugs.unpublished_admission_error(400, invalid))
        self.assertIsNone(bugs.unpublished_admission_error(404, {"code": "cowork.not_found", "info": "not found"}))
        self.assertIn("HTTP 400 invalid", bugs.missing_key_admission_error(400, invalid))
        self.assertIn("503", bugs.missing_key_admission_error(503, unavailable))
        self.assertIsNone(bugs.missing_key_admission_error(422, credential))
        self.assertIn("Idempotency-Key", bugs.replay_collapsed_error(400, invalid))


if __name__ == "__main__":
    unittest.main()
