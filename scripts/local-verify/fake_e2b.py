"""本地验证用的标准 E2B 网关替身（兼容 Python 3.9）。

控制面启动时向该端点查询 /sandboxes 与 /templates 并接收沙箱生命周期请求。
"""

import json
import os
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class Handler(BaseHTTPRequestHandler):
    def respond(self, code, payload=None):
        body = b"" if payload is None else json.dumps(payload).encode("utf-8")
        self.send_response(code)
        if payload is not None:
            self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if body:
            self.wfile.write(body)

    def _consume_body(self):
        length = int(self.headers.get("Content-Length") or 0)
        if length:
            self.rfile.read(length)

    def do_GET(self):
        self._consume_body()
        if self.path.startswith("/sandboxes") or self.path.startswith("/templates"):
            self.respond(200, [])
            return
        self.respond(200, {})

    def do_POST(self):
        self._consume_body()
        if self.path == "/sandboxes":
            self.respond(201, {"sandboxID": "sbx-local", "templateID": "fusion-task-e2b", "clientID": "local"})
            return
        self.respond(200, {})

    def do_DELETE(self):
        self._consume_body()
        self.respond(204)

    def log_message(self, *_):
        pass


if __name__ == "__main__":
    ThreadingHTTPServer((os.environ.get("HOST", "127.0.0.1"), int(sys.argv[1])), Handler).serve_forever()
