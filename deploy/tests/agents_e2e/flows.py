"""Fusion Agents e2e 的编排构造、接口封装和结果断言。

构造函数与 Console 的 kernel-mapping 使用相同的约定：步骤 B 引用步骤 A 时，
输入字段是 a_result（字符串）和 a_files（file[]）。断言只检查结构和标记值，不比较模型原文。
"""

import dataclasses
import hashlib
import re
import time
import uuid
from typing import Callable

import client

MODEL_REF = "apigo::claude-sonnet-5"
TERMINAL = ("succeeded", "failed", "canceled")
# 活动 Run 只包括这三种状态；waiting 不算活动 Run。
ACTIVE = ("queued", "running", "canceling")
RESULT, FILES = "result", "files"
WEEKDAY = {"daily": "*", "monday": "1", "friday": "5"}
RUN_TIMEOUT = 600


class Failed(AssertionError):
    """场景断言失败。"""


def check(condition, message):
    if not condition:
        raise Failed(message)


@dataclasses.dataclass
class Context:
    """场景共享的状态。notes 保存场景之间传递的测量值，例如单步费用。"""

    admin: client.Client
    member: client.Client
    workspace: str
    admin_id: str
    env_a: str
    env_b: str
    kubectl: Callable
    notes: dict = dataclasses.field(default_factory=dict)


# ---- 纯函数：映射与断言 ----

def schedule_cron(frequency, clock="09:00"):
    """把界面上的频率转换为 Cron，与 Console schedule.ts 一致。每小时在整点运行。"""
    if frequency == "hourly":
        return "0 * * * *"
    hour, minute = (int(part) for part in clock.split(":"))
    return f"{minute} {hour} * * {WEEKDAY[frequency]}"


def staged_path(step_id, name):
    """上游步骤的文件在下游工作目录中的暂存路径：inputs/<步骤 id>_files/<文件名>。"""
    return f"inputs/{step_id}_{FILES}/{name}"


def flow_cronjob_name(workspace, definition_id):
    """定时编排的 CronJob 名称，与 Control Plane 的 FlowTargetID 一致。"""
    digest = hashlib.sha256(f"{workspace}\x00{definition_id}".encode()).hexdigest()
    return "fusion-flow-" + digest[:16]


def conclusion(run):
    """Run 的结论：FinishedAt 最晚的成功节点的 result；时间相同时取 id 较大者。"""
    done = [n for n in run.get("nodes") or []
            if n.get("status") == "succeeded" and isinstance((n.get("output") or {}).get(RESULT), str)]
    if not done:
        return ""
    best = max(done, key=lambda n: (n.get("finishedAt") or "", n["id"]))
    return best["output"][RESULT]


def node(run, node_id):
    return next((n for n in run.get("nodes") or [] if n["id"] == node_id), {})


def result_of(run, node_id):
    return (node(run, node_id).get("output") or {}).get(RESULT) or ""


def node_problems(run, node_id):
    """返回节点不满足成功条件的原因：状态、result 和 usage.inputTokens。"""
    value = node(run, node_id)
    problems = []
    if value.get("status") != "succeeded":
        problems.append(f"{node_id} 状态为 {value.get('status')}")
    if not result_of(run, node_id).strip():
        problems.append(f"{node_id} 的 result 为空")
    if (value.get("usage") or {}).get("inputTokens", 0) <= 0:
        problems.append(f"{node_id} 没有 usage.inputTokens")
    return problems


def attempted(run, node_id):
    """节点是否有过尝试。"""
    value = node(run, node_id)
    return bool(value.get("attempt") or value.get("attempts"))


def paused_outcome(receipt):
    """暂停的编排不产生 Run。暂停后到达的事件不匹配任何订阅（unmatched）；
    暂停前已排队的路由记为 canceled/definition_paused。满足任一种时返回 receipt，否则返回 None。"""
    routes = receipt.get("routes") or []
    if not routes:
        return receipt if receipt.get("status") == "unmatched" else None
    done = all((r.get("status"), r.get("failure")) == ("canceled", "definition_paused") for r in routes)
    return receipt if done else None


def to_micros(stamp):
    """把 RFC3339Nano 时间截到微秒。Go 去掉小数末尾的 0，所以先把小数补到 9 位，再保留 6 位。"""
    match = re.fullmatch(r"([^.]+?)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)", stamp or "")
    if not match:
        return stamp
    head, fraction, zone = match.groups()
    return f"{head}.{(fraction or '').ljust(9, '0')[:6]}{zone}"


def same_decision(first, second):
    """两次决定的结果是否相同。第一次响应的 decidedAt 是纳秒精度，数据库保存微秒，所以只比较到微秒。"""
    def key(wait):
        return wait["id"], wait["status"], wait.get("decidedBy"), to_micros(wait.get("decidedAt"))
    return key(first) == key(second)


def wait_closed(waits, wait_id):
    """等待项不在列表中，或状态不是 open，就算已关闭。"""
    return all(w["id"] != wait_id or w.get("status") != "open" for w in waits or [])


# ---- 编排构造 ----

def step(step_id, prompt, after=(), env_vars=None, environment_id="", approval=False, approvers=(), task_inputs=(),
         model=MODEL_REF):
    """构造一个内核节点。after 中的步骤生成 <id>_result 和 <id>_files 两个输入。"""
    inputs = [{"name": name, "type": "string", "required": True, "source": f"task:{name}"} for name in task_inputs]
    for upstream in after:
        inputs.append({"name": f"{upstream}_{RESULT}", "type": "string", "required": True,
                       "source": f"worknode:{upstream}:{RESULT}"})
        inputs.append({"name": f"{upstream}_{FILES}", "type": "file[]", "required": False,
                       "source": f"worknode:{upstream}:{FILES}"})
    value = {"id": step_id, "name": step_id.upper(), "prompt": prompt, "inputs": inputs, "outputs": [],
             "skills": [], "mcps": [], "model": model, "modelMode": "fixed", "timeout": "5m", "retries": "0",
             "environment": [{"name": k, "valueFromEnvironment": v} for k, v in (env_vars or {}).items()]}
    if environment_id:
        value["environmentId"] = environment_id
    if approval:
        value["approval"] = {"when": "start", "approvers": list(approvers)}
    return value


def definition(ctx, name, steps, trigger=None, policy=None, deliver_to=""):
    """构造编排定义。默认环境是 env-a；edges 由各步骤的 worknode 输入推出。"""
    edges = [{"source": f["source"].split(":")[1], "target": s["id"]}
             for s in steps for f in s["inputs"] if f["source"].startswith("worknode:") and f["type"] == "string"]
    trigger = trigger or {"kind": "manual"}
    value = {"id": f"e2e-{name}-{uuid.uuid4().hex[:8]}", "workspaceId": ctx.workspace, "name": f"E2E {name}",
             "description": "", "revision": 0, "executionClass": "job",
             "activation": "manual" if trigger["kind"] == "manual" else "event",
             "workGraph": {"workNodes": steps, "edges": edges}, "environmentId": ctx.env_a,
             "policy": policy or {"timeoutMinutes": 10}, "trigger": trigger}
    if deliver_to:
        value["deliverTo"] = {"externalChatId": deliver_to}
    return value


def echo_prompt(variable="MARK_X"):
    return (f"Use the Bash tool to run exactly: echo ${variable}\n"
            "Then reply with only the text that the command printed, nothing else.")


# ---- 接口封装 ----

def get(api, ctx, path, **query):
    return api.request("GET", "/api/v1/cowork/" + path, query={"workspaceId": ctx.workspace, **query})


def post(api, ctx, path, key=None, **body):
    return api.request("POST", "/api/v1/cowork/" + path, {"workspaceId": ctx.workspace, **body}, idempotency_key=key)


def save(ctx, value, expected=0):
    return post(ctx.admin, ctx, "definition-save", definition={**value, "revision": expected}, expectedRevision=expected)


def publish(ctx, value):
    """保存并发布，返回发布的版本号。"""
    saved = save(ctx, value)
    published = post(ctx.admin, ctx, "definition-publish", definitionId=value["id"], expectedRevision=saved["revision"])
    return published["definition"]["revision"]


def start(ctx, value, revision, key=None, inputs=None):
    return post(ctx.admin, ctx, "run-create", key=key, definitionId=value["id"], revision=revision,
                inputs=inputs or {})["id"]


def get_run(ctx, run_id):
    return get(ctx.admin, ctx, "run-get", runId=run_id)


def wait_run(ctx, run_id, statuses=TERMINAL, timeout=RUN_TIMEOUT):
    def probe():
        value = get_run(ctx, run_id)
        return value if value["status"] in statuses else None
    return client.poll_until(probe, timeout=timeout, interval=3)


def expect_run(ctx, run_id, status, failure=""):
    value = wait_run(ctx, run_id)
    check(value["status"] == status and value.get("failure", "") == failure,
          f"Run {run_id} 为 {value['status']}/{value.get('failure', '')}，期望 {status}/{failure}")
    return value


def expect_waiting(ctx, run_id):
    """等待 Run 进入 waiting。Run 先结束时立即失败，不等到超时。"""
    value = wait_run(ctx, run_id, statuses=("waiting",) + TERMINAL)
    check(value["status"] == "waiting", f"Run {run_id} 为 {value['status']}/{value.get('failure', '')}，期望 waiting")
    return value


def expect_api_error(status, work):
    """执行 work，断言它返回指定的 HTTP 状态，并返回错误体。"""
    try:
        work()
    except client.APIError as error:
        check(error.status == status, f"HTTP 状态为 {error.status}，期望 {status}：{error}")
        return error.body
    raise Failed(f"请求成功了，期望 HTTP {status}")


def waits_of(ctx, run_id, api=None):
    return [w for w in get(api or ctx.admin, ctx, "wait-list") or [] if w["runId"] == run_id]


def resolve(ctx, wait_id, decision, api=None, key=None):
    return post(api or ctx.admin, ctx, "wait-resolve", key=key, waitId=wait_id, decision=decision)


def wait_idle(ctx, timeout=RUN_TIMEOUT):
    """等待工作区没有活动 Run。重启 Runner 前调用，避免强制失败正在运行的 Run。"""
    def idle():
        return all(r["status"] not in ACTIVE for r in get(ctx.admin, ctx, "run-list") or [])
    client.poll_until(idle, timeout=timeout, interval=3)


def runs_of(ctx, definition_id):
    return [r for r in get(ctx.admin, ctx, "run-list") or [] if r["definitionId"] == definition_id]


def elapsed(started):
    return time.monotonic() - started
