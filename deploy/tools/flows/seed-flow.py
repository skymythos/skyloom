#!/usr/bin/env python3
"""将 tests/e2e/agents/fixtures/* 定义种子写入 Fusion（definition-save + definition-publish）。

使用 Cookie 会话调用 cowork API；内容未变时跳过保存与发布，不产生新 revision。
"""

from __future__ import annotations

import argparse
import copy
import hashlib
import http.cookiejar
import json
import pathlib
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
import uuid

PLACEHOLDER_PROMPT = "__PROMPT__"
PLACEHOLDER_ENV = "__ENVIRONMENT_ID__"
PLACEHOLDER_DELIVER = "__DELIVER_TO__"
PLACEHOLDER_CAPABILITY = "__CAPABILITY__"
PLACEHOLDER_MODEL = "__MODEL__"
READONLY_KEYS = frozenset({"revision", "updatedAt", "updatedBy", "paused", "publishedRevision"})
LOCAL_GATEWAY = {
    "id": "local",
    "name": "Local Fake",
    "baseUrl": "http://127.0.0.1:19001",
    "protocols": ["anthropic-messages"],
    "models": [
        {
            "logicalName": "fake-model",
            "providerId": "local",
            "modelId": "fake-model",
            "protocol": "anthropic-messages",
            "pricing": {"inputUsdPerMillion": 1, "outputUsdPerMillion": 2},
        }
    ],
    "revision": 0,
}
LOCAL_DEFAULT_MODEL = "local::fake-model"
LOCAL_DEFAULT_MCP_URL = "https://example.com/mcp"
MARKETPLACE = "/api/v1/marketplace/"
SEMVER = re.compile(r"^(\d+)\.(\d+)\.(\d+)$")


class APIError(Exception):
    def __init__(self, status: int, body: str):
        super().__init__(f"HTTP {status}: {body}")
        self.status = status
        self.body = body


class Client:
    def __init__(self, base_url: str, cookie_file: pathlib.Path | None):
        self.base_url = base_url.rstrip("/")
        self.jar = http.cookiejar.MozillaCookieJar(str(cookie_file)) if cookie_file else http.cookiejar.CookieJar()
        if cookie_file and cookie_file.exists():
            self.jar.load(ignore_discard=True, ignore_expires=True)
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))

    def save_cookies(self, cookie_file: pathlib.Path | None) -> None:
        if cookie_file and isinstance(self.jar, http.cookiejar.MozillaCookieJar):
            cookie_file.parent.mkdir(parents=True, exist_ok=True)
            self.jar.save(ignore_discard=True, ignore_expires=True)

    def request(self, method: str, path: str, body: dict | None = None, query: dict | None = None,
                idempotency_key: str | None = None, raw: bool = False):
        url = self.base_url + path
        if query:
            url += "?" + urllib.parse.urlencode(query)
        headers = {"Origin": self.base_url, "Content-Type": "application/json"}
        if method != "GET":
            headers["Idempotency-Key"] = idempotency_key or str(uuid.uuid4())
        data = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(url, data=data, method=method, headers=headers)
        try:
            with self.opener.open(request, timeout=120) as response:
                status, payload = response.status, response.read()
        except urllib.error.HTTPError as error:
            status, payload = error.code, error.read()
            if not raw:
                raise APIError(status, payload.decode(errors="replace")) from None
        decoded = json.loads(payload) if payload else {}
        if raw:
            return status, decoded
        if status >= 400:
            raise APIError(status, payload.decode(errors="replace"))
        return decoded.get("data")

    def login(self, email: str, password: str) -> None:
        self.request("POST", "/auth/login", {"email": email, "password": password})


def load_flow_dir(flow_dir: pathlib.Path, deliver_to: str, environment_id: str, capability: str, model: str) -> dict:
    definition_path = flow_dir / "definition.json"
    prompt_path = flow_dir / "prompt.md"
    if not definition_path.is_file() or not prompt_path.is_file():
        raise SystemExit(f"缺少 definition.json 或 prompt.md：{flow_dir}")
    template = json.loads(definition_path.read_text(encoding="utf-8"))
    prompt = prompt_path.read_text(encoding="utf-8").strip()
    raw = json.dumps(template)
    raw = raw.replace(PLACEHOLDER_PROMPT, json.dumps(prompt)[1:-1])
    raw = raw.replace(PLACEHOLDER_ENV, environment_id)
    raw = raw.replace(PLACEHOLDER_DELIVER, deliver_to)
    raw = raw.replace(PLACEHOLDER_CAPABILITY, capability)
    raw = raw.replace(PLACEHOLDER_MODEL, model)
    return json.loads(raw)


def normalize_definition(defn: dict) -> dict:
    value = copy.deepcopy(defn)
    for key in READONLY_KEYS:
        value.pop(key, None)
    return value


def definitions_match(left: dict, right: dict) -> bool:
    return normalize_definition(left) == normalize_definition(right)


def merge_workspace(defn: dict, workspace_id: str) -> dict:
    value = copy.deepcopy(defn)
    value["workspaceId"] = workspace_id
    return value


def get_flow(client: Client, workspace_id: str, definition_id: str) -> dict | None:
    status, body = client.request(
        "GET", "/api/v1/cowork/definition-get",
        query={"workspaceId": workspace_id, "definitionId": definition_id},
        raw=True,
    )
    if status == 404:
        return None
    if status != 200:
        raise APIError(status, json.dumps(body))
    return body.get("data")


def seed_flow(client: Client, workspace_id: str, desired: dict) -> dict:
    """保存并发布；内容已与已发布版本一致时跳过。返回最终 Flow 记录。"""
    definition_id = desired["id"]
    current = get_flow(client, workspace_id, definition_id)
    wanted = merge_workspace(desired, workspace_id)
    if current and definitions_match(wanted, current):
        published = current.get("publishedRevision")
        revision = current.get("revision")
        if published is not None and published == revision:
            print(f"已是最新：{definition_id} revision={revision}（未写入）", file=sys.stderr)
            return current
        if published is not None and published != revision:
            published_body = client.request(
                "POST", "/api/v1/cowork/definition-publish",
                {"workspaceId": workspace_id, "definitionId": definition_id, "expectedRevision": revision},
            )
            record = {**current, **published_body.get("definition", {})}
            record["publishedRevision"] = published_body["definition"]["revision"]
            print(f"已发布：{definition_id} revision={record['revision']}", file=sys.stderr)
            return record

    if current:
        expected = current["revision"]
        body = merge_workspace(desired, workspace_id)
        body["revision"] = expected
        saved = client.request(
            "POST", "/api/v1/cowork/definition-save",
            {"workspaceId": workspace_id, "definition": body, "expectedRevision": expected},
        )
    else:
        body = merge_workspace(desired, workspace_id)
        body["revision"] = 0
        saved = client.request(
            "POST", "/api/v1/cowork/definition-save",
            {"workspaceId": workspace_id, "definition": body, "expectedRevision": 0},
        )

    published_revision = saved.get("publishedRevision")
    draft_revision = saved["revision"]
    if published_revision == draft_revision:
        print(f"已发布：{definition_id} revision={draft_revision}", file=sys.stderr)
        return saved

    published = client.request(
        "POST", "/api/v1/cowork/definition-publish",
        {"workspaceId": workspace_id, "definitionId": definition_id, "expectedRevision": draft_revision},
    )
    record = {**saved, **published.get("definition", {})}
    record["publishedRevision"] = published["definition"]["revision"]
    print(f"已发布：{definition_id} revision={record['revision']}", file=sys.stderr)
    return record


def definition_check(client: Client, workspace_id: str, defn: dict) -> None:
    client.request(
        "POST", "/api/v1/cowork/definition-check",
        {"workspaceId": workspace_id, "definition": merge_workspace(defn, workspace_id)},
    )


def maybe_create_token(client: Client, workspace_id: str, definition_id: str, name: str) -> str | None:
    try:
        created = client.request(
            "POST", "/api/v1/openapi-keys/create",
            {
                "workspaceId": workspace_id,
                "name": name,
                "expiresInDays": 90,
                "grants": [
                    {"scope": "automation:runs:create", "resourceType": "automation_flow", "resourceIds": [definition_id]},
                    {"scope": "automation:runs:read", "resourceType": "automation_flow", "resourceIds": [definition_id]},
                ],
            },
        )
    except APIError as error:
        if error.status in (404, 501):
            print(
                "警告：openapi-keys/create 不可用；已跳过 --create-token",
                file=sys.stderr,
            )
            return None
        raise
    token = created.get("token")
    if token:
        print(token)
    return token


def next_version(versions: list[str]) -> str:
    parsed = [tuple(int(part) for part in m.groups()) for m in map(SEMVER.match, versions) if m]
    if not parsed:
        return "1.0.0"
    major, minor, patch = max(parsed)
    return f"{major}.{minor}.{patch + 1}"


def mcp_name(url: str, headers: dict | None) -> str:
    digest = hashlib.sha256(repr((url, sorted((headers or {}).items()))).encode()).hexdigest()
    return "seed-mcp-" + digest[:10]


def mcp_content(name: str, url: str, headers: dict | None) -> dict:
    server = {"url": url}
    if headers:
        server["headers"] = dict(headers)
    return {"mcpServers": {name: server}}


def publish_mcp(client: Client, workspace_id: str, url: str, headers: dict | None = None) -> str:
    """发布远程 MCP 资产，返回能力引用 mcp/<id>@<version>。"""
    name = mcp_name(url, headers)
    content = mcp_content(name, url, headers)
    assets = client.request(
        "GET", MARKETPLACE + "asset-list",
        query={"scope": "workspace", "workspaceId": workspace_id, "kind": "mcp", "page": 1, "size": 100},
    ) or []
    asset = next((a for a in assets if a.get("name") == name and not a.get("registryCapabilityId")), None)
    if asset is None:
        asset = client.request(
            "POST", MARKETPLACE + "asset-create",
            {"kind": "mcp", "name": name, "displayName": name, "content": content,
             "scope": "workspace", "workspaceId": workspace_id},
        )
    releases = asset.get("releases") or []
    latest = next((r for r in releases if r["version"] == asset.get("latestVersion")), releases[-1] if releases else None)
    if latest and latest.get("content") == content:
        return f"mcp/{asset['id']}@{latest['version']}"
    if asset.get("draft", {}).get("content") != content:
        asset = client.request(
            "POST", MARKETPLACE + "asset-save-draft",
            {"assetId": asset["id"], "scope": asset["scope"], "content": content, "expectedRevision": asset["revision"]},
        )
    version = next_version([r["version"] for r in asset.get("releases") or []])
    client.request(
        "POST", MARKETPLACE + "asset-publish",
        {"assetId": asset["id"], "scope": asset["scope"], "version": version,
         "notes": "seed-flow", "expectedRevision": asset["revision"]},
    )
    return f"mcp/{asset['id']}@{version}"


def ensure_llm_gateway(client: Client) -> None:
    status, _ = client.request("GET", "/api/v1/llm-gateway/get", query={"id": LOCAL_GATEWAY["id"]}, raw=True)
    if status == 200:
        return
    client.request("POST", "/api/v1/llm-gateway/save", {"gateway": LOCAL_GATEWAY, "expectedRevision": 0})
    client.request(
        "POST", "/api/v1/platform-llm-credential/set",
        {"gatewayId": LOCAL_GATEWAY["id"], "apiKey": "fake-key", "expectedRevision": 0},
    )


def ensure_chat_binding(client: Client, workspace_id: str, external_chat_id: str) -> None:
    client.request(
        "POST", "/api/v1/lark/chat-binding-save",
        {"workspaceId": workspace_id, "externalChatId": external_chat_id, "chatType": "group"},
    )


def get_environment(client: Client, workspace_id: str, environment_id: str) -> dict:
    environments = client.request("GET", "/api/v1/environment-config/environments", query={"workspaceId": workspace_id})
    return next(e for e in environments if e["id"] == environment_id)


def ensure_environment(client: Client, workspace_id: str, name: str) -> str:
    environments = client.request("GET", "/api/v1/environment-config/environments", query={"workspaceId": workspace_id})
    existing = next((e for e in environments if e["name"] == name), None)
    if existing:
        return existing["id"]
    created = client.request(
        "POST", "/api/v1/environment-config/environments/save",
        {"environment": {"workspaceId": workspace_id, "name": name, "description": "daily-brief seed"}, "expectedRevision": 0},
    )
    return created["id"]


def set_environment_capabilities(client: Client, workspace_id: str, environment_id: str, refs: list[str]) -> None:
    current = get_environment(client, workspace_id, environment_id)
    capabilities = [{"ref": ref} for ref in refs]
    client.request(
        "POST", "/api/v1/environment-config/environments/save",
        {"environment": {
            "id": current["id"], "workspaceId": workspace_id, "name": current["name"],
            "description": current.get("description", ""), "capabilities": capabilities,
        }, "expectedRevision": current["revision"]},
    )


def prepare_local_stack(
    client: Client,
    workspace_id: str,
    environment_name: str,
    mcp_url: str,
) -> tuple[str, str]:
    """local-verify 前置：假 LLM 网关、HTTPS MCP 与环境能力（不含飞书绑定）。"""
    ensure_llm_gateway(client)
    capability = publish_mcp(client, workspace_id, mcp_url)
    environment_id = ensure_environment(client, workspace_id, environment_name)
    set_environment_capabilities(client, workspace_id, environment_id, [capability])
    return environment_id, capability


def apply_deliver_to(client: Client, workspace_id: str, desired: dict, deliver_to: str, bind_chat: bool) -> dict:
    """未指定 --bind-chat 时省略 deliverTo，避免未绑定群导致 definition-check/publish 失败。"""
    value = copy.deepcopy(desired)
    if bind_chat:
        ensure_chat_binding(client, workspace_id, deliver_to)
        return value
    value.pop("deliverTo", None)
    return value


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="种子化 Fusion Flow 定义")
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--workspace", required=True)
    parser.add_argument("--definition", type=pathlib.Path, required=True, help="含 definition.json 与 prompt.md 的目录")
    parser.add_argument("--deliver-to", required=True, help="deliverTo.externalChatId")
    parser.add_argument("--environment", help="environmentId（与 --environment-name 二选一）")
    parser.add_argument("--environment-name", help="按名称查找或创建环境")
    parser.add_argument("--capability", help="brief 节点的 capabilities[0]；--prepare-local 时可从 MCP 自动填充")
    parser.add_argument("--model", required=True, help="brief 节点 model（local-verify 用 local::fake-model）")
    parser.add_argument("--cookie-file", type=pathlib.Path, help="Mozilla 格式 session cookie")
    parser.add_argument("--email", help="与 --password 一起登录")
    parser.add_argument("--password")
    parser.add_argument("--prepare-local", action="store_true",
                        help="写入 local-verify 前置：假 LLM 网关、HTTPS MCP 与环境能力")
    parser.add_argument("--mcp-url", default=LOCAL_DEFAULT_MCP_URL, help="--prepare-local 时发布的 MCP 地址")
    parser.add_argument("--bind-chat", action="store_true",
                        help="调用 chat-binding-save；需组织已启用飞书消息渠道，否则省略 deliverTo（见 README）")
    parser.add_argument("--create-token", action="store_true", help="创建流程级 Flow Run Token（需 A1）")
    parser.add_argument("--check", action="store_true", help="发布前调用 definition-check")
    return parser.parse_args(argv)


def resolve_environment_and_capability(client: Client, args: argparse.Namespace) -> tuple[str, str]:
    capability = args.capability
    environment_id = args.environment
    if args.prepare_local:
        env_name = args.environment_name or "daily-brief-local"
        environment_id, capability = prepare_local_stack(
            client, args.workspace, env_name, args.mcp_url,
        )
        print(f"prepare-local：environment={environment_id} capability={capability}", file=sys.stderr)
    if not environment_id:
        raise SystemExit("请提供 --environment 或 --prepare-local（可配合 --environment-name）")
    if not capability:
        raise SystemExit("请提供 --capability，或使用 --prepare-local 自动发布 MCP")
    return environment_id, capability


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    if (args.email or args.password) and not (args.email and args.password):
        raise SystemExit("请同时提供 --email 与 --password")
    if not args.environment and not args.prepare_local:
        raise SystemExit("请提供 --environment 或 --prepare-local")
    client = Client(args.base_url, args.cookie_file)
    if args.email:
        client.login(args.email, args.password)
    client.save_cookies(args.cookie_file)
    environment_id, capability = resolve_environment_and_capability(client, args)
    desired = load_flow_dir(args.definition, args.deliver_to, environment_id, capability, args.model)
    desired = apply_deliver_to(client, args.workspace, desired, args.deliver_to, args.bind_chat)
    if args.check:
        definition_check(client, args.workspace, desired)
    record = seed_flow(client, args.workspace, desired)
    if args.create_token:
        maybe_create_token(client, args.workspace, desired["id"], "daily-brief-seed")
    print(json.dumps({"definitionId": record["id"], "revision": record["revision"],
                      "publishedRevision": record.get("publishedRevision")}, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
