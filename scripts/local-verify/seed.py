#!/usr/bin/env python3
"""写入可重复的种子数据：一个 Webhook 触发的 Flow，以及一个同时含成功节点和失败节点的 Run。

用法：seed.py            幂等；已有种子时直接输出 seed.json
      seed.py --force    重新创建 Run（Flow 沿用）

本地没有 Sandbox，Run 无法真正执行。种子经产品接口发布 Flow 并创建 Run（保证冻结字段与真实准入一致），
然后只改写 cowork_dag_runs 的状态和节点结果，得到终态 Run：collect 成功、summarize 失败、deliver 因上游失败未执行。
结果写入 <状态目录>/seed.json：workspaceId、flowId、runId、webhookUrl 和 Webhook 密钥所在接口。
"""

import hashlib
import json
import subprocess
import sys
from datetime import datetime, timedelta, timezone

import lib

GATEWAY = {"id": "local", "name": "Local Fake", "baseUrl": "http://127.0.0.1:19001", "protocols": ["anthropic-messages"],
           "models": [{"logicalName": "fake-model", "providerId": "local", "modelId": "fake-model", "protocol": "anthropic-messages",
                       "contextWindowTokens": 128000, "maxOutputTokens": 8192, "pricing": {"inputUsdPerMillion": 1, "outputUsdPerMillion": 2}}], "revision": 0}
MODEL = "local::fake-model"
FLOW_ID = "local-verify-brief"
ENVIRONMENT_NAME = "local-verify-env"
RUN_KEY = "local-verify-seed-run-v1"
SEED_FILE = lib.STATE / "seed.json"


def node(node_id, name, task, agent_ref, after=None):
    inputs = []
    if after:
        inputs = [{"name": f"{after}_result", "type": "string", "required": True, "source": f"worknode:{after}:result"}]
    return {"id": node_id, "name": name, "task": task, "managedAgentRef": agent_ref, "inputs": inputs,
            "outputs": [], "timeout": "5m", "retries": "1"}


def definition(workspace, environment_id, agent_ref):
    nodes = [node("collect", "收集素材", "收集过去 24 小时的资讯条目。", agent_ref),
             node("summarize", "撰写摘要", "把以下素材整理成不超过 10 条的简报。{{{input.collect_result}}}", agent_ref, after="collect"),
             node("deliver", "投递简报", "把以下简报发送给订阅者。{{{input.summarize_result}}}", agent_ref, after="summarize")]
    edges = [{"source": "collect", "target": "summarize"}, {"source": "summarize", "target": "deliver"}]
    return {"id": FLOW_ID, "workspaceId": workspace, "name": "本地验证简报", "description": "本地验证用的种子 Flow。",
            "revision": 0, "executionClass": "job", "authoringVersion": 2, "activation": "event", "workGraph": {"workNodes": nodes, "edges": edges},
            "environmentId": environment_id, "policy": {"timeoutMinutes": 10}, "trigger": {"kind": "webhook"}}


def post(api, workspace, operation, key=None, **body):
    return api.send("POST", f"/api/v1/cowork/{operation}", {"workspaceId": workspace, **body}, key=key)


def ensure_model(api):
    if api.send("GET", "/api/v1/llm-gateway/get", query={"id": GATEWAY["id"]}, raw=True)[0] == 200:
        return
    api.send("POST", "/api/v1/llm-gateway/save", {"gateway": GATEWAY, "expectedRevision": 0})
    api.send("POST", "/api/v1/platform-llm-credential/set", {"gatewayId": GATEWAY["id"], "apiKey": "fake-key", "expectedRevision": 0})


def ensure_environment(api, workspace):
    environments = api.send("GET", "/api/v1/environment-config/environments", query={"workspaceId": workspace})
    existing = next((e for e in environments if e["name"] == ENVIRONMENT_NAME), None)
    if existing:
        return existing["id"]
    created = api.send("POST", "/api/v1/environment-config/environments/save", {
        "environment": {"workspaceId": workspace, "name": ENVIRONMENT_NAME, "description": "本地验证种子环境"}, "expectedRevision": 0})
    return created["id"]


def ensure_managed_agent(api, workspace, model=MODEL):
    slug = "local-verify-" + hashlib.sha256(model.encode()).hexdigest()[:16]
    base = "/api/v1/autopilot/agents"
    agents = api.send("GET", base, query={"workspaceId": workspace}) or []
    agent = next((item for item in agents if item["slug"] == slug), None)
    if agent is None:
        agent = api.send("POST", base, {"workspaceId": workspace, "agent": {
            "slug": slug, "name": "本地验证 Agent", "sourceMode": "direct", "model": model,
            "instructions": "按节点任务执行并返回符合输出定义的结果。"}})
    if agent["model"] != model:
        raise RuntimeError("本地验证 Agent 的模型已变更")
    version = agent.get("publishedVersion")
    if not version:
        url = base + "/" + agent["id"]
        preview = api.send("POST", url + "/publish-preview", {"workspaceId": workspace})
        if not preview["automationAvailable"]:
            raise RuntimeError(f"本地验证 Agent 不可用于编排 {preview['blockers']}")
        release = api.send("POST", url + "/publish", {
            "workspaceId": workspace, "expectedDraftRevision": preview["draftRevision"],
            "previewDigest": preview["previewDigest"]}, key=slug + "-" + str(preview["draftRevision"]))
        version = release["version"]
    return {"agentId": agent["id"], "version": version}


def published_revision(record):
    """已发布版本号。已保存但未发布的草稿没有这个号，不能当成已发布。"""
    if not isinstance(record, dict):
        return None
    value = record.get("publishedRevision")
    if isinstance(value, bool) or not isinstance(value, int) or value < 1:
        return None
    return value


def publish_flow(api, workspace, expected):
    published = post(api, workspace, "definition-publish", definitionId=FLOW_ID, expectedRevision=expected)
    return published["definition"]["revision"]


def ensure_published(api, workspace):
    status, payload = api.send("GET", "/api/v1/cowork/definition-get", query={"workspaceId": workspace, "definitionId": FLOW_ID}, raw=True)
    record = payload.get("data") if status == 200 else None
    published = published_revision(record)
    if published:
        return published
    if isinstance(record, dict) and isinstance(record.get("revision"), int) and record["revision"] > 0:
        return publish_flow(api, workspace, record["revision"])
    value = definition(workspace, ensure_environment(api, workspace), ensure_managed_agent(api, workspace))
    saved = post(api, workspace, "definition-save", definition=value, expectedRevision=0, draftOnly=True)
    return publish_flow(api, workspace, saved["revision"])


def ensure_workspace_key(api, workspace):
    """Fusion Agents 执行要用 Workspace Key。没有时 run-create 返回 422。"""
    rows = api.send("GET", "/api/v1/workspace-llmcredential/status", query={"workspaceId": workspace, "gatewayId": GATEWAY["id"]}) or []
    current = next((row for row in rows if row.get("gatewayId") == GATEWAY["id"]), None)
    if current and current.get("configured"):
        return
    revision = current.get("revision", 0) if isinstance(current, dict) else 0
    api.send("POST", "/api/v1/workspace-llmcredential/set", {
        "workspaceId": workspace, "gatewayId": GATEWAY["id"], "apiKey": "fake-workspace-key", "expectedRevision": revision})


def terminal_body(run):
    """把刚准入的 Run 改写为终态：collect 成功，summarize 重试一次后失败，deliver 未执行。"""
    start = datetime.fromisoformat(run["createdAt"].replace("Z", "+00:00"))
    stamp = lambda seconds: (start + timedelta(seconds=seconds)).astimezone(timezone.utc).isoformat().replace("+00:00", "Z")
    usage = {"inputTokens": 1820, "outputTokens": 640, "costMicros": 3100, "costKnown": True}
    attempt = lambda node_id, number, status, begin, end, **extra: {
        "runId": run["id"], "id": f"{run['id']}-{node_id}-{number}", "nodeId": node_id, "number": number, "generation": 1,
        "status": status, "model": MODEL, "startedAt": stamp(begin), "finishedAt": stamp(end), **extra}
    summarize_error = "模型网关返回 502：upstream connect error"
    nodes = [
        {"id": "collect", "status": "succeeded", "attempt": 1, "model": MODEL, "startedAt": stamp(1), "finishedAt": stamp(9),
         "output": {"result": "共收集 12 条资讯。", "files": []}, "usage": usage,
         "attempts": [attempt("collect", 1, "succeeded", 1, 9, output={"result": "共收集 12 条资讯。", "files": []})]},
        {"id": "summarize", "status": "failed", "attempt": 2, "model": MODEL, "startedAt": stamp(10), "finishedAt": stamp(31),
         "error": summarize_error, "usage": {**usage, "outputTokens": 0, "costMicros": 900},
         "attempts": [attempt("summarize", 1, "failed", 10, 18, error=summarize_error),
                      attempt("summarize", 2, "failed", 20, 31, error=summarize_error)]},
    ]
    return {**run, "status": "failed", "failure": "node_failed:summarize", "nodes": nodes, "updatedAt": stamp(32), "activeMillis": 31000}


def update_run(workspace, run_id, body):
    """直接改写 cowork_dag_runs（本地库无法由 Run 执行器推进）。"""
    sql = "update cowork_dag_runs set status = %s, body = %s::jsonb where workspace_id = %s and id = %s"
    quote = lambda value: "'" + str(value).replace("'", "''") + "'"
    statement = sql % (quote(body["status"]), quote(json.dumps(body)), quote(workspace), quote(run_id))
    env_cmd = f"{lib.REPO}/scripts/local-verify/stack.sh"
    url = subprocess.check_output(["bash", "-c", f"source <({env_cmd} env); echo $FUSION_DATABASE_URL"], text=True).strip()
    subprocess.run(["bash", "-c", f"psql '{url}' -v ON_ERROR_STOP=1 -q"], input=statement, text=True, check=True)


def main():
    force = "--force" in sys.argv
    api = lib.Client()
    api.login()
    lib.ensure_local_webhook_address(api)
    if SEED_FILE.exists() and not force:
        print(SEED_FILE.read_text())
        return
    workspace = api.workspace_id()
    ensure_model(api)
    ensure_workspace_key(api, workspace)
    revision = ensure_published(api, workspace)
    key = RUN_KEY + ("-" + datetime.now().strftime("%H%M%S") if force else "")
    run = post(api, workspace, "run-create", key=key, definitionId=FLOW_ID, revision=revision, inputs={})
    update_run(workspace, run["id"], terminal_body(api.send("GET", "/api/v1/cowork/run-get", query={"workspaceId": workspace, "runId": run["id"]})))
    trigger = api.send("GET", "/api/v1/cowork/flow-trigger-get", query={"workspaceId": workspace, "definitionId": FLOW_ID})
    seed = {"baseUrl": lib.BASE_URL, "workspaceId": workspace, "flowId": FLOW_ID, "runId": run["id"], "webhookUrl": trigger.get("webhookUrl", "")}
    SEED_FILE.write_text(json.dumps(seed, indent=2, ensure_ascii=False))
    print(json.dumps(seed, indent=2, ensure_ascii=False))


if __name__ == "__main__":
    main()
