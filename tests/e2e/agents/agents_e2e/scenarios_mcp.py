"""MCP 地址策略和凭据的 e2e 场景：E15、E16、E17。

测试 MCP 服务在集群内用 HTTP 提供，所以这些场景同时验证“默认允许 HTTP 和内网地址”。
平台开关 FUSION_MCP_ALLOW_PLAINTEXT 由 Helm 值 mcp.allowPlaintext 设置，场景不能修改它。
两种模式分两次运行，由环境变量 FUSION_E2E_MCP_ALLOW_PLAINTEXT 告诉场景当前的开关：

  默认（true）：  run.py mcp-marker mcp-credentials
  关闭后（false）：helm upgrade --set mcp.allowPlaintext=false 完成后，
                  FUSION_E2E_MCP_ALLOW_PLAINTEXT=false run.py mcp-plaintext-off

SCENARIOS 只包含当前模式能运行的场景，所以不会在错误的开关下误报失败。
发布 MCP 使用 marketplace.publish_mcp（调用时才导入）；run.py 或 scenarios.py 负责登记 SCENARIOS。
"""

import json
import os
import uuid

import capabilities
import client
import flows
import scenarios
import sandboxes
import smoke
from flows import check

PLAINTEXT_ENV = "FUSION_E2E_MCP_ALLOW_PLAINTEXT"
# 开关打开时，凭据请求头会经 HTTP 发送；Control Plane 为此记录一个 Run 事件。
PLAINTEXT_EVENT = "cowork.run.mcp_plaintext"
HEADERS = {"Authorization": "Bearer {{artifact.TOKEN}}"}


def plaintext_allowed(environ=None):
    """当前运行的开关。没有设置时与平台默认值一致：允许。"""
    value = (os.environ if environ is None else environ).get(PLAINTEXT_ENV, "true")
    return value.strip().lower() != "false"


def publish_mcp(ctx, headers=None, url=None):
    """把测试 MCP 服务发布到应用市场，返回引用。marketplace 在调用时才导入，所以辅助函数不依赖它。"""
    import marketplace
    return marketplace.publish_mcp(ctx.admin, ctx.workspace, url or server_url(ctx), headers=headers)


def list_events(ctx):
    return ctx.admin.request("GET", "/api/v1/cowork-events/event-list", query={"workspaceId": ctx.workspace}) or []


def event_detail(ctx, source, event_id):
    """读取一个事件，包含 data。"""
    return ctx.admin.request("GET", "/api/v1/cowork-events/event-get", query={
        "workspaceId": ctx.workspace, "source": source, "eventId": event_id})["event"]


def parse_ref(ref):
    """把 mcp/<资产 id>@<版本> 拆成 (资产 id, 版本)。"""
    kind, _, rest = ref.partition("/")
    asset_id, _, version = rest.partition("@")
    check(kind == "mcp" and asset_id and version, f"不是 MCP 引用：{ref!r}")
    return asset_id, version


def leaks(secret, *texts):
    """返回包含 secret 的文本的序号。"""
    return [index for index, text in enumerate(texts) if secret in text]


def plaintext_event_ids(events, run_id):
    """从事件列表中取出这个 Run 的明文警告事件 id。"""
    prefix = f"{run_id}:mcp-plaintext:"
    return [e["id"] for e in events or [] if e.get("type") == PLAINTEXT_EVENT and e.get("id", "").startswith(prefix)]


def runtime_models():
    """每个运行时一个模型：anthropic-messages 用 claude，openai-responses 用 codex，openai-chat-completions 用 pi。"""
    return {m["runtime"]: f"{smoke.GATEWAY_ID}::{m['name']}" for m in smoke.CATALOG["models"]}


def mark_prompt():
    return ("Call the MCP tool named e2e_mark from the MCP server attached to this session.\n"
            "Then reply with only the text that the tool returned, nothing else.")


def server_url(ctx):
    """部署测试 MCP 服务一次，返回集群内的 HTTP 地址。"""
    if "mcp_url" not in ctx.notes:
        ctx.notes["mcp_url"] = capabilities.ensure_mcp_server(ctx.kubectl, smoke.NAMESPACE, smoke.STATE)
    return ctx.notes["mcp_url"]


def make_environment(ctx, ref, token=None):
    """新建一个只列出这个 MCP 的环境。有 token 时写入 {{artifact.TOKEN}} 的值。返回环境 id。"""
    environment = scenarios.environments(ctx, "/environments/save", "POST", {
        "environment": {"workspaceId": ctx.workspace, "name": f"e2e-env-mcp-{uuid.uuid4().hex[:8]}",
                        "description": "Fusion Agents e2e MCP", "capabilities": [{"kind": "mcp", "ref": ref}]},
        "expectedRevision": 0})
    if token:
        asset_id, version = parse_ref(ref)
        scenarios.environments(ctx, "/artifact-values/save", "POST", {
            "environmentId": environment["id"], "artifactKind": "mcp", "artifactId": asset_id, "artifactVersion": version,
            "workspaceId": ctx.workspace, "key": "TOKEN", "value": token, "expectedRevision": 0})
    return environment["id"]


def mcp_step(step_id, ref, environment_id, model):
    """选择环境清单中的 MCP 的步骤。"""
    value = flows.step(step_id, mark_prompt(), model=model, environment_id=environment_id)
    value["capabilities"] = [ref]
    return value


def run_steps(ctx, name, steps, created):
    """发布并运行编排。created 记录定义 ID，清理时先删除编排，环境才能删除。"""
    value = flows.definition(ctx, name, steps)
    created.append(value["id"])
    run = flows.expect_run(ctx, flows.start(ctx, value, flows.publish(ctx, value)), "succeeded")
    problems = [p for s in steps for p in flows.node_problems(run, s["id"])]
    check(not problems, "；".join(problems))
    return run


def cleanup(ctx, environment_id, definitions):
    """删除本场景的编排和环境。环境被编排引用时不能删除，所以先删编排。"""
    for definition_id in definitions:
        flows.post(ctx.admin, ctx, "definition-delete", definitionId=definition_id)
    scenarios.delete_environment(ctx, environment_id)


# ---- 场景 ----

def mcp_marker(ctx):
    """E15：三个运行时都能调用环境中的 HTTP MCP，并拿到标记。"""
    ref = publish_mcp(ctx)
    environment_id, created = make_environment(ctx, ref), []
    try:
        models = runtime_models()
        run = run_steps(ctx, "mcp-marker", [mcp_step(runtime, ref, environment_id, model) for runtime, model in models.items()], created)
    finally:
        cleanup(ctx, environment_id, created)
    for runtime in models:
        result = flows.result_of(run, runtime)
        check(capabilities.MCP_MARK in result, f"{runtime} 的 result 不含 {capabilities.MCP_MARK}：{result!r}")
    return [run["id"]]


def mcp_credentials(ctx):
    """E16：{{artifact.TOKEN}} 渲染成 Authorization 并到达 MCP（auth=ok）；
    凭据值不出现在 Run 记录、事件和 Worker 日志中；明文 HTTP 带凭据时有警告事件。"""
    token = capabilities.mcp_token(smoke.STATE)
    ref = publish_mcp(ctx, HEADERS)
    environment_id, created = make_environment(ctx, ref, token), []
    try:
        run = run_steps(ctx, "mcp-credentials", [mcp_step("a", ref, environment_id, runtime_models()["claude"])], created)
        result = flows.result_of(run, "a")
        check("auth=ok" in result, f"MCP 没有收到正确的 Authorization：{result!r}")
        events = list_events(ctx)
        warnings = plaintext_event_ids(events, run["id"])
        check(len(warnings) == 1, f"明文 HTTP 带凭据的警告事件有 {len(warnings)} 个，期望 1 个")
        detail = event_detail(ctx, "cowork", warnings[0])
        logs = sandboxes.worker_logs()
        found = leaks(token, json.dumps(run), json.dumps(events), json.dumps(detail), logs)
        check(not found, f"凭据值出现在：{[('Run', '事件列表', '警告事件', 'Worker 日志')[i] for i in found]}")
        check(detail["data"]["headers"] == ["Authorization"], f"警告事件的 headers 为 {detail['data'].get('headers')}")
    finally:
        cleanup(ctx, environment_id, created)
    return [run["id"]]


def mcp_plaintext_off(ctx):
    """E17：开关为 false 时，同一个 HTTP 地址在发布时被拒绝，错误说明原因。"""
    check(not plaintext_allowed(), f"这个场景需要开关为 false：先 helm upgrade --set mcp.allowPlaintext=false，再设置 {PLAINTEXT_ENV}=false")
    # 内容与最新版本相同时 marketplace 复用该版本，不会发布，所以用新的查询参数发布一个新版本。
    url = f"{server_url(ctx)}?attempt={uuid.uuid4().hex[:8]}"
    body = flows.expect_api_error(400, lambda: publish_mcp(ctx, url=url))
    check(body.get("code") == "marketplace.mcp.endpoint_rejected", f"错误码为 {body.get('code')!r}")
    check("FUSION_MCP_ALLOW_PLAINTEXT" in body.get("info", ""), f"错误说明没有指出开关：{body.get('info')!r}")
    return []


SCENARIOS = ([("mcp-marker", mcp_marker), ("mcp-credentials", mcp_credentials)] if plaintext_allowed()
             else [("mcp-plaintext-off", mcp_plaintext_off)])
