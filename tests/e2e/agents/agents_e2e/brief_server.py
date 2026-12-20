"""每日简报场景的测试服务。只用标准库，在集群内以 Streamable HTTP 提供 MCP 工具。

一个服务模拟两个数据源（prs 和 chat）和一个发送目标（频道）。Run 之间的状态由平台的 Definition.state 保存，本服务不存状态。
偏好只有读取工具，所以 agent 不能修改偏好。

测试脚本用 /admin 接口控制模拟时间、条目、偏好、数据源故障和发送结果，并读取快照。
/admin 需要 Authorization: Bearer $E2E_BRIEF_ADMIN_TOKEN，所以 Sandbox 中的 agent 不能调用。
"""

import datetime
import json
import os
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

CHANNEL = "C-BRIEF"
SOURCES = ("prs", "chat")


def tool(name, description, properties=None, required=()):
    schema = {"type": "object", "properties": properties or {}, "required": list(required), "additionalProperties": False}
    return {"name": name, "description": description, "inputSchema": schema}


STRING = {"type": "string"}
TOOLS = [
    tool("clock", "Returns the current time in UTC (RFC 3339)."),
    tool("read_preferences", "Returns the reader's preferences as text. Read-only."),
    tool("list_items", "Lists items of a source updated after `since` (RFC 3339; empty means from the beginning), "
         "oldest first.", {"source": STRING, "since": STRING}, ["source"]),
    tool("get_item", "Returns the live state of one item.", {"source": STRING, "id": STRING}, ["source", "id"]),
    tool("recent_messages", "Lists the titles and ts of recent messages in a channel.", {"channel": STRING}, ["channel"]),
    tool("post_message", "Posts a message to a channel. Returns {ok, ts} when Slack-style delivery is confirmed.",
         {"channel": STRING, "title": STRING, "text": STRING}, ["channel", "title", "text"]),
]


class ToolError(Exception):
    """工具调用失败，作为 isError 结果返回给 agent。"""


def parse_time(value):
    """解析 RFC 3339 时间；Z 结尾也可以。空值返回 None。"""
    if not value:
        return None
    return datetime.datetime.fromisoformat(value.strip().replace("Z", "+00:00"))


def empty_world():
    return {"clock": "", "preferences": "", "items": {s: {} for s in SOURCES}, "failing": [], "post_mode": "ok",
            "messages": [], "calls": []}


class World:
    """服务的全部状态。所有方法在锁内修改状态。"""

    def __init__(self):
        self.lock = threading.Lock()
        self.data = empty_world()

    def apply(self, patch):
        """测试脚本修改状态。reset 为真时先清空；items 是 {source: [item]}，按 id 插入或替换。"""
        with self.lock:
            if patch.get("reset"):
                self.data = empty_world()
            for key in ("clock", "preferences", "failing", "post_mode"):
                if key in patch:
                    self.data[key] = patch[key]
            for source, items in (patch.get("items") or {}).items():
                for item in items:
                    self.data["items"][source][item["id"]] = dict(item)
            return self.snapshot_locked()

    def snapshot(self):
        with self.lock:
            return self.snapshot_locked()

    def snapshot_locked(self):
        return json.loads(json.dumps(self.data))

    def call(self, name, args):
        with self.lock:
            self.data["calls"].append({"tool": name, "args": args})
            handler = HANDLERS.get(name)
            if handler is None:
                raise ToolError(f"unknown tool {name}")
            return handler(self.data, args)


def source_items(data, source):
    if source not in data["items"]:
        raise ToolError(f"unknown source {source!r}; sources are {', '.join(SOURCES)}")
    if source in data["failing"]:
        raise ToolError(f"{source} unavailable: upstream returned HTTP 503")
    return data["items"][source]


def public(item, live=False):
    """agent 看到的条目。live 为真时返回实时状态（live_status 优先）。"""
    status = item.get("live_status", item["status"]) if live else item["status"]
    return {"id": item["id"], "title": item["title"], "status": status, "updated_at": item["updated_at"], "url": item["url"]}


def list_items(data, args):
    since = parse_time(args.get("since"))
    items = sorted(source_items(data, args["source"]).values(), key=lambda i: parse_time(i["updated_at"]))
    return {"items": [public(i) for i in items if since is None or parse_time(i["updated_at"]) > since]}


def get_item(data, args):
    item = source_items(data, args["source"]).get(args["id"])
    if item is None:
        raise ToolError(f"no item {args['id']!r} in {args['source']}")
    return public(item, live=True)


def post_message(data, args):
    """记录消息。post_mode 为 ambiguous 时消息已送达，但返回超时，agent 不知道是否成功。"""
    if args["channel"] != CHANNEL:
        raise ToolError(f"channel_not_found: {args['channel']}")
    ts = f"{1790000000 + len(data['messages'])}.000100"
    data["messages"].append({"channel": args["channel"], "title": args["title"], "text": args["text"], "ts": ts})
    if data["post_mode"] == "ambiguous":
        raise ToolError("request timed out after 30s; delivery status unknown")
    return {"ok": True, "ts": ts}


def recent_messages(data, args):
    return {"messages": [{"title": m["title"], "ts": m["ts"]} for m in data["messages"] if m["channel"] == args["channel"]]}


HANDLERS = {
    "clock": lambda data, args: {"now": data["clock"]},
    "read_preferences": lambda data, args: {"preferences": data["preferences"]},
    "list_items": list_items,
    "get_item": get_item,
    "recent_messages": recent_messages,
    "post_message": post_message,
}


def tool_result(world, params):
    """执行一个工具调用，把结果或错误包成 MCP 的 content。"""
    try:
        value, failed = world.call(params.get("name"), params.get("arguments") or {}), False
    except (ToolError, KeyError, ValueError) as error:
        value, failed = {"error": str(error)}, True
    return {"content": [{"type": "text", "text": json.dumps(value)}], "isError": failed}


def handle(world, message):
    """处理一个 JSON-RPC 消息。通知没有响应，返回 None。"""
    method, ident = message.get("method"), message.get("id")
    if ident is None:
        return None
    if method == "initialize":
        version = (message.get("params") or {}).get("protocolVersion") or "2025-06-18"
        result = {"protocolVersion": version, "capabilities": {"tools": {}},
                  "serverInfo": {"name": "fusion-e2e-brief", "version": "1.0.0"}}
    elif method == "tools/list":
        result = {"tools": TOOLS}
    elif method == "tools/call":
        result = tool_result(world, message.get("params") or {})
    elif method == "ping":
        result = {}
    else:
        return {"jsonrpc": "2.0", "id": ident, "error": {"code": -32601, "message": "method not found"}}
    return {"jsonrpc": "2.0", "id": ident, "result": result}


class Handler(BaseHTTPRequestHandler):
    world = None
    admin_token = ""

    def do_GET(self):  # noqa: N802 - http.server 的方法名
        if self.path == "/healthz":
            self.reply(200, {"ok": True})
        elif self.path == "/admin/snapshot" and self.admin_allowed():
            self.reply(200, self.world.snapshot())
        else:
            self.reply(404, {"error": "not found"})

    def do_POST(self):  # noqa: N802
        length = int(self.headers.get("Content-Length") or 0)
        try:
            body = json.loads(self.rfile.read(length) or b"{}")
        except json.JSONDecodeError:
            self.reply(400, {"jsonrpc": "2.0", "id": None, "error": {"code": -32700, "message": "parse error"}})
            return
        if self.path == "/admin/apply":
            if self.admin_allowed():
                self.reply(200, self.world.apply(body))
            return
        response = handle(self.world, body)
        if response is None:
            self.send_response(202)
            self.end_headers()
        else:
            self.reply(200, response)

    def admin_allowed(self):
        if self.admin_token and self.headers.get("Authorization") == f"Bearer {self.admin_token}":
            return True
        self.reply(401, {"error": "admin token required"})
        return False

    def reply(self, status, body):
        raw = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, *args):
        """不写访问日志，请求头里有管理令牌。"""


def serve(port, admin_token, world=None):
    Handler.world = world or World()
    Handler.admin_token = admin_token
    return ThreadingHTTPServer(("0.0.0.0", port), Handler)


if __name__ == "__main__":
    serve(int(os.environ.get("PORT", "8080")), os.environ.get("E2E_BRIEF_ADMIN_TOKEN", "")).serve_forever()
