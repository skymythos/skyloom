"""统一触发 API 的 e2e 调用方：用 seed-flow.py 写入编排并取得流程级 Token，再用 Bearer Token 调 run-create。

seed-flow.py 是运维实际使用的种子工具，所以 e2e 也经它保存、发布编排、绑定飞书群和创建 Token。
"""

import json
import pathlib
import subprocess
import sys
import uuid

import client
import flows
from flows import check

SEED_FLOW = pathlib.Path(__file__).resolve().parents[4] / "deploy" / "tools" / "flows" / "seed-flow.py"
RUN_CREATE = "/api/v1/agent-flows/run-create"
RUN_RECEIPT = "/api/v1/agent-flows/run-receipt"
RUN_GET = "/api/v1/cowork/run-get"
RUN_LIST = "/api/v1/cowork/run-list"
KEY_GET = "/api/v1/openapi-keys/get"
KEY_LIST = "/api/v1/openapi-keys/list"
TOKEN_REVOKE = "/api/v1/openapi-keys/revoke"
KEY_ROTATE = "/api/v1/openapi-keys/rotate"
ROUTE_TIMEOUT = 120
# 路由已经结束但没有产生 Run 的状态；继续等待回执没有意义。
DEAD_END = ("rejected", "skipped", "canceled", "expired")


def seed_command(credentials, workspace, directory, deliver_to, environment_id, capability, model):
    """seed-flow.py 的命令行：保存并发布编排、绑定飞书群、创建流程级 Token。"""
    return [sys.executable, str(SEED_FLOW), "--base-url", credentials["FUSION_E2E_BASE_URL"], "--workspace", workspace,
            "--email", credentials["FUSION_E2E_ADMIN_EMAIL"], "--password", credentials["FUSION_E2E_ADMIN_PASSWORD"],
            "--definition", str(directory), "--deliver-to", deliver_to, "--environment", environment_id,
            "--capability", capability, "--model", model, "--bind-chat", "--create-token", "--check"]


def parse_seed_output(stdout):
    """seed-flow.py 的标准输出：先打印 Token，最后一行是定义摘要 JSON。返回 (token, 摘要)。"""
    lines = [line.strip() for line in stdout.splitlines() if line.strip()]
    tokens = [line for line in lines if line.startswith(("fok_", "fsk_"))]
    check(len(tokens) == 1, f"seed-flow.py 应输出 1 个 Token，实际 {len(tokens)} 个")
    summary = json.loads(lines[-1])
    return tokens[0], summary


def seed(credentials, workspace, directory, deliver_to, environment_id, capability, model):
    """运行 seed-flow.py，返回 (Token 明文, 定义摘要)。失败时报告标准错误，不打印密码。"""
    result = subprocess.run(seed_command(credentials, workspace, directory, deliver_to, environment_id, capability, model),
                            capture_output=True, text=True, timeout=300, check=False)
    check(result.returncode == 0, f"seed-flow.py 退出码 {result.returncode}：{result.stderr.strip()[-500:]}")
    return parse_seed_output(result.stdout)


def token_id(token):
    """fsk_<id>_<secret> 中的 id。"""
    return token.split("_")[1]


class Caller:
    """持有一个流程级 Token 的 API 调用方。"""

    def __init__(self, base_url, token, workspace, definition_id):
        self.base_url, self.token, self.workspace, self.definition_id = base_url, token, workspace, definition_id

    def run_create(self, key, inputs=None):
        body = {"workspaceId": self.workspace, "definitionId": self.definition_id, "inputs": inputs or {}}
        return client.call(self.base_url, "POST", RUN_CREATE, self.token, body=body, key=key)

    def receipt(self, key):
        query = {"workspaceId": self.workspace, "requestId": key}
        return client.call(self.base_url, "GET", RUN_RECEIPT, self.token, query=query)

    def run_get(self, run_id):
        query = {"workspaceId": self.workspace, "runId": run_id}
        return client.call(self.base_url, "GET", RUN_GET, self.token, query=query)

    def run_list(self, definition_id=None):
        query = {"workspaceId": self.workspace}
        if definition_id:
            query["definitionId"] = definition_id
        return client.call(self.base_url, "GET", RUN_LIST, self.token, query=query)

    def wait_admitted(self, key):
        """轮询回执直到准入出 Run，返回回执。路由以其他状态结束时立刻失败。"""
        def probe():
            status, _, body = self.receipt(key)
            check(status == 200, f"run-receipt 返回 {status}：{body}")
            data = body["data"]
            check(data["status"] not in DEAD_END, f"请求 {key} 以 {data['status']}/{data['reason']} 结束，没有产生 Run")
            return data if data["runId"] else None
        return client.poll_until(probe, timeout=ROUTE_TIMEOUT, interval=2)


def new_key(prefix="e2e-brief"):
    return f"{prefix}-{uuid.uuid4().hex[:12]}"


def expect_accepted(key, response, replayed):
    """断言 run-create 返回 202 和回执；重放时带 Idempotency-Replayed，首次不带。返回回执。"""
    status, headers, body = response
    check(status == 202, f"run-create 返回 {status}：{body}")
    receipt = body["data"]
    check(receipt["requestId"] == key and receipt["trigger"] == "api", f"回执为 {receipt}")
    check((headers.get("Idempotency-Replayed") == "true") == replayed, f"Idempotency-Replayed 为 {headers.get('Idempotency-Replayed')!r}")
    return receipt


def trigger(caller, ctx, key=None):
    """经 run-create 请求一次 Run：断言 202，等准入，重放同一个 Key 得到同一个请求和 Run。返回 Run（已结束）。"""
    key = key or new_key()
    known = {r["id"] for r in flows.runs_of(ctx, caller.definition_id)}
    expect_accepted(key, caller.run_create(key), replayed=False)
    admitted = caller.wait_admitted(key)
    replay = expect_accepted(key, caller.run_create(key), replayed=True)
    check(replay["runId"] == admitted["runId"], f"重放的 runId 为 {replay['runId']}，期望 {admitted['runId']}")
    run = flows.wait_run(ctx, admitted["runId"], timeout=flows.RUN_TIMEOUT * 2)
    created = {r["id"] for r in flows.runs_of(ctx, caller.definition_id)} - known
    check(created == {run["id"]}, f"请求 {key} 产生了 {len(created)} 个 Run：{sorted(created)}")
    check(run["status"] == "succeeded", f"Run {run['id']} 为 {run['status']}/{run.get('failure', '')}")
    check(run["trigger"]["kind"] == "api" and run["trigger"]["source"] == f"api:{token_id(caller.token)}",
          f"trigger 为 {run['trigger']}")
    return run


def expect_revoked(ctx, caller):
    """吊销 OpenAPI Key 后，同一个 Token 调 run-create 返回 401。"""
    key_id = token_id(caller.token)
    current = ctx.admin.request("GET", KEY_GET, query={"workspaceId": ctx.workspace, "keyId": key_id})
    expected_revision = current["revision"] if isinstance(current, dict) and "revision" in current else 1
    ctx.admin.request("POST", TOKEN_REVOKE, {"workspaceId": ctx.workspace, "keyId": key_id, "expectedRevision": expected_revision})
    status, _, _ = caller.run_create(new_key("e2e-revoked"))
    check(status == 401, f"吊销后 run-create 返回 {status}，期望 401")
