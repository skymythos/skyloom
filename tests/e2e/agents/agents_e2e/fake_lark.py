"""假的飞书开放平台服务，只用标准库。让控制面在本地验证 Flow 结果投递到飞书群，不连接任何线上飞书。

控制面经 FUSION_LARK_OPEN_BASE_URL 指向本服务。实现控制面用到的接口：
- POST /open-apis/auth/v3/tenant_access_token/internal：换取 tenant_access_token；
- GET  /open-apis/tenant/v2/tenant/query：返回固定租户，保存连接器时用来发现租户；
- GET  /open-apis/bot/v3/info：返回固定机器人；
- POST /open-apis/im/v1/messages 与 /open-apis/im/v1/messages/{id}/reply：记录发出的消息。

测试脚本用 GET /admin/messages（可带 chat_id）读取记录，DELETE /admin/messages 清空。
/admin 在设置了 E2E_LARK_ADMIN_TOKEN 时需要 Authorization: Bearer，所以 Sandbox 中的 agent 不能读取。
"""

import hmac
import json
import os
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

TOKEN = "t-fake-lark"
TENANT = {"name": "Fake Lark Tenant", "tenant_key": "fake-tenant-key"}
BOT = {"app_name": "Fusion Fake Bot", "open_id": "ou_fake_bot", "activate_status": 2}
MESSAGES = "/open-apis/im/v1/messages"
MAX_BODY = 1 << 20


class Outbox:
    """线程安全的已发消息记录。"""

    def __init__(self):
        self.lock = threading.Lock()
        self.items = []

    def add(self, **fields):
        with self.lock:
            record = {"message_id": f"om_fake_{len(self.items) + 1}", **fields}
            self.items.append(record)
            return record

    def list(self, chat_id=""):
        with self.lock:
            return [m for m in self.items if not chat_id or m["chat_id"] == chat_id]

    def clear(self):
        with self.lock:
            self.items.clear()


def message_text(msg_type, content):
    """取出消息文本。post 与 text 取文本字段，其余类型保留原始 content 字符串。"""
    try:
        value = json.loads(content)
    except (TypeError, ValueError):
        return content or ""
    if msg_type == "text":
        return value.get("text", "")
    if msg_type == "post":
        return "\n".join(item.get("text", "") for row in _post_rows(value) for item in row if isinstance(item, dict))
    return content


def _post_rows(value):
    for language in value.values():
        if isinstance(language, dict):
            yield from language.get("content") or []


def record_message(outbox, path, query, body):
    """把一次发消息请求记入 outbox，返回飞书格式的成功响应。"""
    reply_to = ""
    if path != MESSAGES:
        reply_to = path[len(MESSAGES) + 1:].removesuffix("/reply")
    msg_type, content = body.get("msg_type", ""), body.get("content", "")
    chat_id = body.get("receive_id", "") or reply_to
    record = outbox.add(chat_id=chat_id, receive_id_type=query.get("receive_id_type", ""), msg_type=msg_type,
                        content=content, text=message_text(msg_type, content), reply_to=reply_to)
    return {"code": 0, "msg": "success", "data": {"message_id": record["message_id"], "chat_id": chat_id, "msg_type": msg_type}}


def is_message_path(path):
    return path == MESSAGES or path.startswith(MESSAGES + "/") and path.endswith("/reply")


def route(outbox, method, path, query, body, headers):
    """返回 (状态码, JSON)。不涉及 socket，可直接单测。"""
    if method == "POST" and path == "/open-apis/auth/v3/tenant_access_token/internal":
        if not body.get("app_id") or not body.get("app_secret"):
            return 200, {"code": 10003, "msg": "invalid app_id or app_secret"}
        return 200, {"code": 0, "msg": "ok", "tenant_access_token": TOKEN, "expire": 7200}
    if path.startswith("/open-apis/") and headers.get("Authorization") != f"Bearer {TOKEN}":
        return 401, {"code": 99991661, "msg": "missing access token"}
    if method == "GET" and path == "/open-apis/tenant/v2/tenant/query":
        return 200, {"code": 0, "msg": "success", "data": {"tenant": TENANT}}
    if method == "GET" and path == "/open-apis/bot/v3/info":
        return 200, {"code": 0, "msg": "ok", "bot": BOT}
    if method == "POST" and is_message_path(path):
        return 200, record_message(outbox, path, query, body)
    return 404, {"code": 404, "msg": f"fake lark does not implement {method} {path}"}


def admin_route(outbox, method, query):
    if method == "GET":
        return 200, {"messages": outbox.list(query.get("chat_id", ""))}
    outbox.clear()
    return 200, {"messages": []}


def make_handler(outbox, admin_token):
    class Handler(BaseHTTPRequestHandler):
        def reply(self, status, value):
            data = json.dumps(value).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def handle_any(self):
            url = urlparse(self.path)
            query = {key: values[0] for key, values in parse_qs(url.query).items()}
            if url.path == "/healthz":
                return self.reply(200, {"ok": True})
            if url.path == "/admin/messages" and self.command in ("GET", "DELETE"):
                supplied = self.headers.get("Authorization", "")
                if admin_token and not hmac.compare_digest(supplied, f"Bearer {admin_token}"):
                    return self.reply(401, {"error": "unauthorized"})
                return self.reply(*admin_route(outbox, self.command, query))
            length = min(int(self.headers.get("Content-Length") or 0), MAX_BODY)
            try:
                body = json.loads(self.rfile.read(length) or b"{}")
            except ValueError:
                return self.reply(400, {"code": 400, "msg": "invalid json"})
            return self.reply(*route(outbox, self.command, url.path, query, body, self.headers))

        do_GET = do_POST = do_DELETE = handle_any

        def log_message(self, fmt, *args):
            print(f"{self.command} {self.path} -> {args[1]}", flush=True)

    return Handler


def serve(port, admin_token="", outbox=None):
    return ThreadingHTTPServer(("0.0.0.0", port), make_handler(outbox or Outbox(), admin_token))


if __name__ == "__main__":
    serve(int(os.environ.get("PORT", "8080")), os.environ.get("E2E_LARK_ADMIN_TOKEN", "")).serve_forever()
