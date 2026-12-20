#!/usr/bin/env python3
"""统一触发 API 调用方的单元测试：seed-flow.py 命令和输出、run-create 回执断言、触发流程和 Token 吊销。不需要集群。"""

import pathlib
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "agents_e2e"))
import client  # noqa: E402
import flow_api  # noqa: E402
import flows  # noqa: E402
import scenarios_brief as sb  # noqa: E402

TOKEN = "fok_abcdefghijkl_se_cret"
CREDENTIALS = {"FUSION_E2E_BASE_URL": "http://cp", "FUSION_E2E_ADMIN_EMAIL": "a@b.c", "FUSION_E2E_ADMIN_PASSWORD": "pw"}


class Headers(dict):
    def get(self, key, default=None):
        return super().get(key, default)


def accepted(key, run_id="", status="accepted"):
    return 202, Headers(), {"data": {"requestId": key, "trigger": "api", "status": status, "reason": "", "runId": run_id}}


class SeedTest(unittest.TestCase):
    def test_command_binds_the_chat_and_creates_a_token(self):
        command = flow_api.seed_command(CREDENTIALS, "ws", "/tmp/flow", "oc_1", "env-1", "mcp/a@1.0.0", "m::x")
        self.assertEqual(command[1], str(flow_api.SEED_FLOW))
        for flag in ("--bind-chat", "--create-token", "--check"):
            self.assertIn(flag, command)
        self.assertEqual(command[command.index("--deliver-to") + 1], "oc_1")
        self.assertEqual(command[command.index("--definition") + 1], "/tmp/flow")

    def test_output_has_one_token_and_a_summary(self):
        token, summary = flow_api.parse_seed_output(f'{TOKEN}\n{{"definitionId": "d", "revision": 1}}\n')
        self.assertEqual((token, summary["definitionId"]), (TOKEN, "d"))
        for output in ('{"definitionId": "d"}\n', f'{TOKEN}\n{TOKEN}\n{{"definitionId": "d"}}\n'):
            with self.assertRaisesRegex(flows.Failed, "1 个 Token"):
                flow_api.parse_seed_output(output)

    def test_token_id_is_the_second_part(self):
        self.assertEqual(flow_api.token_id(TOKEN), "abcdefghijkl")

    def test_failed_seed_reports_stderr(self):
        failed = mock.Mock(returncode=2, stdout="", stderr="boom")
        with mock.patch.object(flow_api.subprocess, "run", return_value=failed):
            with self.assertRaisesRegex(flows.Failed, "boom"):
                flow_api.seed(CREDENTIALS, "ws", "/tmp/flow", "oc_1", "env-1", "ref", "m")


class ReceiptTest(unittest.TestCase):
    def test_accepted_receipt_checks_status_trigger_and_replay_header(self):
        self.assertEqual(flow_api.expect_accepted("k", accepted("k"), replayed=False)["requestId"], "k")
        replay = (202, Headers({"Idempotency-Replayed": "true"}), accepted("k")[2])
        flow_api.expect_accepted("k", replay, replayed=True)
        with self.assertRaisesRegex(flows.Failed, "Idempotency-Replayed"):
            flow_api.expect_accepted("k", replay, replayed=False)
        with self.assertRaisesRegex(flows.Failed, "Idempotency-Replayed"):
            flow_api.expect_accepted("k", accepted("k"), replayed=True)
        with self.assertRaisesRegex(flows.Failed, "返回 200"):
            flow_api.expect_accepted("k", (200, Headers(), {}), replayed=False)
        with self.assertRaisesRegex(flows.Failed, "回执为"):
            flow_api.expect_accepted("other", accepted("k"), replayed=False)


class FakeCaller(flow_api.Caller):
    """用预置的回执代替网络。"""

    def __init__(self, receipts):
        super().__init__("http://cp", TOKEN, "ws", "def-1")
        self.receipts, self.calls = list(receipts), []

    def run_create(self, key, inputs=None):
        self.calls.append(key)
        replayed = len(self.calls) > 1
        status, headers, body = accepted(key, "run-1" if replayed else "")
        headers = Headers({"Idempotency-Replayed": "true"}) if replayed else headers
        return status, headers, {"data": {**body["data"], "runId": "run-1" if replayed else ""}}

    def receipt(self, key):
        return 200, Headers(), {"data": self.receipts.pop(0)}


class TriggerTest(unittest.TestCase):
    def run_of(self, **extra):
        return {"id": "run-1", "status": "succeeded", "trigger": {"kind": "api", "source": "api:abcdefghijkl"}, **extra}

    def trigger(self, receipts, runs_before, runs_after, run):
        caller = FakeCaller(receipts)
        listings = [runs_before, runs_after]
        with mock.patch.object(flow_api.flows, "runs_of", side_effect=lambda ctx, definition: listings.pop(0)), \
                mock.patch.object(flow_api.flows, "wait_run", return_value=run), \
                mock.patch.object(client, "poll_until", side_effect=lambda probe, **kw: probe()):
            return flow_api.trigger(caller, None, key="k"), caller

    def test_replays_the_same_key_and_returns_the_finished_run(self):
        receipt = {"status": "routed", "reason": "", "runId": "run-1"}
        run, caller = self.trigger([receipt], [], [{"id": "run-1"}], self.run_of())
        self.assertEqual((run["id"], caller.calls), ("run-1", ["k", "k"]))

    def test_a_dead_end_receipt_fails_without_waiting(self):
        receipt = {"status": "rejected", "reason": "definition_paused", "runId": ""}
        with self.assertRaisesRegex(flows.Failed, "definition_paused"):
            self.trigger([receipt], [], [], self.run_of())

    def test_a_replay_that_creates_another_run_fails(self):
        receipt = {"status": "routed", "reason": "", "runId": "run-1"}
        with self.assertRaisesRegex(flows.Failed, "2 个 Run"):
            self.trigger([receipt], [], [{"id": "run-1"}, {"id": "run-2"}], self.run_of())

    def test_wrong_source_or_status_fails(self):
        receipt = {"status": "routed", "reason": "", "runId": "run-1"}
        with self.assertRaisesRegex(flows.Failed, "trigger 为"):
            self.trigger([receipt], [], [{"id": "run-1"}], self.run_of(trigger={"kind": "manual", "source": "manual:x"}))
        with self.assertRaisesRegex(flows.Failed, "failed"):
            self.trigger([dict(receipt)], [], [{"id": "run-1"}], self.run_of(status="failed"))


class RevokeTest(unittest.TestCase):
    def test_revoked_token_gets_401(self):
        ctx = mock.Mock(workspace="ws")
        ctx.admin.request.side_effect = [{"id": "abcdefghijkl", "revision": 3}, {"id": "abcdefghijkl", "revision": 4}]
        caller = FakeCaller([])
        with mock.patch.object(caller, "run_create", return_value=(401, Headers(), {})):
            flow_api.expect_revoked(ctx, caller)
        self.assertEqual(ctx.admin.request.call_args_list, [
            mock.call("GET", flow_api.KEY_GET, query={"workspaceId": "ws", "keyId": "abcdefghijkl"}),
            mock.call("POST", flow_api.TOKEN_REVOKE, {"workspaceId": "ws", "keyId": "abcdefghijkl", "expectedRevision": 3}),
        ])
        ctx.admin.request.side_effect = [{"id": "abcdefghijkl", "revision": 4}, {"id": "abcdefghijkl", "revision": 5}]
        with mock.patch.object(caller, "run_create", return_value=accepted("k")):
            with self.assertRaisesRegex(flows.Failed, "期望 401"):
                flow_api.expect_revoked(ctx, caller)


class SeriesTest(unittest.TestCase):
    def series(self, previous):
        series = sb.Series(None, None, None, None)
        series.previous = previous
        return series

    def run_with(self, state, inputs, loaded):
        return {"id": "run-2", "state": loaded, "inputs": inputs, "nodes": [{"id": "brief", "output": {"state": state}}]}

    def previous(self):
        return {"id": "run-1", "nodes": [{"id": "brief", "output": {"state": {"bookmarks": {"prs": "T1"}}}}]}

    def calls(self, since):
        return {"calls": [{"tool": "list_items", "args": {"source": "prs", "since": since}}]}

    def test_first_run_has_an_empty_state(self):
        series = self.series(None)
        series.expect_state_loaded({"state": {"status": "empty"}}, self.calls("x"), self.calls("x"))
        with self.assertRaisesRegex(flows.Failed, "第一次 Run"):
            series.expect_state_loaded({"state": {"status": "loaded"}}, {"calls": []}, {"calls": []})

    def test_later_runs_load_the_previous_state_and_the_model_reads_with_its_bookmark(self):
        previous = self.previous()
        loaded = {"status": "loaded", "fromRunId": "run-1"}
        good = self.run_with({}, {"previous_state": {"bookmarks": {"prs": "T1"}}}, loaded)
        series = self.series(previous)
        series.expect_state_loaded(good, {"calls": []}, self.calls("T1"))
        with self.assertRaisesRegex(flows.Failed, "since"):
            series.expect_state_loaded(good, {"calls": []}, self.calls("T0"))
        with self.assertRaisesRegex(flows.Failed, "state 为"):
            series.expect_state_loaded({**good, "state": {"status": "empty"}}, {"calls": []}, self.calls("T1"))
        with self.assertRaisesRegex(flows.Failed, "inputs.previous_state"):
            series.expect_state_loaded({**good, "inputs": {}}, {"calls": []}, self.calls("T1"))


if __name__ == "__main__":
    unittest.main()
