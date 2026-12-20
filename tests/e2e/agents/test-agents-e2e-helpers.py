#!/usr/bin/env python3
"""Fusion Agents e2e 辅助函数的单元测试：凭据读取、轮询超时、HMAC 签名、冒烟结论，
以及场景使用的 Cron 映射、文件暂存路径和评审结果断言。"""

import base64
import contextlib
import hashlib
import hmac
import io
import pathlib
import sys
import tempfile
import types
import uuid
import unittest
import unittest.mock
import zipfile
import urllib.request
import threading
import json

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "agents_e2e"))
import capabilities  # noqa: E402
import client  # noqa: E402
import flows  # noqa: E402
import marketplace  # noqa: E402
import mcp_server  # noqa: E402
import run  # noqa: E402
import sandboxes  # noqa: E402
import scenarios  # noqa: E402
import scenarios_sandbox  # noqa: E402
import scenarios_mcp  # noqa: E402
import scenarios_marketplace  # noqa: E402
import scenarios_packages  # noqa: E402
import smoke  # noqa: E402
# 模型准入与探针输入的用例在单独的文件中，导入后由本文件的 unittest.main 一起运行。
from agents_e2e_smoke_cases import ModelAdmissionTest, PlatformChecksTest, ProbeInputTest, ProbeModelTest  # noqa: E402,F401


class FakeClock:
    def __init__(self):
        self.now = 0.0
        self.sleeps = []

    def __call__(self):
        return self.now

    def sleep(self, seconds):
        self.sleeps.append(seconds)
        self.now += seconds


class PollUntilTest(unittest.TestCase):
    def test_returns_first_truthy_value(self):
        values = iter([None, "", "ready"])
        clock = FakeClock()
        self.assertEqual(client.poll_until(lambda: next(values), 10, 1, clock, clock.sleep), "ready")
        self.assertEqual(clock.sleeps, [1, 1])

    def test_times_out_after_deadline(self):
        clock = FakeClock()
        calls = []
        with self.assertRaises(TimeoutError):
            client.poll_until(lambda: calls.append(1), 5, 2, clock, clock.sleep)
        self.assertEqual(len(calls), 4)
        self.assertGreaterEqual(clock.now, 5)


class HMACSignTest(unittest.TestCase):
    def test_signs_timestamp_and_body(self):
        headers = client.hmac_sign("s" * 32, '{"id":"e1"}', timestamp=1700000000)
        expected = hmac.new(b"s" * 32, b'1700000000.{"id":"e1"}', hashlib.sha256).hexdigest()
        self.assertEqual(headers, {"X-Cowork-Timestamp": "1700000000", "X-Cowork-Signature": expected})

    def test_accepts_bytes_and_uses_current_time(self):
        headers = client.hmac_sign("k" * 32, b"{}")
        self.assertTrue(headers["X-Cowork-Timestamp"].isdigit())
        self.assertEqual(len(headers["X-Cowork-Signature"]), 64)


class WebhookForwardTest(unittest.TestCase):
    def test_routes_trigger_to_local_webhook_port(self):
        ctx = types.SimpleNamespace(admin=object())
        for target in ("/hooks/cowork/ws/flow", "https://public.example/hooks/cowork/ws/flow"):
            with unittest.mock.patch.object(flows, "get", return_value={"webhookUrl": target, "secret": "key"}), \
                    unittest.mock.patch.dict("os.environ", {"FUSION_E2E_WEBHOOK_PORT": "28081"}):
                self.assertEqual(scenarios.webhook(ctx, {"id": "flow"}),
                                 ("http://127.0.0.1:28081/hooks/cowork/ws/flow", "key"))


class CredentialsTest(unittest.TestCase):
    def test_reads_quoted_values(self):
        with tempfile.NamedTemporaryFile("w", suffix=".env", delete=False) as handle:
            handle.write("# comment\nFUSION_E2E_BASE_URL='http://localhost:18080'\n\nFUSION_E2E_ADMIN_EMAIL='a@b.test'\n")
        values = client.load_credentials(handle.name)
        pathlib.Path(handle.name).unlink()
        self.assertEqual(values, {"FUSION_E2E_BASE_URL": "http://localhost:18080", "FUSION_E2E_ADMIN_EMAIL": "a@b.test"})


class EvaluateTest(unittest.TestCase):
    def probe(self, **overrides):
        value = {
            "currentModel": "claude-sonnet-5", "stopReason": "end_turn",
            "usageUpdates": [{"scope": "model_call", "outputTokens": 79}, {"scope": "model_call", "outputTokens": 3}],
            "turnTokens": {"outputTokens": 82}, "modelUsage": [{"model": "claude-sonnet-5"}],
        }
        value.update(overrides)
        return value

    def run_value(self, answer="abc", status="succeeded"):
        return {"id": "run-1", "status": status, "nodes": [{"output": {"answer": answer}}]}

    def test_all_checks_pass(self):
        checks = smoke.evaluate(self.run_value(), "abc", self.probe())
        self.assertEqual([passed for _, passed, _ in checks], [True, True, True, True])

    def test_cumulative_usage_fails(self):
        updates = [{"scope": "model_call", "outputTokens": 79}, {"scope": "model_call", "outputTokens": 82}]
        checks = smoke.evaluate(self.run_value(), "abc", self.probe(usageUpdates=updates))
        self.assertFalse(checks[2][1])

    def test_failed_run_and_wrong_answer_fail(self):
        checks = smoke.evaluate(self.run_value(answer="zzz", status="failed"), "abc", self.probe())
        self.assertEqual([passed for _, passed, _ in checks], [False, False, True, False])


class SmokeDefinitionTest(unittest.TestCase):
    def test_single_node_declares_answer_output(self):
        definition = smoke.smoke_definition("ws", "smoke-1", "nonce-1")
        node = definition["workGraph"]["workNodes"][0]
        self.assertEqual(node["outputs"], [{"name": "answer", "type": "string", "required": True}])
        self.assertEqual(node["model"], "apigo::claude-sonnet-5")
        self.assertIn("outputs/probe.txt", node["prompt"])
        self.assertIn("nonce-1", node["prompt"])


class ScheduleCronTest(unittest.TestCase):
    def test_maps_frequencies_like_console(self):
        self.assertEqual(flows.schedule_cron("daily", "09:00"), "0 9 * * *")
        self.assertEqual(flows.schedule_cron("monday", "18:30"), "30 18 * * 1")
        self.assertEqual(flows.schedule_cron("friday", "07:05"), "5 7 * * 5")
        self.assertEqual(flows.schedule_cron("hourly"), "0 * * * *")

    def test_cronjob_name_hashes_workspace_and_definition(self):
        name = flows.flow_cronjob_name("ws", "flow-1")
        expected = hashlib.sha256(b"ws\x00flow-1").hexdigest()[:16]
        self.assertEqual(name, "fusion-flow-" + expected)
        self.assertNotEqual(name, flows.flow_cronjob_name("ws2", "flow-1"))


class StagedPathTest(unittest.TestCase):
    def test_upstream_files_land_in_inputs(self):
        self.assertEqual(flows.staged_path("a", "hello.csv"), "inputs/a_files/hello.csv")

    def test_downstream_step_declares_result_and_files_inputs(self):
        node = flows.step("b", "p", after=["a"], task_inputs=["seconds"])
        self.assertEqual([(f["name"], f["type"], f["source"]) for f in node["inputs"]], [
            ("seconds", "string", "task:seconds"),
            ("a_result", "string", "worknode:a:result"),
            ("a_files", "file[]", "worknode:a:files")])
        self.assertNotIn("approval", node)

    def test_definition_derives_edges_and_default_environment(self):
        ctx = flows.Context(None, None, "ws", "u1", "env-a", "env-b", None)
        value = flows.definition(ctx, "x", [flows.step("a", "p"), flows.step("b", "p", after=["a"], approval=True,
                                                                           approvers=["u1"], environment_id="env-b")],
                                 trigger={"kind": "webhook"}, deliver_to="oc_1")
        self.assertEqual(value["workGraph"]["edges"], [{"source": "a", "target": "b"}])
        self.assertEqual((value["environmentId"], value["activation"]), ("env-a", "event"))
        self.assertEqual(value["workGraph"]["workNodes"][1]["approval"], {"when": "start", "approvers": ["u1"]})
        self.assertEqual(value["deliverTo"], {"externalChatId": "oc_1"})


def run_value(*nodes):
    return {"nodes": [{"id": i, "status": s, "finishedAt": t, "output": {"result": r}, "usage": {"inputTokens": 5}}
                      for i, s, t, r in nodes]}


class RunAssertionTest(unittest.TestCase):
    def test_conclusion_uses_latest_succeeded_node(self):
        run_ = run_value(("a", "succeeded", "2026-01-01T00:00:02Z", "late"), ("b", "succeeded", "2026-01-01T00:00:01Z", "early"),
                         ("c", "failed", "2026-01-01T00:00:03Z", "bad"))
        self.assertEqual(flows.conclusion(run_), "late")
        self.assertEqual(flows.conclusion({"nodes": []}), "")

    def test_conclusion_breaks_ties_by_id(self):
        run_ = run_value(("a", "succeeded", "t", "first"), ("b", "succeeded", "t", "second"))
        self.assertEqual(flows.conclusion(run_), "second")

    def test_node_problems(self):
        self.assertEqual(flows.node_problems(run_value(("a", "succeeded", "t", "ok")), "a"), [])
        bad = {"nodes": [{"id": "a", "status": "failed", "output": {"result": " "}}]}
        self.assertEqual(len(flows.node_problems(bad, "a")), 3)

    def test_attempted(self):
        self.assertFalse(flows.attempted({"nodes": [{"id": "b", "attempt": 0}]}, "b"))
        self.assertTrue(flows.attempted({"nodes": [{"id": "b", "attempt": 1}]}, "b"))
        self.assertFalse(flows.attempted({"nodes": []}, "b"))


class WaitAndEventTest(unittest.TestCase):
    def test_wait_closed(self):
        waits = [{"id": "r:b", "status": "open"}, {"id": "r:c", "status": "rejected"}]
        self.assertFalse(flows.wait_closed(waits, "r:b"))
        self.assertTrue(flows.wait_closed(waits, "r:c"))
        self.assertTrue(flows.wait_closed([], "r:b"))

    def test_same_decision_ignores_nanoseconds(self):
        first = {"id": "r:b", "status": "approved", "decidedBy": "u", "decidedAt": "2026-10-07T04:11:53.018436727Z"}
        self.assertTrue(flows.same_decision(first, {**first, "decidedAt": "2026-10-07T04:11:53.018436Z"}))
        self.assertFalse(flows.same_decision(first, {**first, "status": "rejected"}))

    def test_same_decision_handles_trimmed_zeros(self):
        # 微秒值以 0 结尾时，Postgres 读回的 RFC3339Nano 去掉末尾的 0。
        first = {"id": "r:b", "status": "approved", "decidedBy": "u", "decidedAt": "2026-10-07T04:11:53.018430727Z"}
        self.assertTrue(flows.same_decision(first, {**first, "decidedAt": "2026-10-07T04:11:53.01843Z"}))
        self.assertTrue(flows.same_decision({**first, "decidedAt": "2026-10-07T04:11:53Z"},
                                            {**first, "decidedAt": "2026-10-07T04:11:53.000000400Z"}))
        self.assertFalse(flows.same_decision(first, {**first, "decidedAt": "2026-10-07T04:11:53.01844Z"}))

    def test_to_micros(self):
        self.assertEqual(flows.to_micros("2026-10-07T04:11:53.5+08:00"), "2026-10-07T04:11:53.500000+08:00")
        self.assertIsNone(flows.to_micros(None))
        self.assertEqual(flows.to_micros("bad"), "bad")

    def test_paused_outcome(self):
        self.assertTrue(flows.paused_outcome({"status": "unmatched", "routes": []}))
        self.assertIsNone(flows.paused_outcome({"status": "accepted", "routes": []}))
        canceled = {"status": "canceled", "failure": "definition_paused"}
        self.assertTrue(flows.paused_outcome({"routes": [canceled]}))
        self.assertIsNone(flows.paused_outcome({"routes": [canceled, {"status": "succeeded", "runId": "r"}]}))


class ExpectWaitingTest(unittest.TestCase):
    @staticmethod
    def context(status):
        api = types.SimpleNamespace(request=lambda *_, **__: {"id": "r", "status": status, "failure": "x"})
        return types.SimpleNamespace(admin=api, workspace="w")

    def test_returns_waiting_run(self):
        self.assertEqual(flows.expect_waiting(self.context("waiting"), "r")["status"], "waiting")

    def test_fails_at_once_on_terminal_run(self):
        with self.assertRaisesRegex(flows.Failed, "failed/x"):
            flows.expect_waiting(self.context("failed"), "r")


class RunnerTest(unittest.TestCase):
    def test_selects_scenarios_in_plan_order(self):
        self.assertEqual([name for name, _ in run.selected(["deliver", "smoke"])], ["smoke", "deliver"])
        self.assertEqual(len(run.selected([])), len(scenarios.SCENARIOS) + len(run.CAPABILITY_SCENARIOS) + len(scenarios_sandbox.SCENARIOS)
                         + len(run.scenarios_brief.SCENARIOS) + 1)
        with self.assertRaises(SystemExit):
            run.selected(["missing"])

    def test_selects_required_scenarios(self):
        self.assertEqual([name for name, _ in run.selected(["artifacts"])], ["manual", "artifacts"])
        self.assertEqual([name for name, _ in run.selected(["rerun", "manual"])], ["manual", "rerun"])

    def test_failure_causes_pick_the_failed_runs(self):
        run_id = "automation-" + "a" * 32
        logs = "\n".join([f"WARN automation node attempt failed run={run_id} cause=x",
                          "WARN automation node attempt failed run=automation-" + "b" * 32,
                          f"INFO capability package downloaded run={run_id}"])
        self.assertEqual(run.failure_causes(logs, f"Run {run_id} 为 failed"), [logs.splitlines()[0]])
        self.assertEqual(run.failure_causes(logs, "没有 Run"), [])

    def test_execute_reports_failure_and_continues(self):
        def failing(_):
            raise flows.Failed("boom")
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            self.assertFalse(run.execute("x", failing, None))
            self.assertTrue(run.execute("y", lambda _: ["run-1"], None))
        self.assertIn("[失败] x", output.getvalue())
        self.assertIn("runId: run-1", output.getvalue())

    def test_lanes_keep_dependencies_and_isolate_exclusive_scenarios(self):
        first, parallel, last = run.lanes(run.selected([]))
        names = [[name for name, _ in lane] for lane in parallel]
        self.assertEqual([name for name, _ in first], ["smoke"])
        self.assertEqual([name for name, _ in last], ["refs-legacy-migration", "workspace-cap", "restart-keeps-sandbox"])
        self.assertEqual(names[0], [name for name, _ in run.CAPABILITY_SCENARIOS if name not in run.EXCLUSIVE])
        self.assertEqual(names[1], list(run.MANUAL_LANE))
        self.assertTrue(all(len(lane) == 1 for lane in names[2:]))
        everything = [name for lane in [[n for n, _ in first], *names, [n for n, _ in last]] for name in lane]
        self.assertEqual(sorted(everything), sorted(name for name, _ in run.selected([])))

    def test_lanes_run_in_parallel_and_keep_order_inside_a_lane(self):
        started, order, gate = threading.Barrier(2, timeout=5), [], threading.Lock()

        def step(name, wait=False):
            def scenario(_):
                if wait:
                    started.wait()
                with gate:
                    order.append(name)
                return []
            return name, scenario
        lanes = [[step("a1", wait=True), step("a2")], [step("b1", wait=True)]]
        with contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(run.run_lanes(lanes, None, 2), [True, True, True])
        self.assertLess(order.index("a1"), order.index("a2"))


class CapabilityFixtureTest(unittest.TestCase):
    def test_pack_is_deterministic_and_keeps_exec_bit(self):
        first, second = capabilities.pack(capabilities.SKILL_FIXTURE), capabilities.pack(capabilities.SKILL_FIXTURE)
        self.assertEqual(hashlib.sha256(first).hexdigest(), hashlib.sha256(second).hexdigest())
        with zipfile.ZipFile(io.BytesIO(first)) as archive:
            self.assertEqual(sorted(archive.namelist()), ["SKILL.md", "scripts/mark.sh"])
            self.assertTrue((archive.getinfo("scripts/mark.sh").external_attr >> 16) & 0o100)

    def test_cli_package_writes_platform(self):
        with zipfile.ZipFile(io.BytesIO(capabilities.cli_package("linux/arm64"))) as archive:
            self.assertIn("platform: linux/arm64", archive.read("CLI.md").decode())
            self.assertIn("bin/e2e-count", archive.namelist())

    def test_mcp_token_is_private_and_stable(self):
        with tempfile.TemporaryDirectory() as state:
            token = capabilities.mcp_token(state)
            self.assertEqual(capabilities.mcp_token(state), token)
            self.assertEqual((pathlib.Path(state) / "mcp-token").stat().st_mode & 0o777, 0o600)

    def test_mcp_manifest_keeps_token_in_the_secret(self):
        manifest = capabilities.mcp_manifest("fusion", "image@sha256:1", "token-value")
        kinds = {item["kind"]: item for item in manifest["items"]}
        self.assertEqual(kinds["Secret"]["stringData"]["token"], "token-value")
        self.assertNotIn("token-value", json.dumps({k: v for k, v in kinds.items() if k != "Secret"}))
        self.assertEqual(capabilities.mcp_url("fusion"), "http://e2e-mcp.fusion.svc.cluster.local:8080/mcp")


class McpServerTest(unittest.TestCase):
    def test_tools_call_reports_auth_without_echoing_it(self):
        call = {"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {"name": "e2e_mark"}}
        for header, state in (("Bearer secret", "ok"), ("", "missing"), ("Bearer other", "wrong")):
            text = mcp_server.handle(call, header, "secret")["result"]["content"][0]["text"]
            self.assertEqual(text, f"MCP_MARK=mcp-3b7 auth={state}")
        self.assertIsNone(mcp_server.handle({"method": "notifications/initialized"}, "", "secret"))
        self.assertEqual(mcp_server.handle({"id": 1, "method": "nope"}, "", "")["error"]["code"], -32601)

    def test_server_speaks_json_rpc_over_http(self):
        server = mcp_server.serve(0, "secret")
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            url = f"http://127.0.0.1:{server.server_address[1]}"
            def post(message, auth=""):
                request = urllib.request.Request(url + "/mcp", data=json.dumps(message).encode(), method="POST",
                                                 headers={"Content-Type": "application/json", "Authorization": auth})
                with urllib.request.urlopen(request, timeout=5) as response:
                    return response.status, json.loads(response.read() or b"null")
            status, body = post({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-03-26"}})
            self.assertEqual((status, body["result"]["protocolVersion"]), (200, "2025-03-26"))
            self.assertEqual(post({"jsonrpc": "2.0", "method": "notifications/initialized"})[0], 202)
            self.assertEqual(post({"jsonrpc": "2.0", "id": 2, "method": "tools/list"})[1]["result"]["tools"][0]["name"], "e2e_mark")
            text = post({"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {"name": "e2e_mark"}}, "Bearer secret")[1]
            self.assertIn("auth=ok", text["result"]["content"][0]["text"])
            with urllib.request.urlopen(url + "/healthz", timeout=5) as response:
                self.assertEqual(response.status, 200)
        finally:
            server.shutdown()
            server.server_close()


class FakeAdmin:
    """记录请求，并按路径返回预设的响应。"""

    def __init__(self, responses=None, error=None):
        self.calls, self.responses, self.error = [], responses or {}, error

    def request(self, method, path, body=None, query=None, idempotency_key=None):
        self.calls.append((method, path, body, query))
        if self.error:
            raise self.error
        return self.responses.get(path, {"id": "env-1"})


class ScenariosMCPTest(unittest.TestCase):
    REF = "mcp/6f1b1d3a-0c1e-4f0e-9a58-1c1d7a1b2c3d@1.0.0"

    def context(self, admin=None):
        return types.SimpleNamespace(admin=admin or FakeAdmin(), workspace="w", notes={}, kubectl=None)

    def test_switch_defaults_to_allowed(self):
        self.assertTrue(scenarios_mcp.plaintext_allowed({}))
        self.assertTrue(scenarios_mcp.plaintext_allowed({scenarios_mcp.PLAINTEXT_ENV: "true"}))
        self.assertFalse(scenarios_mcp.plaintext_allowed({scenarios_mcp.PLAINTEXT_ENV: " False "}))

    def test_registers_only_the_scenarios_for_the_current_mode(self):
        self.assertEqual([name for name, _ in scenarios_mcp.SCENARIOS], ["mcp-marker", "mcp-credentials"])

    def test_parse_ref_splits_asset_and_version(self):
        self.assertEqual(scenarios_mcp.parse_ref(self.REF), ("6f1b1d3a-0c1e-4f0e-9a58-1c1d7a1b2c3d", "1.0.0"))
        for bad in ("skill/x@1.0.0", "mcp/x", "x"):
            with self.assertRaises(flows.Failed):
                scenarios_mcp.parse_ref(bad)

    def test_leaks_reports_every_text_with_the_secret(self):
        self.assertEqual(scenarios_mcp.leaks("s3cret", "clean", "has s3cret", "also s3cret!"), [1, 2])
        self.assertEqual(scenarios_mcp.leaks("s3cret", "clean"), [])

    def test_plaintext_event_ids_match_run_and_type(self):
        events = [{"id": "r1:mcp-plaintext:a", "type": scenarios_mcp.PLAINTEXT_EVENT},
                  {"id": "r2:mcp-plaintext:a", "type": scenarios_mcp.PLAINTEXT_EVENT},
                  {"id": "r1:mcp-plaintext:b", "type": "cowork.run.succeeded"}]
        self.assertEqual(scenarios_mcp.plaintext_event_ids(events, "r1"), ["r1:mcp-plaintext:a"])
        self.assertEqual(scenarios_mcp.plaintext_event_ids(None, "r1"), [])

    def test_runtime_models_cover_the_three_runtimes(self):
        self.assertEqual(set(scenarios_mcp.runtime_models()), {"claude", "codex", "pi"})

    def test_step_selects_the_mcp_and_its_environment(self):
        step = scenarios_mcp.mcp_step("claude", self.REF, "env-1", "apigo::m")
        self.assertEqual((step["capabilities"], step["environmentId"], step["model"]), ([self.REF], "env-1", "apigo::m"))
        self.assertIn("e2e_mark", step["prompt"])

    def test_environment_lists_the_mcp_and_stores_the_token(self):
        ctx = self.context()
        self.assertEqual(scenarios_mcp.make_environment(ctx, self.REF, "tok"), "env-1")
        (_, save_path, save, _), (_, value_path, value, _) = ctx.admin.calls
        self.assertEqual(save["environment"]["capabilities"], [{"kind": "mcp", "ref": self.REF}])
        self.assertTrue(save_path.endswith("/environments/save") and value_path.endswith("/artifact-values/save"))
        self.assertEqual((value["artifactKind"], value["artifactVersion"], value["key"], value["value"]),
                         ("mcp", "1.0.0", "TOKEN", "tok"))
        ctx = self.context()
        scenarios_mcp.make_environment(ctx, self.REF)
        self.assertEqual(len(ctx.admin.calls), 1)

    def test_events_are_read_through_the_events_api(self):
        admin = FakeAdmin({"/api/v1/cowork-events/event-list": [{"id": "e"}], "/api/v1/cowork-events/event-get": {"event": {"data": {"x": 1}}}})
        ctx = self.context(admin)
        self.assertEqual(scenarios_mcp.list_events(ctx), [{"id": "e"}])
        self.assertEqual(scenarios_mcp.event_detail(ctx, "cowork", "e"), {"data": {"x": 1}})
        self.assertEqual(admin.calls[1][3], {"workspaceId": "w", "source": "cowork", "eventId": "e"})

    def test_plaintext_off_needs_the_switch_and_a_clear_rejection(self):
        with self.assertRaises(flows.Failed) as raised:
            scenarios_mcp.mcp_plaintext_off(self.context())
        self.assertIn("helm upgrade", str(raised.exception))
        rejection = client.APIError(400, {"code": "marketplace.mcp.endpoint_rejected", "info": "HTTP is turned off by FUSION_MCP_ALLOW_PLAINTEXT"})
        fake = types.SimpleNamespace(publish_mcp=lambda *args, **kwargs: (_ for _ in ()).throw(rejection))
        ctx = self.context()
        ctx.notes["mcp_url"] = "http://e2e-mcp.fusion.svc.cluster.local:8080/mcp"
        with unittest.mock.patch.dict(sys.modules, {"marketplace": fake}), \
                unittest.mock.patch.dict(scenarios_mcp.os.environ, {scenarios_mcp.PLAINTEXT_ENV: "false"}):
            self.assertEqual(scenarios_mcp.mcp_plaintext_off(ctx), [])
        vague = client.APIError(400, {"code": "http.invalid_request", "info": "invalid"})
        fake = types.SimpleNamespace(publish_mcp=lambda *args, **kwargs: (_ for _ in ()).throw(vague))
        with unittest.mock.patch.dict(sys.modules, {"marketplace": fake}), \
                unittest.mock.patch.dict(scenarios_mcp.os.environ, {scenarios_mcp.PLAINTEXT_ENV: "false"}):
            with self.assertRaises(flows.Failed):
                scenarios_mcp.mcp_plaintext_off(ctx)


class FakeMarketplaceAPI:
    """记录请求并模拟 Marketplace 接口的最小状态。"""

    def __init__(self):
        self.assets, self.calls = {}, []

    def request(self, method, path, body=None, query=None, idempotency_key=None):
        self.calls.append((method, path, body, query))
        name = path.rsplit("/", 1)[1]
        if name == "asset-list":
            return [a for a in self.assets.values() if a["kind"] == query["kind"]]
        if name == "asset-get":
            return self.assets[query["assetId"]]
        if name == "asset-create":
            asset = {"id": f"00000000-0000-4000-8000-{len(self.assets):012d}", "kind": body["kind"], "name": body["name"],
                     "scope": body["scope"], "revision": 1, "releases": [], "draft": {"content": body["content"]}}
            self.assets[asset["id"]] = asset
            return asset
        asset = self.assets[body["assetId"]]
        assert body["expectedRevision"] == asset["revision"], "stale revision"
        asset["revision"] += 1
        if name == "asset-upload-package":
            # 与编译器一样，摘要只取决于文件名和内容。
            with zipfile.ZipFile(io.BytesIO(base64.b64decode(body["packageBase64"]))) as archive:
                files = sorted((n, archive.read(n)) for n in archive.namelist())
            digest = hashlib.sha256(repr(files).encode()).hexdigest()
            asset["draft"] = {"content": {"digest": digest}}
        elif name == "asset-save-draft":
            asset["draft"] = {"content": body["content"]}
        elif name == "asset-publish":
            content = asset["draft"]["content"]
            asset["releases"].append({"version": body["version"], "content": content, "digest": content.get("digest", "d")})
            asset["latestVersion"] = body["version"]
        return asset


class MarketplaceHelperTest(unittest.TestCase):
    def test_pure_helpers(self):
        self.assertEqual(marketplace.next_version([]), "1.0.0")
        self.assertEqual(marketplace.next_version(["1.0.0", "1.2.9", "1.10.0", "bad"]), "1.10.1")
        self.assertEqual(marketplace.parse_ref("cli/abc@1.0.0"), ("cli", "abc", "1.0.0"))
        self.assertEqual(marketplace.ref("mcp", "abc", "2.0.0"), "mcp/abc@2.0.0")
        archive = capabilities.pack(capabilities.SKILL_FIXTURE)
        self.assertEqual(marketplace.manifest_name(archive, "SKILL.md"), "e2e-mark")
        self.assertEqual(marketplace.package_issues({"data": {"issues": [{"code": "missing_commands"}]}}), ["missing_commands"])
        self.assertEqual(marketplace.package_issues({}), [])
        self.assertEqual(marketplace.latest_release({"releases": []}), None)

    def test_repack_and_without_keep_or_change_content(self):
        archive = capabilities.cli_package("any")
        repacked = marketplace.repack(archive)
        self.assertNotEqual(archive, repacked)
        with zipfile.ZipFile(io.BytesIO(archive)) as left, zipfile.ZipFile(io.BytesIO(repacked)) as right:
            self.assertEqual({n: left.read(n) for n in left.namelist()}, {n: right.read(n) for n in right.namelist()})
        with zipfile.ZipFile(io.BytesIO(marketplace.without(archive, prefix="bin/"))) as stripped:
            self.assertEqual(stripped.namelist(), ["CLI.md"])
        with zipfile.ZipFile(io.BytesIO(marketplace.without(archive, replacements={"platform: any\n": ""}))) as changed:
            self.assertNotIn("platform", changed.read("CLI.md").decode())

    def test_registry_skill_asset_id_matches_control_plane_projection(self):
        # 与 contracts/automation/v1 TestRegistrySkillProjectionUsesStableUUIDv5 中 Go 计算的值相同。
        self.assertEqual(marketplace.registry_skill_asset_id("workspace_private:ws:skill:notes"), "01f307e1-e8bf-57d4-837d-c041dbf69e67")
        self.assertNotEqual(marketplace.registry_skill_asset_id("workspace_private:ws:skill:notes"), marketplace.registry_skill_asset_id("workspace_private:other:skill:notes"))
        self.assertNotEqual(marketplace.registry_skill_asset_id("workspace_private:ws:skill:notes"), marketplace.registry_skill_asset_id("public::skill:notes"))

    def test_publish_package_reuses_same_digest_and_bumps_on_change(self):
        api = FakeMarketplaceAPI()
        archive = capabilities.pack(capabilities.SKILL_FIXTURE)
        first = marketplace.publish_skill(api, "ws", archive)
        self.assertTrue(first.startswith("skill/") and first.endswith("@1.0.0"))
        self.assertEqual(marketplace.publish_skill(api, "ws", archive), first)
        forced = marketplace.publish_package(api, "ws", "skill", archive, new_version=True)
        self.assertTrue(forced.endswith("@1.0.1"))
        cli = marketplace.publish_cli(api, "ws", capabilities.cli_package("any"))
        self.assertTrue(cli.startswith("cli/") and cli.endswith("@1.0.0"))
        create = [c for c in api.calls if c[1].endswith("asset-create")]
        self.assertEqual([c[2]["name"] for c in create], ["e2e-mark", "e2e-count"])
        self.assertTrue(all(c[2]["scope"] == "workspace" and c[2]["workspaceId"] == "ws" for c in create))

    def test_publish_mcp_reuses_equal_content(self):
        api = FakeMarketplaceAPI()
        headers = {"Authorization": "Bearer {{artifact.TOKEN}}"}
        first = marketplace.publish_mcp(api, "ws", "http://mcp.local/mcp", headers)
        self.assertTrue(first.startswith("mcp/") and first.endswith("@1.0.0"))
        self.assertEqual(marketplace.publish_mcp(api, "ws", "http://mcp.local/mcp", headers), first)
        asset = next(iter(api.assets.values()))
        self.assertEqual(asset["releases"][0]["content"]["mcpServers"][asset["name"]]["headers"], headers)
        asset["releases"][0]["content"] = {"mcpServers": {}}
        self.assertTrue(marketplace.publish_mcp(api, "ws", "http://mcp.local/mcp", headers).endswith("@1.0.1"))
        self.assertNotEqual(marketplace.mcp_name("http://a", None), marketplace.mcp_name("http://b", None))

    def test_legacy_registry_helpers(self):
        calls = []

        class RegistryAPI:
            def request(self, method, path, body=None, query=None, idempotency_key=None):
                calls.append((path, body, query))
                if path.endswith("/list"):
                    return [{"name": "legacy", "scope": "workspace_private", "releases": [{"version": "1.0.3"}]}]
                if path.endswith("/save-draft"):
                    return {"draft": {"revision": 1}, "tagRevision": 4}
                if path.endswith("/publish"):
                    return {"id": "workspace_private:ws:skill:legacy", "releases": [{"version": body["version"], "sha256": "f" * 64}]}
                return {"locks": [{"sha256": "f" * 64}]}

        capability_id, version, digest = marketplace.publish_legacy_skill(RegistryAPI(), "ws", "legacy", "MARK")
        self.assertEqual((capability_id, version, digest), ("workspace_private:ws:skill:legacy", "1.0.4", "f" * 64))
        self.assertIn("version: 1.0.4", calls[1][1]["manifest"])
        self.assertEqual(calls[2][1]["expectedTagRevision"], 4)
        self.assertEqual(marketplace.resolve_legacy(RegistryAPI(), "ws", "legacy", version), "f" * 64)
        with zipfile.ZipFile(io.BytesIO(marketplace.legacy_skill_zip("legacy", "MARK"))) as archive:
            self.assertIn("name: legacy", archive.read("SKILL.md").decode())

    def test_skill_digest_scenario_against_fake_api(self):
        ctx = types.SimpleNamespace(admin=FakeMarketplaceAPI(), workspace="ws", notes={})
        self.assertEqual(scenarios_marketplace.skill_digest(ctx), [])
        self.assertTrue(ctx.notes["skill_ref"].endswith("@1.0.1"))

    def test_scenarios_are_registered(self):
        self.assertEqual([name for name, _ in scenarios_marketplace.SCENARIOS],
                         ["marketplace-skill-digest", "marketplace-cli-publish", "marketplace-mcp-http", "marketplace-legacy-skill"])
class PackageScenarioTest(unittest.TestCase):
    LOGS = "\n".join([
        "2026/10/07 17:33:12 INFO capability package downloaded run=run-1 ref=skill/a@1.0.0 digest=d1 bytes=403 ms=2",
        "2026/10/07 17:33:13 INFO automation step prepared run=run-1 node=a packages=1 cacheHits=0 cacheMisses=1 "
        "waitMs=12 installMs=1 prepareMs=20",
        "2026/10/07 17:33:14 WARN automation step prepared run=run-1 node=x",
        "2026/10/07 17:34:00 INFO automation step prepared run=run-2 node=a packages=1 cacheHits=1 cacheMisses=0 "
        "waitMs=3 installMs=1 prepareMs=8",
    ])

    def test_reads_downloads_and_preparation_per_run(self):
        self.assertEqual(scenarios_packages.downloads(self.LOGS, "run-1"), ["skill/a@1.0.0"])
        self.assertEqual(scenarios_packages.downloads(self.LOGS, "run-2"), [])
        first = scenarios_packages.prepared(self.LOGS, "run-1")
        self.assertEqual(list(first), ["a"])
        self.assertEqual((first["a"]["cacheMisses"], first["a"]["prepareMs"]), (1, 20))
        self.assertEqual(scenarios_packages.prepared(self.LOGS, "run-2")["a"]["cacheHits"], 1)

    def test_download_token_matches_the_provisioner_format(self):
        token = scenarios_packages.download_token(b"k" * 32, "run-1", ["b" * 64, "a" * 64], 1700000000)
        payload, signature = token.split(".")
        raw = base64_decode(payload)
        self.assertEqual(json.loads(raw), {"taskId": "run-1", "digests": ["a" * 64, "b" * 64], "expiresAt": 1700000000})
        self.assertEqual(base64_decode(signature), hmac.new(b"k" * 32, raw, hashlib.sha256).digest())
        self.assertNotIn("=", token)

    def test_token_ttl_reads_go_durations(self):
        self.assertEqual(scenarios_packages.ttl_seconds(""), 900)
        self.assertEqual(scenarios_packages.ttl_seconds("1m\n"), 60)
        self.assertEqual(scenarios_packages.ttl_seconds("1h30m15s"), 5415)
        with self.assertRaises(flows.Failed):
            scenarios_packages.ttl_seconds("1.5m")

    def test_fresh_skill_versions_have_new_digests(self):
        first, second = scenarios_packages.unique_version(), scenarios_packages.unique_version()
        self.assertRegex(first, r"^1\.\d+\.\d+$")
        self.assertNotEqual(first, second)
        archive = scenarios_packages.fresh_skill_zip(first)
        with zipfile.ZipFile(io.BytesIO(archive)) as opened:
            self.assertIn(f"version: {first}", opened.read("SKILL.md").decode())
        self.assertNotEqual(hashlib.sha256(archive).digest(), hashlib.sha256(capabilities.pack(capabilities.SKILL_FIXTURE)).digest())

    def test_steps_select_capabilities_without_a_skill_path(self):
        step = scenarios_packages.skill_step("a", "skill/x@1.0.0", after=["z"])
        self.assertEqual(step["capabilities"], ["skill/x@1.0.0"])
        self.assertNotIn("SKILL.md", step["prompt"])
        self.assertEqual(step["environment"], [{"name": "MARK_X", "valueFromEnvironment": "MARK_A"}])
        names = [name for name, _ in scenarios_packages.SCENARIOS]
        self.assertEqual(len(names), len(set(names)))


def base64_decode(value):
    return base64.urlsafe_b64decode(value + "=" * (-len(value) % 4))


class SandboxLogTest(unittest.TestCase):
    """Sandbox 启动和步骤准备时间从控制面和 Worker 日志中解析。"""

    def test_pod_start_seconds_and_prepare_ms(self):
        pod = {"metadata": {"creationTimestamp": "2026-10-09T13:37:13Z"},
               "status": {"conditions": [{"type": "Ready", "status": "True", "lastTransitionTime": "2026-10-09T13:37:16Z"}]}}
        self.assertEqual(sandboxes.pod_start_seconds(pod), 3.0)
        self.assertIsNone(sandboxes.pod_start_seconds({"metadata": {}, "status": {"conditions": []}}))
        worker = ("2026/10/09 13:37:20 INFO automation step prepared run=automation-a node=a packages=1 cacheHits=0 cacheMisses=1 prepareMs=812\n"
                  "2026/10/09 13:37:21 INFO automation step prepared run=automation-a node=b packages=0 cacheHits=0 cacheMisses=0 prepareMs=2")
        self.assertEqual(sandboxes.PREPARE_MS.findall(worker), ["812", "2"])
        self.assertEqual([ms for _, ms in sandboxes.PREPARE_WITH_PACKAGES.findall(worker)], ["812"])
        self.assertEqual(sandboxes.median([1, 3, 2]), 2)
        self.assertIsNone(sandboxes.median([]))

    def test_collector_returns_followed_logs(self):
        collector = sandboxes.LogCollector()
        collector.chunks = {"pod-a": "first", "pod-b": "second"}
        self.assertEqual(collector.text(), "first\nsecond")


if __name__ == "__main__":
    unittest.main()
