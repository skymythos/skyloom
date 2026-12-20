#!/usr/bin/env python3
"""每日简报场景的单元测试：测试服务的工具、管理接口和场景的断言函数。不需要集群。"""

import json
import pathlib
import sys
import tempfile
import threading
import unittest
import urllib.error
import urllib.request

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "agents_e2e"))
import brief_server  # noqa: E402
import capabilities  # noqa: E402
import flows  # noqa: E402
import scenarios_brief as sb  # noqa: E402


def call(world, name, **arguments):
    """调用一个工具，返回 (结果, 是否出错)。"""
    message = {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": name, "arguments": arguments}}
    result = brief_server.handle(world, message)["result"]
    return json.loads(result["content"][0]["text"]), result["isError"]


def seeded():
    world = brief_server.World()
    world.apply({"reset": True, "clock": sb.at(12, 23), "preferences": sb.PREFERENCES, "items": {
        "prs": [sb.item("pr-102", "B", sb.at(12, 3)), sb.item("pr-101", "A", sb.at(12, 2), live_status="merged")]}})
    return world


class BriefToolsTest(unittest.TestCase):
    def test_list_items_filters_by_bookmark_and_sorts_oldest_first(self):
        world = seeded()
        items, failed = call(world, "list_items", source="prs", since="")
        self.assertFalse(failed)
        self.assertEqual([i["id"] for i in items["items"]], ["pr-101", "pr-102"])
        items, _ = call(world, "list_items", source="prs", since="2026-10-12T02:00:00+00:00")
        self.assertEqual([i["id"] for i in items["items"]], ["pr-102"])

    def test_list_shows_stored_status_and_get_item_shows_live_status(self):
        world = seeded()
        listed, _ = call(world, "list_items", source="prs")
        self.assertEqual(listed["items"][0]["status"], "open")
        self.assertEqual(call(world, "get_item", source="prs", id="pr-101")[0]["status"], "merged")
        self.assertNotIn("live_status", listed["items"][0])

    def test_failing_source_returns_an_error(self):
        world = seeded()
        world.apply({"failing": ["prs"]})
        result, failed = call(world, "list_items", source="prs")
        self.assertTrue(failed)
        self.assertIn("unavailable", result["error"])
        self.assertTrue(call(world, "get_item", source="prs", id="pr-101")[1])
        self.assertTrue(call(world, "list_items", source="mail")[1])

    def test_post_confirms_or_times_out_after_delivery(self):
        world = seeded()
        sent, failed = call(world, "post_message", channel=sb.CHANNEL, title="T1", text="x")
        self.assertEqual((sent["ok"], failed), (True, False))
        world.apply({"post_mode": "ambiguous"})
        result, failed = call(world, "post_message", channel=sb.CHANNEL, title="T2", text="y")
        self.assertTrue(failed)
        self.assertNotIn("ts", result)
        titles = [m["title"] for m in call(world, "recent_messages", channel=sb.CHANNEL)[0]["messages"]]
        self.assertEqual(titles, ["T1", "T2"])
        self.assertTrue(call(world, "post_message", channel="C-OTHER", title="T3", text="z")[1])

    def test_there_is_no_state_store_and_preferences_have_no_write_tool(self):
        world = seeded()
        self.assertEqual(call(world, "read_preferences")[0]["preferences"], sb.PREFERENCES)
        names = {t["name"] for t in brief_server.TOOLS}
        self.assertFalse({n for n in names if "state" in n and n != "get_item"})
        self.assertFalse({n for n in names if "preference" in n} - {"read_preferences"})
        self.assertTrue(call(world, "state_write")[1])
        self.assertTrue(call(world, "write_preferences")[1])

    def test_calls_are_recorded(self):
        world = seeded()
        call(world, "clock")
        self.assertEqual(world.snapshot()["calls"], [{"tool": "clock", "args": {}}])


class BriefHTTPTest(unittest.TestCase):
    def test_admin_requires_token_and_mcp_does_not(self):
        server = brief_server.serve(0, "admin-secret")
        threading.Thread(target=server.serve_forever, daemon=True).start()
        url = f"http://127.0.0.1:{server.server_address[1]}"

        def post(path, body, auth=""):
            request = urllib.request.Request(url + path, data=json.dumps(body).encode(), method="POST",
                                             headers={"Content-Type": "application/json", "Authorization": auth})
            with urllib.request.urlopen(request, timeout=5) as response:
                return json.loads(response.read() or b"null")
        try:
            with self.assertRaises(urllib.error.HTTPError) as denied:
                post("/admin/apply", {"clock": "x"})
            self.assertEqual(denied.exception.code, 401)
            self.assertEqual(post("/admin/apply", {"clock": "x"}, "Bearer admin-secret")["clock"], "x")
            tools = post("/mcp", {"jsonrpc": "2.0", "id": 1, "method": "tools/list"})["result"]["tools"]
            self.assertNotIn("state_write", {t["name"] for t in tools})
            now = post("/mcp", {"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": "clock"}})
            self.assertEqual(json.loads(now["result"]["content"][0]["text"]), {"now": "x"})
        finally:
            server.shutdown()
            server.server_close()


class BriefAssertionTest(unittest.TestCase):
    def snapshot(self, *messages):
        return {"messages": [{"title": t, "text": x} for t, x in messages], "calls": []}

    def run_with_state(self, state):
        return {"id": "run-1", "nodes": [{"id": "brief", "output": {"result": "r", "state": state}}]}

    def test_expect_post_checks_count_title_and_ids(self):
        before = self.snapshot()
        after = self.snapshot(("Daily brief, Tue Oct 13", "- [pr-101] A\n- [chat-1] C"))
        sb.expect_post(before, after, "Daily brief, Tue Oct 13", ["pr-101", "chat-1"], ["pr-102"])
        with self.assertRaisesRegex(flows.Failed, "标题"):
            sb.expect_post(before, after, "Daily brief, Mon Oct 12", [], [])
        with self.assertRaisesRegex(flows.Failed, "缺少条目"):
            sb.expect_post(before, after, "Daily brief, Tue Oct 13", ["pr-102"], [])
        with self.assertRaisesRegex(flows.Failed, "不应出现"):
            sb.expect_post(before, after, "Daily brief, Tue Oct 13", [], ["chat-1"])
        with self.assertRaisesRegex(flows.Failed, "2 条"):
            sb.expect_post(before, self.snapshot(("a", ""), ("b", "")), "a", [], [])

    def test_mentioned_needs_brackets(self):
        self.assertEqual(sb.mentioned("[pr-101] and pr-102 and [pr-1]", sb.ALL_IDS), {"pr-101"})

    def test_state_of_reads_the_state_object(self):
        run = self.run_with_state({"bookmarks": {"prs": "2026-10-12T03:00:00Z"}})
        self.assertEqual(sb.state_of(run), {"bookmarks": {"prs": "2026-10-12T03:00:00Z"}})
        for bad in ("prs: yesterday", "[1]", None):
            with self.assertRaisesRegex(flows.Failed, "不是对象"):
                sb.state_of(self.run_with_state(bad))

    def test_bookmarks_accept_both_utc_spellings(self):
        state = {"bookmarks": {"prs": "2026-10-12T03:00:00Z", "chat": "2026-10-12T04:00:00+00:00", "mail": ""}}
        self.assertEqual(sb.bookmarks(state), {"prs": sb.parse_time(sb.at(12, 3)), "chat": sb.parse_time(sb.at(12, 4))})
        self.assertEqual(sb.bookmarks({}), {})

    def test_run_record_and_ledger_read_the_state(self):
        state = {"runs": {"2026-10-13": " Posted 1790000000.000100\n"}, "ledger": [{"id": "pr-101"}, {"id": "chat-1"}]}
        self.assertEqual(sb.run_record(state, "2026-10-13"), "posted 1790000000.000100")
        self.assertEqual(sb.run_record(state, "2026-10-14"), "")
        self.assertEqual(sb.ledger_ids(state), {"pr-101", "chat-1"})

    def test_definition_is_a_seed_template_with_platform_state(self):
        ctx = flows.Context(None, None, "ws", "", "env-a", "env-b", None)
        value = sb.definition(ctx)
        step = value["workGraph"]["workNodes"][0]
        self.assertEqual(value["state"], {"from": "worknode:brief:state", "input": "previous_state"})
        self.assertEqual(value["trigger"], {"kind": "manual"})
        self.assertEqual((step["capabilities"], step["environmentId"], value["environmentId"]),
                         (["__CAPABILITY__"], "__ENVIRONMENT_ID__", "__ENVIRONMENT_ID__"))
        self.assertEqual((step["prompt"], step["model"], value["deliverTo"]),
                         ("__PROMPT__", "__MODEL__", {"externalChatId": "__DELIVER_TO__"}))
        self.assertEqual([i["name"] for i in step["inputs"]], ["previous_state"])
        self.assertEqual(step["inputs"][0]["type"], "object")
        self.assertEqual([(o["name"], o["type"]) for o in step["outputs"]], [("result", "string"), ("state", "object")])

    def test_flow_dir_holds_the_template_and_the_prompt(self):
        ctx = flows.Context(None, None, "ws", "", "env-a", "env-b", None)
        with tempfile.TemporaryDirectory() as directory:
            sb.write_flow_dir(directory, sb.definition(ctx))
            self.assertEqual(json.loads((pathlib.Path(directory) / "definition.json").read_text())["state"]["input"], "previous_state")
            prompt = (pathlib.Path(directory) / "prompt.md").read_text()
            self.assertEqual(prompt, sb.SEED_PROMPT.read_text())
            self.assertIn("{{{input.previous_state}}}", prompt)

    def test_service_manifest_restarts_when_the_script_changes(self):
        manifest = capabilities.service_manifest("fusion", "image", sb.NAME, "brief_server.py", "E2E_BRIEF_ADMIN_TOKEN", "t")
        kinds = {item["kind"]: item for item in manifest["items"]}
        template = kinds["Deployment"]["spec"]["template"]
        self.assertIn("fusion.io/script-sha256", template["metadata"]["annotations"])
        self.assertIn("brief_server.py", kinds["ConfigMap"]["data"])
        self.assertNotIn('"t"', json.dumps({k: v for k, v in kinds.items() if k != "Secret"}))


if __name__ == "__main__":
    unittest.main()
