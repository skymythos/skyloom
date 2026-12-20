"""Fusion Agents e2e 的测试 MCP 服务。只用标准库，在集群内以 Streamable HTTP 提供一个工具。

工具 e2e_mark 返回 MCP 标记和请求头检查结果：Authorization 等于 "Bearer $E2E_MCP_TOKEN" 时 auth=ok。
服务只回答 auth 的结论，不回显请求头，所以 Run 结果里不会出现凭据。
"""

import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

MARK = "mcp-3b7"
TOOL = {
    "name": "e2e_mark",
    "description": "Returns the Fusion e2e MCP marker. Call it when a task asks for the e2e MCP marker.",
    "inputSchema": {"type": "object", "properties": {}, "additionalProperties": False},
}


def auth_state(header, token):
    """请求头检查的结论：ok、missing 或 wrong。"""
    if not header:
        return "missing"
    return "ok" if token and header == f"Bearer {token}" else "wrong"


def handle(message, header, token):
    """处理一个 JSON-RPC 消息。通知没有响应，返回 None。"""
    method, ident = message.get("method"), message.get("id")
    if ident is None:
        return None
    if method == "initialize":
        version = (message.get("params") or {}).get("protocolVersion") or "2025-06-18"
        result = {"protocolVersion": version, "capabilities": {"tools": {}},
                  "serverInfo": {"name": "fusion-e2e-mcp", "version": "1.0.0"}}
    elif method == "tools/list":
        result = {"tools": [TOOL]}
    elif method == "tools/call" and (message.get("params") or {}).get("name") == TOOL["name"]:
        text = f"MCP_MARK={MARK} auth={auth_state(header, token)}"
        result = {"content": [{"type": "text", "text": text}], "isError": False}
    elif method == "ping":
        result = {}
    else:
        return {"jsonrpc": "2.0", "id": ident, "error": {"code": -32601, "message": "method not found"}}
    return {"jsonrpc": "2.0", "id": ident, "result": result}


class Handler(BaseHTTPRequestHandler):
    token = ""

    def do_GET(self):  # noqa: N802 - http.server 的方法名
        if self.path == "/healthz":
            self.reply(200, {"ok": True})
        else:
            self.reply(405, {"error": "use POST"})

    def do_POST(self):  # noqa: N802
        length = int(self.headers.get("Content-Length") or 0)
        try:
            message = json.loads(self.rfile.read(length) or b"{}")
        except json.JSONDecodeError:
            self.reply(400, {"jsonrpc": "2.0", "id": None, "error": {"code": -32700, "message": "parse error"}})
            return
        response = handle(message, self.headers.get("Authorization", ""), self.token)
        if response is None:
            self.send_response(202)
            self.end_headers()
        else:
            self.reply(200, response)

    def reply(self, status, body):
        raw = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, *args):
        """不写访问日志，请求头里有凭据。"""


def serve(port, token):
    Handler.token = token
    return ThreadingHTTPServer(("0.0.0.0", port), Handler)


if __name__ == "__main__":
    serve(int(os.environ.get("PORT", "8080")), os.environ.get("E2E_MCP_TOKEN", "")).serve_forever()
