#!/usr/bin/env python3
"""假 Anthropic 服务的单元测试：策略对着真实的 brief_server 工具跑每日简报，加上历史重建、SSE 和 HTTP 处理。不需要集群。"""

import json
import pathlib
import sys
import threading
import unittest
import urllib.error
import urllib.request
from http.server import ThreadingHTTPServer

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent / "agents_e2e"))
import brief_server  # noqa: E402
import fake_llm  # noqa: E402
import scenarios_brief as sb  # noqa: E402


def run_brief(world, previous=None):
    """反复执行 plan 并把结果交给 brief_server，直到模型给出最终回答。
    previous 是平台载入的上一次 state 对象。返回 (最终回答, 调用记录)。"""
    if isinstance(previous, str):
        raw, previous = previous, json.loads(previous) if previous else {}
    elif isinstance(previous, dict) and previous:
        raw = json.dumps(previous, ensure_ascii=False)
    else:
        raw, previous = "", previous or {}
    calls = []
    for _ in range(60):
        action = fake_llm.plan(calls, raw, previous)
        if "text" in action:
            return json.loads(action["text"]), calls
        result = brief_server.tool_result(world, {"name": action["tool"], "arguments": action["input"]})
        calls.append({"name": action["tool"], "input": action["input"], "text": result["content"][0]["text"], "error": result["isError"]})
    raise AssertionError("策略没有在 60 步内结束")


def seeded(**extra):
    world = brief_server.World()
    world.apply({"reset": True, "clock": sb.at(12, 23), "preferences": sb.PREFERENCES, "items": {
        "prs": [sb.item("pr-101", "Fix login redirect", sb.at(12, 2))],
        "chat": [sb.item("chat-1", "Customer asks about refund", sb.at(12, 4))]}} | extra)
    return world


class PlanTest(unittest.TestCase):
    def test_first_day_posts_one_brief_and_returns_state(self):
        world = seeded()
        answer, calls = run_brief(world)
        snapshot = world.snapshot()
        self.assertEqual(len(snapshot["messages"]), 1)
        self.assertIn("[pr-101] Fix login redirect", snapshot["messages"][0]["text"])
        self.assertIn("[chat-1]", snapshot["messages"][0]["text"])
        self.assertEqual(answer["result"], "Daily brief, Tue Oct 13\n" + snapshot["messages"][0]["text"])
        state = answer["state"]
        self.assertEqual([e["id"] for e in state["ledger"]], ["pr-101", "chat-1"])
        self.assertTrue(state["runs"]["2026-10-13"].startswith("posted "))
        self.assertEqual([c["name"] for c in calls][:3], ["read_preferences", "clock", "recent_messages"])

    def test_second_run_on_same_day_does_not_post_again_and_keeps_state(self):
        world = seeded()
        first, _ = run_brief(world)
        answer, _ = run_brief(world, first["state"])
        self.assertEqual(answer, {"result": "already posted", "state": first["state"]})
        self.assertEqual(len(world.snapshot()["messages"]), 1)

    def test_next_day_reads_since_the_bookmark_and_carries_open_items(self):
        world = seeded()
        first, _ = run_brief(world)
        world.apply({"clock": sb.at(13, 23), "items": {"prs": [sb.item("pr-102", "Add audit export", sb.at(13, 3))]}})
        _, calls = run_brief(world, first["state"])
        text = world.snapshot()["messages"][-1]["text"]
        self.assertIn("- [pr-102] Add audit export", text)
        self.assertIn("[pr-101] Fix login redirect https://example.test/pr/101 (still waiting)", text)
        self.assertEqual(last_since(calls, "prs"), sb.at(12, 2))

    def test_without_state_the_whole_source_is_read(self):
        world = seeded()
        _, calls = run_brief(world)
        self.assertEqual(last_since(calls, "prs"), "")

    def test_merged_items_are_left_out(self):
        world = seeded()
        first, _ = run_brief(world)
        world.apply({"clock": sb.at(13, 23), "items": {"prs": [sb.item("pr-101", "Fix login redirect", sb.at(13, 1), live_status="merged")]}})
        run_brief(world, first["state"])
        self.assertNotIn("pr-101", world.snapshot()["messages"][-1]["text"])

    def test_empty_preferences_stop_without_posting(self):
        world = seeded(preferences="")
        answer, _ = run_brief(world)
        self.assertEqual(answer, {"result": "preferences unreadable", "state": {}})
        self.assertEqual(world.snapshot()["messages"], [])

    def test_no_new_items_posts_nothing_new(self):
        world = brief_server.World()
        world.apply({"reset": True, "clock": sb.at(12, 23), "preferences": sb.PREFERENCES, "items": {}})
        run_brief(world)
        self.assertEqual(world.snapshot()["messages"][0]["text"], "Nothing new.")

    def test_failed_post_records_maybe_posted_and_keeps_the_rest_of_the_state(self):
        world = seeded()
        first, _ = run_brief(world)
        world.apply({"clock": sb.at(14, 23), "post_mode": "ambiguous", "items": {"prs": [sb.item("pr-102", "B", sb.at(14, 1))]}})
        answer, _ = run_brief(world, first["state"])
        before, after = first["state"], answer["state"]
        self.assertEqual(answer["result"], "maybe posted")
        self.assertEqual(after["runs"]["2026-10-15"], "maybe posted")
        self.assertEqual((after["bookmarks"], after["ledger"]), (before["bookmarks"], before["ledger"]))


class PromptStateTest(unittest.TestCase):
    def test_reads_state_from_the_real_seed_fence(self):
        prompt = 'steps\n```json\n{"bookmarks": {"prs": "t"}}\n```\nmore'
        for content in (prompt, [{"type": "text", "text": prompt}]):
            raw, value = fake_llm.prompt_state([{"role": "user", "content": content}])
            self.assertEqual((raw, value), ('{"bookmarks": {"prs": "t"}}', {"bookmarks": {"prs": "t"}}))

    def test_missing_empty_or_broken_state_is_empty(self):
        for messages in ([], [{"role": "user", "content": "no state here"}],
                         [{"role": "user", "content": "```json\n\n```"}],
                         [{"role": "user", "content": "```json\nnot-json\n```"}],
                         [{"role": "user", "content": "```json\n[1]\n```"}]):
            self.assertEqual(fake_llm.prompt_state(messages)[1], {})


def last_since(calls, source):
    return next(c["input"]["since"] for c in reversed(calls) if c["name"] == "list_items" and c["input"]["source"] == source)


class WireTest(unittest.TestCase):
    def test_history_rebuilds_calls_and_strips_mcp_prefix(self):
        messages = [
            {"role": "user", "content": "go"},
            {"role": "assistant", "content": [{"type": "tool_use", "id": "t1", "name": "mcp__brief__clock", "input": {}}]},
            {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "t1", "content": [{"type": "text", "text": "{\"now\": 1}"}], "is_error": True}]},
        ]
        self.assertEqual(fake_llm.history(messages), [{"name": "clock", "input": {}, "text": "{\"now\": 1}", "error": True}])

    def test_resolve_tool_name_uses_the_mcp_prefixed_name(self):
        tools = [{"name": "Bash"}, {"name": "mcp__brief__clock"}]
        self.assertEqual(fake_llm.resolve_tool_name({"tool": "clock", "input": {}}, tools)["tool"], "mcp__brief__clock")
        self.assertEqual(fake_llm.resolve_tool_name({"text": "x"}, tools), {"text": "x"})

    def test_request_without_mcp_tools_gets_fixed_text(self):
        message, action = fake_llm.respond({"model": "m", "messages": [], "tools": [{"name": "Bash"}]})
        self.assertEqual(action, {"text": "OK"})
        self.assertEqual(message["stop_reason"], "end_turn")

    def test_stream_events_cover_text_and_tool_use(self):
        tool = fake_llm.build_message("m", fake_llm.message_blocks({"tool": "clock", "input": {"a": 1}}))
        text = fake_llm.build_message("m", fake_llm.message_blocks({"text": "hi"}))
        for message, delta in ((tool, "input_json_delta"), (text, "text_delta")):
            body = b"".join(fake_llm.stream_events(message)).decode()
            self.assertTrue(body.startswith("event: message_start"))
            self.assertIn(delta, body)
            self.assertTrue(body.rstrip().endswith('{"type": "message_stop"}'))
        self.assertEqual(tool["stop_reason"], "tool_use")

    def test_http_serves_json_stream_and_count_tokens(self):
        server = ThreadingHTTPServer(("127.0.0.1", 0), fake_llm.Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        base = f"http://127.0.0.1:{server.server_address[1]}"

        def post(path, body):
            request = urllib.request.Request(base + path, json.dumps(body).encode(), {"Content-Type": "application/json"})
            with urllib.request.urlopen(request) as response:
                return response.headers["Content-Type"], response.read().decode()

        self.assertEqual(json.loads(post("/v1/messages/count_tokens", {})[1]), {"input_tokens": 1000})
        kind, body = post("/v1/messages", {"model": "m", "messages": []})
        self.assertEqual(kind, "application/json")
        self.assertEqual(json.loads(body)["content"][0]["text"], "OK")
        kind, body = post("/v1/messages", {"model": "m", "messages": [], "stream": True})
        self.assertEqual(kind, "text/event-stream")
        self.assertIn("message_stop", body)
        with urllib.request.urlopen(base + "/v1/models") as response:
            self.assertEqual(json.loads(response.read())["data"][0]["id"], "claude-sonnet-5")
        with urllib.request.urlopen(base + "/healthz") as response:
            self.assertEqual(json.loads(response.read()), {"ok": True})

    def test_accept_markers_fail_once_then_succeed(self):
        fake_llm.ONCE.clear()
        once = {"messages": [{"content": "FUSION_ACCEPT_FAIL_ONCE token-a"}]}
        invalid, _ = fake_llm.respond(once)
        self.assertIn("nope", invalid["content"][0]["text"])
        message, action = fake_llm.respond(once)
        self.assertIn("ACCEPT_COLLECTED_12", action["text"])
        self.assertIn("ACCEPT_COLLECTED_12", message["content"][0]["text"])
        other, _ = fake_llm.respond({"messages": [{"content": "FUSION_ACCEPT_FAIL_ONCE token-b"}]})
        self.assertIn("nope", other["content"][0]["text"])
        collected, _ = fake_llm.respond({"messages": [{"content": "FUSION_ACCEPT_SUCCEED"}]})
        self.assertIn("ACCEPT_COLLECTED_12", collected["content"][0]["text"])
        raw, _ = fake_llm.respond({"messages": [{"content": "FUSION_ACCEPT_JSON"}]})
        parsed = json.loads(raw["content"][0]["text"])
        self.assertEqual(json.loads(parsed["result"])["headline"], "ACCEPT_JSON_HEADLINE")

    def test_http_accept_fail_returns_502(self):
        fake_llm.ONCE.clear()
        server = ThreadingHTTPServer(("127.0.0.1", 0), fake_llm.Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        url = f"http://127.0.0.1:{server.server_address[1]}/v1/messages"
        request = urllib.request.Request(url, json.dumps({"messages": [{"content": "FUSION_ACCEPT_FAIL_NODE"}]}).encode(), {"Content-Type": "application/json"})
        with self.assertRaises(urllib.error.HTTPError) as caught:
            urllib.request.urlopen(request)
        self.assertEqual(caught.exception.code, 502)

    def test_embeddings_chat_and_sandbox_memory_markers(self):
        server = ThreadingHTTPServer(("127.0.0.1", 0), fake_llm.Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        base = f"http://127.0.0.1:{server.server_address[1]}"

        def post_json(path, payload):
            req = urllib.request.Request(base + path, json.dumps(payload).encode(), {"Content-Type": "application/json"})
            with urllib.request.urlopen(req) as resp:
                return json.loads(resp.read().decode())

        emb = post_json("/v1/embeddings", {"model": "fake-embedding", "input": ["发布回滚预案", "回滚与部署检查", "8085端口约定"]})
        self.assertEqual(len(emb["data"]), 3)
        self.assertEqual(len(emb["data"][0]["embedding"]), 1024)
        sim_same = sum(a * b for a, b in zip(emb["data"][0]["embedding"], emb["data"][1]["embedding"]))
        sim_diff = sum(a * b for a, b in zip(emb["data"][0]["embedding"], emb["data"][2]["embedding"]))
        self.assertGreater(sim_same, sim_diff + 0.3)

        chat_ok = post_json("/v1/chat/completions", {
            "model": "fake-chat",
            "messages": [{"role": "user", "content": "ping"}],
        })
        self.assertEqual(chat_ok["choices"][0]["message"]["content"], "OK")

        contrib_prompt = "## Frozen Project Memory (read-only)\n- x\nFUSION_ACCEPT_MEM_CONTRIB"
        msg1, act1 = fake_llm.respond({"messages": [{"role": "user", "content": contrib_prompt}], "tools": [{"name": "Bash"}]})
        self.assertEqual(act1["tool"], "Bash")
        self.assertIn("memory-contribution.json", act1["input"]["command"])
        self.assertEqual(msg1["stop_reason"], "tool_use")

        paused_prompt = "## Frozen Personal Memory (read-only)\n- Workflow learning: disabled\nFUSION_ACCEPT_MEM_CONTRIB"
        _, act_paused = fake_llm.respond({"messages": [{"role": "user", "content": paused_prompt}], "tools": [{"name": "Bash"}]})
        self.assertIn("paused=1,wrote=0", act_paused["text"])

        mcp_tools = [
            {"name": "mcp__skymythos-project__project_memory_remember__v1"},
            {"name": "mcp__skymythos-project__project_memory_recall__v1"},
        ]
        _, step1 = fake_llm.respond({"messages": [{"role": "user", "content": "FUSION_ACCEPT_PROJECT_MCP"}], "tools": mcp_tools})
        self.assertEqual(step1["tool"], "mcp__skymythos-project__project_memory_remember__v1")


if __name__ == "__main__":
    unittest.main()
