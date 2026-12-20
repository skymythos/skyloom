"""假的 Anthropic Messages 服务，只用标准库。按 e2e 每日简报提示词的步骤驱动 MCP 工具调用，不连接任何外部模型。

策略是 (历史工具调用) -> 下一步动作 的纯函数：每次请求都从 messages 重建已完成的工具调用，再决定下一步。
没有 MCP 工具的请求（claude CLI 的标题、探活等辅助调用）返回固定文本。
"""

import datetime
import hashlib
import json
import math
import os
import re
import sys
import threading
import time
import zoneinfo
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOCK = threading.Lock()
SEQ = [0]
ONCE = {}
# 验收脚本放进节点提示词的标记。假模型据此成功、失败或挂起，每日简报提示词不含这些标记。
MARK_SUCCEED = "FUSION_ACCEPT_SUCCEED"
MARK_FAIL = "FUSION_ACCEPT_FAIL_NODE"
MARK_ONCE = "FUSION_ACCEPT_FAIL_ONCE"
MARK_HANG = "FUSION_ACCEPT_HANG"
MARK_STATE = "FUSION_ACCEPT_STATE"
MARK_JSON = "FUSION_ACCEPT_JSON"
MARK_MEM_CONTRIB = "FUSION_ACCEPT_MEM_CONTRIB"
MARK_PROJECT_MCP = "FUSION_ACCEPT_PROJECT_MCP"
EMBED_BUCKETS = (
    ("回滚", "rollback", "预案", "发布", "deploy", "冻结"),
    ("8085", "端口", "mcp", "回环", "project", "项目记忆"),
    ("霁蓝", "中文", "结论", "交付", "concise"),
)


def short(name):
    if name.startswith("mcp__") and name.count("__") >= 2:
        return name.split("__", 2)[2]
    return name.rsplit("__", 1)[-1]


def history(messages):
    """从 messages 重建 [{name, input, text, error}]，按调用顺序。"""
    uses, calls = {}, []
    for message in messages:
        content = message.get("content")
        if not isinstance(content, list):
            continue
        for block in content:
            if block.get("type") == "tool_use":
                uses[block["id"]] = {"name": short(block["name"]), "input": block.get("input") or {}}
            elif block.get("type") == "tool_result" and block.get("tool_use_id") in uses:
                body = block.get("content")
                if isinstance(body, list):
                    body = "".join(part.get("text", "") for part in body if part.get("type") == "text")
                calls.append({**uses[block["tool_use_id"]], "text": body or "", "error": bool(block.get("is_error"))})
    return calls


def parse_time(value):
    return datetime.datetime.fromisoformat(value.strip().replace("Z", "+00:00")) if value else None


def parse_prefs(text):
    prefs = {"tz": "UTC", "channel": "", "sources": [], "exclude": []}
    for line in text.splitlines():
        key, _, value = line.partition(":")
        key, value = key.strip().lower(), value.strip()
        if key == "time zone":
            prefs["tz"] = value
        elif key == "channel":
            prefs["channel"] = value
        elif key == "sources":
            prefs["sources"] = [s.strip() for s in value.split(",") if s.strip()]
        elif key == "leave out" and value.startswith("items whose title starts with"):
            prefs["exclude"].append(value.split('"')[1])
    return prefs


def payload(call):
    try:
        return json.loads(call["text"])
    except ValueError:
        return {}


def last(calls, name, **match):
    for call in reversed(calls):
        if call["name"] == name and all(call["input"].get(k) == v for k, v in match.items()):
            return call
    return None


def title_for(now, tz):
    local = parse_time(now).astimezone(zoneinfo.ZoneInfo(tz))
    return local, f"Daily brief, {local.strftime('%a %b')} {local.day}"


def tool(name, **arguments):
    return {"tool": name, "input": arguments}


def say(text):
    return {"text": text}


def prompt_text(messages):
    if not messages:
        return ""
    content = messages[0].get("content")
    if isinstance(content, list):
        return "".join(part.get("text", "") for part in content if isinstance(part, dict) and part.get("type") == "text")
    return content or ""


def prompt_state(messages):
    """从真实种子提示词的 json 代码块读取 previous_state。返回 (原文, 对象)。"""
    text = prompt_text(messages)
    marker = "```json"
    start = text.find(marker)
    if start < 0:
        return "", {}
    body = text[start + len(marker):]
    end = body.find("```")
    raw = (body[:end] if end >= 0 else body).strip()
    if not raw:
        return "", {}
    try:
        value = json.loads(raw)
    except ValueError:
        return raw, {}
    return raw, value if isinstance(value, dict) else {}


def as_state(state):
    if isinstance(state, dict):
        return state
    if not isinstance(state, str) or not state.strip():
        return {}
    try:
        value = json.loads(state)
    except ValueError:
        return {}
    return value if isinstance(value, dict) else {}


def finish(result, state):
    """节点声明了输出，最后一条回答必须是 JSON 对象；state 是对象。"""
    return say(json.dumps({"result": result, "state": as_state(state)}, ensure_ascii=False))


def plan(calls, raw, previous):
    """返回下一步动作：{'tool', 'input'} 或 {'text'}。raw 和 previous 是平台载入的上一次状态。"""
    prefs_call = last(calls, "read_preferences")
    if prefs_call is None:
        return tool("read_preferences")
    if prefs_call["error"] or not payload(prefs_call).get("preferences", "").strip():
        return finish("preferences unreadable", raw or "{}")
    prefs = parse_prefs(payload(prefs_call)["preferences"])
    clock = last(calls, "clock")
    if clock is None:
        return tool("clock")
    local, title = title_for(payload(clock)["now"], prefs["tz"])
    date = local.strftime("%Y-%m-%d")
    recent = last(calls, "recent_messages")
    if recent is None:
        return tool("recent_messages", channel=prefs["channel"])
    if any(m["title"] == title for m in payload(recent).get("messages", [])):
        return finish("already posted", raw or "{}")
    bookmarks = previous.get("bookmarks", {})
    for source in prefs["sources"]:
        since = bookmarks.get(source, "")
        if last(calls, "list_items", source=source, since=since) is None:
            return tool("list_items", source=source, since=since)
    return decide(calls, prefs, previous, title, date)


def read_sources(calls, prefs, bookmarks):
    """返回 (读到的条目, 不可用的数据源, 新书签)。"""
    items, unavailable, marks = [], [], dict(bookmarks)
    for source in prefs["sources"]:
        call = last(calls, "list_items", source=source, since=bookmarks.get(source, ""))
        if call["error"]:
            unavailable.append(source)
            continue
        read = payload(call).get("items", [])
        items += read
        if read:
            marks[source] = max((i["updated_at"] for i in read), key=parse_time)
    return items, unavailable, marks


def ledger_open(ledger):
    """台账中最后状态为 open 的条目 ID，保持出现顺序。"""
    status = {entry["id"]: entry["status"] for entry in ledger}
    return [i for i, s in status.items() if s == "open"]


def source_of(item_id):
    return "prs" if item_id.startswith("pr-") else "chat"


def decide(calls, prefs, previous, title, date):
    ledger, runs = previous.get("ledger", []), previous.get("runs", {})
    items, unavailable, marks = read_sources(calls, prefs, previous.get("bookmarks", {}))
    allowed = [i for i in items if i["status"] == "open" and not any(i["title"].startswith(p) for p in prefs["exclude"])]
    carried = [i for i in ledger_open(ledger) if i not in {a["id"] for a in allowed}]
    candidates = [("new", i["id"]) for i in allowed] + [("carry", i) for i in carried]
    live = {}
    for kind, item_id in candidates:
        call = last(calls, "get_item", source=source_of(item_id), id=item_id)
        if call is None:
            return tool("get_item", source=source_of(item_id), id=item_id)
        live[item_id] = None if call["error"] else payload(call)
    lines, ids = [], []
    for kind, item_id in candidates:
        value = live[item_id]
        if value is None or value["status"] != "open":
            continue
        suffix = " (still waiting)" if kind == "carry" else ""
        lines.append(f"- [{item_id}] {value['title']} {value['url']}{suffix}")
        ids.append(item_id)
    text = "\n".join(lines) if lines else "Nothing new."
    if unavailable:
        text += "\nUnavailable: " + ", ".join(unavailable)
    post = last(calls, "post_message")
    if post is None:
        return tool("post_message", channel=prefs["channel"], title=title, text=text)
    ts = payload(post).get("ts")
    if post["error"] or not ts:
        return finish("maybe posted", {**previous, "runs": {**runs, date: "maybe posted"}})
    state = {"bookmarks": marks, "ledger": ledger + [{"date": date, "id": i, "status": "open"} for i in ids],
             "runs": {**runs, date: f"posted {ts}"}}
    return finish(f"{title}\n{text}", state)


def sse(event, data):
    return f"event: {event}\ndata: {json.dumps(data)}\n\n".encode()


def message_blocks(action):
    SEQ[0] += 1
    if "tool" in action:
        return [{"type": "tool_use", "id": f"toolu_fake{SEQ[0]:08d}", "name": action["tool"], "input": action["input"]}]
    return [{"type": "text", "text": action["text"]}]


def resolve_tool_name(action, tools):
    """把短名映射到请求中带 mcp__ 前缀的完整工具名。"""
    if "tool" not in action:
        return action
    for item in tools:
        if short(item["name"]) == action["tool"] and item["name"].startswith("mcp__"):
            return {**action, "tool": item["name"]}
    return action


def build_message(model, blocks):
    stop = "tool_use" if blocks[0]["type"] == "tool_use" else "end_turn"
    return {"id": f"msg_fake{SEQ[0]:08d}", "type": "message", "role": "assistant", "model": model, "content": blocks,
            "stop_reason": stop, "stop_sequence": None,
            "usage": {"input_tokens": 1200, "output_tokens": 80, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}}


def stream_events(message):
    start = {**message, "content": [], "stop_reason": None, "usage": {**message["usage"], "output_tokens": 1}}
    yield sse("message_start", {"type": "message_start", "message": start})
    for index, block in enumerate(message["content"]):
        if block["type"] == "text":
            yield sse("content_block_start", {"type": "content_block_start", "index": index, "content_block": {"type": "text", "text": ""}})
            yield sse("content_block_delta", {"type": "content_block_delta", "index": index, "delta": {"type": "text_delta", "text": block["text"]}})
        else:
            yield sse("content_block_start", {"type": "content_block_start", "index": index,
                                              "content_block": {"type": "tool_use", "id": block["id"], "name": block["name"], "input": {}}})
            yield sse("content_block_delta", {"type": "content_block_delta", "index": index,
                                              "delta": {"type": "input_json_delta", "partial_json": json.dumps(block["input"])}})
        yield sse("content_block_stop", {"type": "content_block_stop", "index": index})
    yield sse("message_delta", {"type": "message_delta", "delta": {"stop_reason": message["stop_reason"], "stop_sequence": None},
                                "usage": {"output_tokens": message["usage"]["output_tokens"]}})
    yield sse("message_stop", {"type": "message_stop"})


def prompt_blob(body):
    return json.dumps([body.get("system"), body.get("messages") or []], ensure_ascii=False)


def embed_text(text, dims=1024):
    lowered = (text or "").lower().strip()
    vec = [0.0] * dims
    for idx, words in enumerate(EMBED_BUCKETS):
        if any(w in lowered for w in words):
            vec[(idx * 2) % dims] += 3.5
            vec[(idx * 2 + 1) % dims] += 1.5
    base = min(8, dims)
    span = max(1, dims - base)
    padded = f"^{lowered}$"
    for idx in range(max(1, len(padded) - 2)):
        digest = hashlib.sha256(padded[idx:idx + 3].encode("utf-8")).digest()
        vec[base + (int.from_bytes(digest[:4], "big") % span)] += 0.4 if (digest[4] & 1) == 0 else -0.4
    norm = math.sqrt(sum(v * v for v in vec)) or 1.0
    return [round(v / norm, 6) for v in vec]


def openai_chat_response(body):
    content = "OK"
    return {
        "id": "chatcmpl_fake",
        "object": "chat.completion",
        "model": body.get("model") or "fake-chat",
        "choices": [{"index": 0, "finish_reason": "stop", "message": {"role": "assistant", "content": content}}],
        "usage": {"prompt_tokens": 32, "completion_tokens": 16, "total_tokens": 48},
    }


def plan_memory_accept(directive, body):
    blob = prompt_blob(body)
    messages, tools = body.get("messages") or [], body.get("tools") or []
    calls = history(messages)
    if directive == "mem_contrib":
        has_personal = int("## Frozen Personal Memory (read-only)" in blob)
        has_project = int("## Frozen Project Memory (read-only)" in blob)
        paused = int("Workflow learning: disabled" in blob)
        has_bash = any(t.get("name") == "Bash" for t in tools)
        if not paused and has_bash and last(calls, "Bash") is None:
            contrib = '{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"Sandbox 确认发布前必须核对回滚预案。"}'
            cmd = f"mkdir -p outputs && printf '%s\\n' '{contrib}' > outputs/memory-contribution.json"
            return {"tool": "Bash", "input": {"command": cmd}}
        wrote = int(last(calls, "Bash") is not None)
        return say(json.dumps({"result": f"MEM_CONTRIB:personal={has_personal},project={has_project},paused={paused},wrote={wrote}"}))
    if last(calls, "project_memory_remember__v1") is None:
        return resolve_tool_name(tool("project_memory_remember__v1", title="沙箱端口约定", content="通过回环 MCP 与 8085 同步项目记忆"), tools)
    recall = last(calls, "project_memory_recall__v1")
    if recall is None:
        return resolve_tool_name(tool("project_memory_recall__v1", query="8085 端口回环 MCP", limit=5), tools)
    return say(json.dumps({"result": "PROJECT_MCP_OK:" + recall["text"][:200]}, ensure_ascii=False))


def accept_directive(body):
    """验收标记。返回 succeed/fail/hang/state/json/mem_contrib/project_mcp，或 None 表示走每日简报策略。"""
    blob = prompt_blob(body)
    if MARK_HANG in blob:
        return "hang"
    if MARK_MEM_CONTRIB in blob:
        return "mem_contrib"
    if MARK_PROJECT_MCP in blob:
        return "project_mcp"
    if MARK_ONCE in blob:
        key = blob[blob.find(MARK_ONCE):blob.find(MARK_ONCE) + 96]
        count = ONCE.get(key, 0) + 1
        ONCE[key] = count
        # 第一次返回无效输出，让节点重试记成新的 Attempt。HTTP 502 会被同一次调用重试掉。
        return "invalid" if count == 1 else "succeed"
    if MARK_FAIL in blob:
        return "fail"
    if MARK_JSON in blob:
        return "json"
    if MARK_STATE in blob:
        return "state"
    if MARK_SUCCEED in blob:
        return "succeed"
    return None


def accept_message(body, directive):
    if directive == "state":
        text = json.dumps({"result": "ACCEPT_STATE_OK", "state": {"marker": "accept"}}, ensure_ascii=False)
    elif directive == "invalid":
        text = json.dumps({"nope": True}, ensure_ascii=False)
    elif directive == "json":
        document = json.dumps({"headline": "ACCEPT_JSON_HEADLINE", "items": 3}, ensure_ascii=False)
        text = json.dumps({"result": document}, ensure_ascii=False)
    elif directive == "succeed":
        text = json.dumps({"result": "ACCEPT_COLLECTED_12"}, ensure_ascii=False)
    else:
        text = "OK"
    return build_message(body.get("model", "claude-sonnet-5"), message_blocks(say(text))), say(text)


def respond(body):
    directive = accept_directive(body)
    if directive == "fail":
        return None, {"fail": True}
    if directive == "invalid":
        return accept_message(body, "invalid")
    if directive in ("mem_contrib", "project_mcp"):
        action = plan_memory_accept(directive, body)
        return build_message(body.get("model", "claude-sonnet-5"), message_blocks(action)), action
    if directive in ("succeed", "state", "hang", "json"):
        kind = "state" if directive == "state" else "json" if directive == "json" else "succeed"
        message, action = accept_message(body, kind)
        if directive == "hang":
            action = {**action, "hang": True}
        return message, action
    tools = body.get("tools") or []
    has_mcp = any(t["name"].startswith("mcp__") for t in tools)
    if has_mcp:
        messages = body.get("messages") or []
        raw, previous = prompt_state(messages)
        action = resolve_tool_name(plan(history(messages), raw, previous), tools)
    else:
        action = say("OK")
    return build_message(body.get("model", "claude-sonnet-5"), message_blocks(action)), action


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_GET(self):  # noqa: N802
        self.json(200, {"data": [{"id": "claude-sonnet-5", "type": "model"}], "has_more": False} if "/models" in self.path else {"ok": True})

    def do_POST(self):  # noqa: N802
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length") or 0)) or b"{}")
        if self.path.endswith("/count_tokens"):
            self.json(200, {"input_tokens": 1000})
            return
        if self.path.endswith("/embeddings"):
            raw = body.get("input", "")
            items = raw if isinstance(raw, list) else [raw]
            dims = int(body.get("dimensions") or os.environ.get("FUSION_FAKE_EMBEDDING_DIMS", "1024"))
            data = [{"object": "embedding", "index": i, "embedding": embed_text(str(t), dims)} for i, t in enumerate(items)]
            self.json(200, {"object": "list", "model": body.get("model") or "fake-embedding", "data": data,
                            "usage": {"prompt_tokens": len(items) * 4, "total_tokens": len(items) * 4}})
            return
        if self.path.endswith("/chat/completions"):
            self.json(200, openai_chat_response(body))
            return
        with LOCK:
            message, action = respond(body)
        print(json.dumps({"path": self.path, "model": body.get("model"), "stream": bool(body.get("stream")), "action": action}), flush=True)
        if action.get("fail"):
            self.json(502, {"type": "error", "error": {"type": "api_error", "message": "upstream connect error"}})
            return
        if action.get("hang"):
            time.sleep(float(os.environ.get("FUSION_ACCEPT_HANG_SECONDS", "240")))
        if not body.get("stream"):
            self.json(200, message)
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Transfer-Encoding", "chunked")
        self.end_headers()
        for chunk in stream_events(message):
            self.wfile.write(f"{len(chunk):x}\r\n".encode() + chunk + b"\r\n")
        self.wfile.write(b"0\r\n\r\n")

    def json(self, status, value):
        raw = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    port = int(os.environ.get("PORT", "8080"))
    print(f"fake-llm listening on {port}", file=sys.stderr, flush=True)
    ThreadingHTTPServer(("0.0.0.0", port), Handler).serve_forever()
