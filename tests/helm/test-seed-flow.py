#!/usr/bin/env python3
"""seed-flow.py 与 daily-brief 定义的单元测试（不需要集群）。"""

import importlib.util
import io
import json
import pathlib
import sys
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from unittest import mock

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
FLOW_DIR = REPO_ROOT / "tests" / "e2e" / "agents" / "fixtures" / "daily-brief"
SPEC = importlib.util.spec_from_file_location("seed_flow", REPO_ROOT / "deploy" / "tools" / "flows" / "seed-flow.py")
seed_flow = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(seed_flow)


class LoadFlowTest(unittest.TestCase):
    def test_daily_brief_skeleton(self):
        defn = seed_flow.load_flow_dir(FLOW_DIR, "oc_test", "env-1", "mcp/search@1.0.0", "local::fake-model")
        self.assertEqual(defn["id"], "daily-brief")
        self.assertEqual(defn["trigger"], {"kind": "schedule", "cron": "30 8 * * *", "timezone": "Asia/Shanghai"})
        self.assertEqual(defn["policy"], {"timeoutMinutes": 20, "whenBusy": "queue"})
        self.assertEqual(defn["state"], {"from": "worknode:brief:state", "input": "previous_state"})
        self.assertEqual(defn["deliverTo"], {"externalChatId": "oc_test"})
        self.assertEqual(defn["environmentId"], "env-1")
        node = defn["workGraph"]["workNodes"][0]
        self.assertEqual(node["id"], "brief")
        self.assertEqual(node["model"], "local::fake-model")
        self.assertEqual(node["capabilities"], ["mcp/search@1.0.0"])
        state_input = defn["state"]["input"]
        self.assertIn("{{{input.%s}}}" % state_input, node["prompt"])
        self.assertIn(state_input, [i["name"] for i in node["inputs"]])
        self.assertFalse(next(i for i in node["inputs"] if i["name"] == state_input)["required"])
        self.assertTrue(any(o["name"] == "state" and o["type"] == "object" for o in node["outputs"]))


class SeedIdempotencyTest(unittest.TestCase):
    def test_skips_save_when_published_matches(self):
        desired = seed_flow.load_flow_dir(FLOW_DIR, "oc_x", "env-1", "mcp/s@1.0.0", "m")
        current = {**desired, "workspaceId": "ws-1", "revision": 3, "publishedRevision": 3}
        client = mock.Mock()
        client.request = mock.Mock()
        with mock.patch.object(seed_flow, "get_flow", return_value=current):
            record = seed_flow.seed_flow(client, "ws-1", desired)
        self.assertEqual(record["revision"], 3)
        client.request.assert_not_called()

    def test_publishes_when_draft_unpublished(self):
        desired = seed_flow.load_flow_dir(FLOW_DIR, "oc_x", "env-1", "mcp/s@1.0.0", "m")
        current = {**desired, "workspaceId": "ws-1", "revision": 2, "publishedRevision": 1}
        client = mock.Mock()
        client.request.return_value = {"definition": {"revision": 2, "id": "daily-brief"}}
        with mock.patch.object(seed_flow, "get_flow", return_value=current):
            record = seed_flow.seed_flow(client, "ws-1", desired)
        self.assertEqual(record["revision"], 2)
        self.assertEqual(client.request.call_count, 1)
        path = client.request.call_args_list[0].args[1]
        self.assertIn("definition-publish", path)

    def test_creates_and_publishes_when_missing(self):
        desired = seed_flow.load_flow_dir(FLOW_DIR, "oc_x", "env-1", "mcp/s@1.0.0", "m")
        client = mock.Mock()
        client.request.side_effect = [
            {"revision": 1, "id": "daily-brief", "publishedRevision": 0},
            {"definition": {"revision": 1, "id": "daily-brief"}},
        ]
        with mock.patch.object(seed_flow, "get_flow", return_value=None):
            record = seed_flow.seed_flow(client, "ws-1", desired)
        self.assertEqual(record["revision"], 1)
        self.assertEqual(client.request.call_count, 2)
        self.assertIn("definition-save", client.request.call_args_list[0].args[1])
        self.assertIn("definition-publish", client.request.call_args_list[1].args[1])


class ClientTest(unittest.TestCase):
    def test_normalize_ignores_revision_metadata(self):
        left = {"id": "a", "revision": 1, "updatedAt": "t"}
        right = {"id": "a", "revision": 9, "updatedBy": "u"}
        self.assertTrue(seed_flow.definitions_match(left, right))

    def test_next_version(self):
        self.assertEqual(seed_flow.next_version([]), "1.0.0")
        self.assertEqual(seed_flow.next_version(["1.0.0", "1.0.2"]), "1.0.3")


class MockAPIHandler(BaseHTTPRequestHandler):
    routes: dict[tuple[str, str], tuple[int, dict]] = {}

    def log_message(self, *_args):
        return

    def do_GET(self):
        self._dispatch("GET")

    def do_POST(self):
        self._dispatch("POST")

    def _dispatch(self, method: str):
        self.rfile.read(int(self.headers.get("Content-Length", "0")))
        path = self.path.split("?", 1)[0]
        status, body = self.routes.get((method, path), (404, {"error": "missing"}))
        payload = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)


class ClientHTTPTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = HTTPServer(("127.0.0.1", 0), MockAPIHandler)
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()
        cls.base = f"http://127.0.0.1:{cls.server.server_address[1]}"

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()
        cls.thread.join(timeout=5)

    def test_login_and_request_data(self):
        MockAPIHandler.routes = {
            ("POST", "/auth/login"): (200, {"data": {}}),
            ("GET", "/api/v1/ping"): (200, {"data": {"ok": True}}),
        }
        client = seed_flow.Client(self.base, None)
        client.login("a@b.c", "secret")
        self.assertEqual(client.request("GET", "/api/v1/ping"), {"ok": True})

    def test_request_raises_api_error(self):
        MockAPIHandler.routes = {("GET", "/fail"): (400, {"data": None, "info": "bad"})}
        client = seed_flow.Client(self.base, None)
        with self.assertRaises(seed_flow.APIError) as ctx:
            client.request("GET", "/fail")
        self.assertEqual(ctx.exception.status, 400)

    def test_get_flow_404(self):
        MockAPIHandler.routes = {
            ("GET", "/api/v1/cowork/definition-get"): (404, {"data": None}),
        }
        client = seed_flow.Client(self.base, None)
        self.assertIsNone(seed_flow.get_flow(client, "ws", "daily-brief"))


class PrepareHelpersTest(unittest.TestCase):
    def test_publish_mcp_creates_asset(self):
        client = mock.Mock()
        client.request.side_effect = [
            [],
            {"id": "asset-1", "name": "seed-mcp-abc", "scope": "workspace", "revision": 0, "releases": []},
            {"id": "asset-1", "scope": "workspace", "revision": 1, "releases": []},
            {},
        ]
        ref = seed_flow.publish_mcp(client, "ws", "https://example.com/mcp")
        self.assertTrue(ref.startswith("mcp/asset-1@"))
        self.assertEqual(client.request.call_count, 4)

    def test_prepare_local_stack_calls_chain(self):
        client = mock.Mock()
        with mock.patch.object(seed_flow, "ensure_llm_gateway") as gw, \
             mock.patch.object(seed_flow, "publish_mcp", return_value="mcp/x@1.0.0") as pub, \
             mock.patch.object(seed_flow, "ensure_environment", return_value="env-9") as env, \
             mock.patch.object(seed_flow, "set_environment_capabilities") as cap:
            out = seed_flow.prepare_local_stack(client, "ws", "env-name", "https://example.com/mcp")
        self.assertEqual(out, ("env-9", "mcp/x@1.0.0"))
        gw.assert_called_once()
        pub.assert_called_once()
        env.assert_called_once()
        cap.assert_called_once_with(client, "ws", "env-9", ["mcp/x@1.0.0"])

    def test_apply_deliver_to_omits_without_bind(self):
        client = mock.Mock()
        desired = {"id": "daily-brief", "deliverTo": {"externalChatId": "oc_x"}}
        out = seed_flow.apply_deliver_to(client, "ws", desired, "oc_x", False)
        self.assertNotIn("deliverTo", out)
        client.request.assert_not_called()

    def test_apply_deliver_to_binds_when_requested(self):
        client = mock.Mock()
        desired = {"id": "daily-brief", "deliverTo": {"externalChatId": "oc_x"}}
        with mock.patch.object(seed_flow, "ensure_chat_binding") as bind:
            out = seed_flow.apply_deliver_to(client, "ws", desired, "oc_x", True)
        self.assertEqual(out["deliverTo"]["externalChatId"], "oc_x")
        bind.assert_called_once_with(client, "ws", "oc_x")


class MainTest(unittest.TestCase):
    def test_main_requires_credentials_pair(self):
        with self.assertRaises(SystemExit):
            seed_flow.main(["--base-url", "http://x", "--workspace", "w", "--definition", str(FLOW_DIR),
                            "--deliver-to", "c", "--model", "m", "--prepare-local", "--email", "a"])

    def test_main_runs_seed_path(self):
        desired = {"id": "daily-brief", "revision": 0}
        args = ["--base-url", "http://x", "--workspace", "ws", "--definition", str(FLOW_DIR),
                "--deliver-to", "oc", "--model", "local::fake-model", "--prepare-local"]
        with mock.patch.object(seed_flow, "Client") as client_cls, \
             mock.patch.object(seed_flow, "resolve_environment_and_capability", return_value=("env", "mcp/a@1")), \
             mock.patch.object(seed_flow, "load_flow_dir", return_value=desired), \
             mock.patch.object(seed_flow, "apply_deliver_to", return_value=desired), \
             mock.patch.object(seed_flow, "seed_flow", return_value={**desired, "revision": 2, "publishedRevision": 2}), \
             mock.patch.object(seed_flow, "definition_check") as check, \
             mock.patch.object(sys, "argv", ["seed-flow.py"] + args):
            client_cls.return_value = mock.Mock()
            code = seed_flow.main(args)
        self.assertEqual(code, 0)
        check.assert_not_called()

    def test_main_with_check_and_token(self):
        desired = {"id": "daily-brief"}
        client = mock.Mock()
        with mock.patch.object(seed_flow, "Client", return_value=client), \
             mock.patch.object(seed_flow, "resolve_environment_and_capability", return_value=("env", "mcp/a@1")), \
             mock.patch.object(seed_flow, "load_flow_dir", return_value=desired), \
             mock.patch.object(seed_flow, "apply_deliver_to", return_value=desired), \
             mock.patch.object(seed_flow, "seed_flow", return_value={"id": "daily-brief", "revision": 1}), \
             mock.patch.object(seed_flow, "definition_check") as check, \
             mock.patch.object(seed_flow, "maybe_create_token", return_value="tok") as tok:
            code = seed_flow.main([
                "--base-url", "http://x", "--workspace", "ws", "--definition", str(FLOW_DIR),
                "--deliver-to", "oc", "--model", "m", "--environment", "env", "--capability", "mcp/a@1",
                "--check", "--create-token",
            ])
        self.assertEqual(code, 0)
        check.assert_called_once()
        tok.assert_called_once()

    def test_maybe_create_token_swallows_404(self):
        client = mock.Mock()
        client.request.side_effect = seed_flow.APIError(404, "missing")
        self.assertIsNone(seed_flow.maybe_create_token(client, "ws", "daily-brief", "n"))


if __name__ == "__main__":
    unittest.main()
