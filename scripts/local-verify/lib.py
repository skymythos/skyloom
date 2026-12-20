"""本地验证脚本共用的 HTTP 客户端，只用 Python 标准库。

登录后 session cookie 保存在状态目录的 session.cookies（Netscape 格式），curl 与浏览器脚本共用。
"""

import hashlib
import hmac
import http.cookiejar
import json
import os
import pathlib
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

REPO = pathlib.Path(__file__).resolve().parents[2]
STATE = pathlib.Path(os.environ.get("FUSION_LOCAL_VERIFY_DIR", REPO / ".fusion" / "local-verify"))
BASE_URL = f"http://127.0.0.1:{os.environ.get('FUSION_LOCAL_VERIFY_PORT', '8080')}"
SETUP_TOKEN = "local-verify-setup-token"
ADMIN_EMAIL = "admin@fusion-local.test"
ADMIN_PASSWORD = "local-verify-pass-123"
COOKIE_FILE = STATE / "session.cookies"


class APIError(Exception):
    def __init__(self, status, body):
        super().__init__(f"HTTP {status}: {body}")
        self.status = status
        self.body = body


class Client:
    def __init__(self, base_url=BASE_URL, cookie_file=None):
        self.base_url = base_url.rstrip("/")
        self.cookie_file = pathlib.Path(cookie_file) if cookie_file else COOKIE_FILE
        self.cookie_file.parent.mkdir(parents=True, exist_ok=True)
        self.jar = http.cookiejar.MozillaCookieJar(str(self.cookie_file))
        if self.cookie_file.exists():
            self.jar.load(ignore_discard=True, ignore_expires=True)
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))

    def send(self, method, path, body=None, query=None, key=None, raw=False):
        """发送请求。命令类 POST 自动带 Origin 和 Idempotency-Key。返回信封中的 data；raw 时返回 (状态, 解码后的 JSON)。"""
        url = self.base_url + path + ("?" + urllib.parse.urlencode(query) if query else "")
        headers = {"Origin": self.base_url, "Content-Type": "application/json"}
        if method != "GET":
            headers["Idempotency-Key"] = key or str(uuid.uuid4())
        data = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(url, data=data, method=method, headers=headers)
        try:
            with self.opener.open(request, timeout=60) as response:
                status, payload = response.status, response.read()
        except urllib.error.HTTPError as error:
            status, payload = error.code, error.read()
            if not raw:
                raise APIError(status, payload.decode(errors="replace")) from None
        value = json.loads(payload) if payload else {}
        return (status, value) if raw else value.get("data")

    def login(self, email=None, password=None):
        """登录管理员；系统还没有用户时先用 setup token 创建。cookie 写入 cookie 文件。"""
        email = email or ADMIN_EMAIL
        password = password or ADMIN_PASSWORD
        if self.send("GET", "/auth/setup", raw=True)[1].get("available"):
            self.send("POST", "/auth/setup", {"token": SETUP_TOKEN, "email": email, "displayName": "Local Admin",
                                              "password": password, "organizationName": "Fusion Local",
                                              "organizationSlug": "fusion-local"})
        self.send("POST", "/auth/login", {"email": email, "password": password})
        self.jar.save(ignore_discard=True, ignore_expires=True)

    def workspace_id(self):
        me = self.send("GET", "/api/v1/auth/me")
        return next(m["workspaceId"] for m in me["workspaceMemberships"] if m["workspacePublic"])


def ensure_local_webhook_address(api):
    """通过平台 API 填写本地公网地址，保留管理员已配置的非空地址。"""
    current = api.send("GET", "/api/v1/connector-events/service")
    if current["publicBaseUrl"] and current["consolePublicBaseUrl"]:
        return
    port = os.environ.get("FUSION_LOCAL_VERIFY_WEBHOOK_PORT", "8081")
    api.send("POST", "/api/v1/connector-events/service", {
        "publicBaseUrl": current["publicBaseUrl"] or f"http://127.0.0.1:{port}",
        "consolePublicBaseUrl": current["consolePublicBaseUrl"] or BASE_URL,
        "expectedRevision": current["revision"]})


def hmac_headers(secret, body, timestamp=None):
    """Webhook 签名头：HMAC-SHA256(secret, "<timestamp>." + body)。"""
    stamp = str(int(time.time()) if timestamp is None else timestamp)
    digest = hmac.new(secret.encode(), stamp.encode() + b"." + body, hashlib.sha256).hexdigest()
    return {"X-Cowork-Timestamp": stamp, "X-Cowork-Signature": digest}
