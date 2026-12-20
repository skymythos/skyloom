"""Fusion Agents e2e 的 HTTP 客户端，只用 Python 标准库。

凭据从 deploy-agents-e2e.sh 写入的 credentials.env 读取。本模块不打印凭据。
"""

import hashlib
import hmac
import http.cookiejar
import json
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid


class APIError(Exception):
    """HTTP 状态不是 2xx 时抛出。"""

    def __init__(self, status, body):
        super().__init__(f"HTTP {status}: {body.get('code', '')} {body.get('info', '')}".strip())
        self.status = status
        self.body = body


def load_credentials(path):
    """读取 KEY='value' 格式的凭据文件。"""
    values = {}
    with open(path, encoding="utf-8") as handle:
        for line in handle:
            name, sep, value = line.strip().partition("=")
            if sep and not name.startswith("#"):
                values[name] = value.strip("'\"")
    return values


class Client:
    """保存登录 cookie，并发送同源请求。"""

    def __init__(self, base_url, opener=None):
        self.base_url = base_url.rstrip("/")
        self.opener = opener or urllib.request.build_opener(
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def login(self, email, password):
        self.request("POST", "/auth/login", {"email": email, "password": password})

    def request(self, method, path, body=None, query=None, idempotency_key=None):
        """发送请求并返回响应信封中的 data。POST 默认带新的 Idempotency-Key。"""
        url = self.base_url + path
        if query:
            url += "?" + urllib.parse.urlencode(query)
        data = None if body is None else json.dumps(body).encode()
        headers = {"Origin": self.base_url, "Content-Type": "application/json"}
        if method == "POST":
            headers["Idempotency-Key"] = idempotency_key or str(uuid.uuid4())
        req = urllib.request.Request(url, data=data, method=method, headers=headers)
        try:
            with self.opener.open(req, timeout=60) as response:
                raw = response.read()
        except urllib.error.HTTPError as error:
            raise APIError(error.code, _decode(error.read())) from None
        return _decode(raw).get("data")


def call(base_url, method, path, token, body=None, query=None, key=None):
    """用 Bearer Token 发送一个请求，不带 cookie。返回 (HTTP 状态, 响应头, 信封)，错误状态也返回。"""
    url = base_url.rstrip("/") + path
    if query:
        url += "?" + urllib.parse.urlencode(query)
    headers = {"Authorization": f"Bearer {token}", "Content-Type": "application/json"}
    if key:
        headers["Idempotency-Key"] = key
    request = urllib.request.Request(url, data=None if body is None else json.dumps(body).encode(), method=method, headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=60) as response:
            return response.status, response.headers, _decode(response.read())
    except urllib.error.HTTPError as error:
        return error.code, error.headers, _decode(error.read())


def _decode(raw):
    try:
        value = json.loads(raw or b"{}")
    except ValueError:
        return {"info": raw[:200].decode(errors="replace")}
    return value if isinstance(value, dict) else {"data": value}


def poll_until(probe, timeout, interval=2.0, clock=time.monotonic, sleep=time.sleep):
    """重复调用 probe，直到它返回真值；超时后抛出 TimeoutError。"""
    deadline = clock() + timeout
    while True:
        value = probe()
        if value:
            return value
        if clock() >= deadline:
            raise TimeoutError(f"条件在 {timeout} 秒内没有满足")
        sleep(interval)


def hmac_sign(secret, body, timestamp=None):
    """返回 Cowork webhook 的签名头：HMAC-SHA256(secret, "<timestamp>." + body)。"""
    timestamp = str(int(time.time()) if timestamp is None else timestamp)
    raw = body if isinstance(body, bytes) else body.encode()
    digest = hmac.new(secret.encode(), timestamp.encode() + b"." + raw, hashlib.sha256).hexdigest()
    return {"X-Cowork-Timestamp": timestamp, "X-Cowork-Signature": digest}
