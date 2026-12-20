"""Fusion Agents e2e 场景。每个场景是一个函数，按 SCENARIOS 的顺序串行执行。

每个函数接收 flows.Context，返回本场景产生的 runId 列表；断言失败时抛出 flows.Failed。
提示词只要求执行确定的 Bash 命令，断言只检查结构和标记值。
"""

import hashlib
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid

import client
import flows
import smoke
from flows import check

MARK_A, MARK_B = "alpha-7f3", "beta-2c9"
CSV = "id\n1\n2\n"
DELIVER_REFUSALS = ("deliver_target_invalid", "deliver_target_unavailable")
ROUTE_TIMEOUT = 120


def env_a_echo(ctx, name, **kwargs):
    """单步编排：在 env-a 中打印 MARK_A。"""
    return flows.definition(ctx, name, [flows.step("a", flows.echo_prompt(), env_vars={"MARK_X": "MARK_A"})], **kwargs)


def expect_success(ctx, run_id, nodes):
    run = flows.expect_run(ctx, run_id, "succeeded")
    problems = [p for n in nodes for p in flows.node_problems(run, n)]
    check(not problems, "；".join(problems))
    return run


# ---- Webhook ----

def send_webhook(url, secret, data=None, bad=False):
    """发送签名的 Webhook 事件，返回 (HTTP 状态, 响应体)。bad 为真时使用错误签名。"""
    body = json.dumps({"id": "e2e-" + uuid.uuid4().hex, "data": data or {}}).encode()
    headers = client.hmac_sign("x" * 64 if bad else secret, body)
    request = urllib.request.Request(url, data=body, method="POST", headers={"Content-Type": "application/json", **headers})
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            return response.status, json.loads(response.read() or b"{}")
    except urllib.error.HTTPError as error:
        return error.code, {}


def webhook(ctx, value):
    """通过本地转发的独立 Webhook 端口调用已发布编排。"""
    trigger = flows.get(ctx.admin, ctx, "flow-trigger-get", definitionId=value["id"])
    target = urllib.parse.urlsplit(trigger["webhookUrl"])
    port = os.environ.get("FUSION_E2E_WEBHOOK_PORT", "18081")
    url = urllib.parse.urlunsplit(("http", "127.0.0.1:" + port, target.path, target.query, ""))
    return url, trigger["secret"]


def fire(ctx, value, data=None):
    """发送一个签名事件，返回事件 id。"""
    url, secret = webhook(ctx, value)
    status, body = send_webhook(url, secret, data)
    check(status == 202, f"Webhook 返回 HTTP {status}")
    return body["eventId"]


def receipt(ctx, value, event_id):
    return ctx.admin.request("GET", "/api/v1/cowork-events/event-get", query={
        "workspaceId": ctx.workspace, "source": f"webhook:{ctx.workspace}/{value['id']}", "eventId": event_id})


def route(ctx, value, event_id, done):
    """轮询事件路由，直到 done(route) 为真，返回该路由。"""
    def probe():
        return next((r for r in receipt(ctx, value, event_id).get("routes") or [] if done(r)), None)
    return client.poll_until(probe, timeout=ROUTE_TIMEOUT, interval=2)


def started_route(ctx, value, event_id):
    return route(ctx, value, event_id, lambda r: r.get("runId"))


# ---- 场景 ----

def manual(ctx):
    value = env_a_echo(ctx, "manual")
    revision = flows.publish(ctx, value)
    run = expect_success(ctx, flows.start(ctx, value, revision), ["a"])
    check(flows.conclusion(run) == flows.result_of(run, "a"), "结论不等于 a 的 result")
    ids = {e["environmentId"] for e in (run.get("environments") or {}).values()}
    check(ids == {ctx.env_a}, f"Run.Environments 为 {sorted(ids)}，期望只有 env-a")
    check(MARK_A in flows.result_of(run, "a"), "a 的 result 不含 MARK_A")
    ctx.notes["manual"] = (value, revision, run["id"])
    ctx.notes["step_cost_micros"] = flows.node(run, "a")["usage"]["costMicros"]
    return [run["id"]]


def rerun(ctx):
    value, revision, previous = ctx.notes["manual"]
    key = str(uuid.uuid4())
    first = flows.start(ctx, value, revision, key=key)
    check(first != previous, "新的 Idempotency-Key 没有得到新的 runId")
    check(flows.start(ctx, value, revision, key=key) == first, "相同的 Idempotency-Key 返回了不同的 runId")
    expect_success(ctx, first, ["a"])
    return [first]


def cross_environment(ctx):
    b_prompt = ("Use the Bash tool to run exactly: echo $MARK_X; printf '%s' '{{{input.a_result}}}' | sha256sum\n"
                "Then reply with only the two lines that the command printed.")
    value = flows.definition(ctx, "cross-env", [
        flows.step("a", flows.echo_prompt(), env_vars={"MARK_X": "MARK_A"}),
        flows.step("b", b_prompt, after=["a"], env_vars={"MARK_X": "MARK_B"}, environment_id=ctx.env_b)])
    run = expect_success(ctx, flows.start(ctx, value, flows.publish(ctx, value)), ["a", "b"])
    ids = {e["environmentId"] for e in (run.get("environments") or {}).values()}
    check(ids == {ctx.env_a, ctx.env_b}, f"Run.Environments 为 {sorted(ids)}")
    a, b = flows.result_of(run, "a"), flows.result_of(run, "b")
    check(MARK_A in a and MARK_B not in a, f"a 的 result 为 {a!r}")
    check(MARK_B in b and MARK_A not in b, f"b 的 result 为 {b!r}")
    check(hashlib.sha256(a.encode()).hexdigest()[:16] in b, "b 的输入不含 a 的 result")
    return [run["id"]]


def artifacts(ctx):
    a_prompt = ("Use the Bash tool to run exactly: mkdir -p outputs && printf 'id\\n1\\n2\\n' > outputs/hello.csv\n"
                "Then reply with only: done")
    b_prompt = (f"Use the Bash tool to run exactly: wc -l < {flows.staged_path('a', 'hello.csv')}\n"
                "Then reply with only the number that the command printed.")
    value = flows.definition(ctx, "files", [flows.step("a", a_prompt), flows.step("b", b_prompt, after=["a"])])
    run = expect_success(ctx, flows.start(ctx, value, flows.publish(ctx, value)), ["a", "b"])
    files = (flows.node(run, "a").get("output") or {}).get(flows.FILES) or []
    check(len(files) == 1 and files[0]["name"] == "hello.csv", f"a 的 files 为 {files}")
    check("3" in flows.result_of(run, "b"), f"b 的 result 为 {flows.result_of(run, 'b')!r}")
    link = flows.get(ctx.admin, ctx, "artifact-download", runId=run["id"], uri=files[0]["uri"])
    with urllib.request.urlopen(link["url"], timeout=30) as response:
        content = response.read()
    check(hashlib.sha256(content).hexdigest() == files[0]["sha256"] == hashlib.sha256(CSV.encode()).hexdigest(),
          "下载内容的 sha256 不一致")
    other_run = ctx.notes["manual"][2]
    flows.expect_api_error(404, lambda: flows.get(ctx.admin, ctx, "artifact-download", runId=other_run, uri=files[0]["uri"]))
    return [run["id"]]


def gated_flow(ctx, name):
    return flows.definition(ctx, name, [
        flows.step("a", flows.echo_prompt(), env_vars={"MARK_X": "MARK_A"}),
        flows.step("b", flows.echo_prompt(), after=["a"], env_vars={"MARK_X": "MARK_A"},
                   approval=True, approvers=[ctx.admin_id])])


def waiting_run(ctx, value, revision):
    """启动 Run，等待它进入 waiting，并返回 (run, 唯一的等待项)。"""
    run = flows.expect_waiting(ctx, flows.start(ctx, value, revision))
    waits = [w for w in flows.waits_of(ctx, run["id"]) if w["status"] == "open"]
    check(len(waits) == 1, f"等待项有 {len(waits)} 个")
    return run, waits[0]


def approval(ctx):
    value = gated_flow(ctx, "approval")
    revision = flows.publish(ctx, value)
    run, wait = waiting_run(ctx, value, revision)
    check(not flows.attempted(run, "b"), "b 在审批前有尝试")
    flows.expect_api_error(403, lambda: flows.resolve(ctx, wait["id"], "approve", api=ctx.member))
    key = str(uuid.uuid4())
    first = flows.resolve(ctx, wait["id"], "approve", key=key)
    second = flows.resolve(ctx, wait["id"], "approve", key=key)
    check(flows.same_decision(first, second), f"重复批准的结果不同：{first} {second}")
    expect_success(ctx, run["id"], ["a", "b"])
    rejected, wait = waiting_run(ctx, value, revision)
    flows.resolve(ctx, wait["id"], "reject")
    flows.expect_run(ctx, rejected["id"], "canceled", "approval_rejected")
    check(flows.wait_closed(flows.waits_of(ctx, rejected["id"]), wait["id"]), "拒绝后等待项没有关闭")
    canceled, wait = waiting_run(ctx, value, revision)
    flows.post(ctx.admin, ctx, "run-cancel", runId=canceled["id"])
    flows.expect_run(ctx, canceled["id"], "canceled")
    check(flows.wait_closed(flows.waits_of(ctx, canceled["id"]), wait["id"]), "取消后等待项没有关闭")
    return [run["id"], rejected["id"], canceled["id"]]


def parallel_gates(ctx):
    gated = {"approval": True, "approvers": [ctx.admin_id], "env_vars": {"MARK_X": "MARK_A"}}
    value = flows.definition(ctx, "two-gates", [flows.step("b", flows.echo_prompt(), **gated),
                                                flows.step("c", flows.echo_prompt(), **gated)])
    run = flows.expect_waiting(ctx, flows.start(ctx, value, flows.publish(ctx, value)))
    waits = {w["nodeId"]: w for w in flows.waits_of(ctx, run["id"])}
    check(sorted(waits) == ["b", "c"], f"等待项为 {sorted(waits)}")
    flows.resolve(ctx, waits["b"]["id"], "approve")
    client.poll_until(lambda: flows.node(flows.get_run(ctx, run["id"]), "b").get("status") == "succeeded",
                      timeout=flows.RUN_TIMEOUT, interval=3)
    again = flows.wait_run(ctx, run["id"], statuses=("waiting",) + flows.TERMINAL)
    check(again["status"] == "waiting", f"批准 b 后 Run 为 {again['status']}")
    ids = [w["id"] for w in flows.waits_of(ctx, run["id"])]
    check(ids == [waits["c"]["id"]], f"批准 b 后的等待项为 {ids}，期望只有 c")
    flows.resolve(ctx, waits["c"]["id"], "approve")
    expect_success(ctx, run["id"], ["b", "c"])
    return [run["id"]]


def webhook_trigger(ctx):
    value = env_a_echo(ctx, "webhook", trigger={"kind": "webhook"})
    flows.publish(ctx, value)
    run_id = started_route(ctx, value, fire(ctx, value))["runId"]
    run = expect_success(ctx, run_id, ["a"])
    check((run.get("trigger") or {}).get("kind") == "event", f"trigger 为 {run.get('trigger')}")
    url, secret = webhook(ctx, value)
    check(send_webhook(url, secret, bad=True)[0] == 401, "错误签名没有返回 401")
    return [run_id]


def cronjob(ctx, value):
    name = flows.flow_cronjob_name(ctx.workspace, value["id"])

    def read():
        try:
            return json.loads(ctx.kubectl("get", "cronjob", name, "--output", "json").stdout)
        except Exception:  # noqa: BLE001 - CronJob 还没有创建时 kubectl 返回非零
            return None
    return client.poll_until(read, timeout=ROUTE_TIMEOUT, interval=3)


def schedule(ctx):
    """发布每日定时编排，用手动 Job 触发一次。结束时暂停编排，避免 CronJob 每天启动真实模型 Run。"""
    trigger = {"kind": "schedule", "cron": flows.schedule_cron("daily", "09:00"), "timezone": "Asia/Shanghai"}
    value = env_a_echo(ctx, "schedule", trigger=trigger)
    flows.publish(ctx, value)
    try:
        run_ids = scheduled_run(ctx, value)
    finally:
        flows.post(ctx.admin, ctx, "definition-pause", definitionId=value["id"])
    client.poll_until(lambda: cronjob(ctx, value)["spec"].get("suspend") is True, timeout=ROUTE_TIMEOUT, interval=3)
    return run_ids


def scheduled_run(ctx, value):
    job = cronjob(ctx, value)
    check(job["spec"]["schedule"] == "0 9 * * *" and job["spec"].get("timeZone") == "Asia/Shanghai",
          f"CronJob 为 {job['spec'].get('schedule')} {job['spec'].get('timeZone')}")
    manual_job = "e2e-" + uuid.uuid4().hex[:8]
    ctx.kubectl("create", "job", manual_job, "--from", "cronjob/" + job["metadata"]["name"])
    try:
        runs = client.poll_until(lambda: flows.runs_of(ctx, value["id"]), timeout=ROUTE_TIMEOUT, interval=3)
    finally:
        ctx.kubectl("delete", "job", manual_job, "--ignore-not-found")
    run = expect_success(ctx, runs[0]["id"], ["a"])
    check(run["trigger"]["source"].startswith("flow-schedule:"), f"trigger 为 {run['trigger']}")
    return [run["id"]]


def pause_resume(ctx):
    hook = env_a_echo(ctx, "pause-hook", trigger={"kind": "webhook"})
    revision = flows.publish(ctx, hook)
    timed = env_a_echo(ctx, "pause-cron", trigger={"kind": "schedule", "cron": "0 9 * * *", "timezone": "UTC"})
    flows.publish(ctx, timed)
    try:
        cronjob(ctx, timed)
        flows.post(ctx.admin, ctx, "definition-pause", definitionId=hook["id"])
    finally:
        # 定时流程每天调用真实模型。发布后任何一步失败，都必须先暂停它，不能留下运行的 CronJob。
        flows.post(ctx.admin, ctx, "definition-pause", definitionId=timed["id"])
    event = fire(ctx, hook)
    paused = client.poll_until(lambda: flows.paused_outcome(receipt(ctx, hook, event)), timeout=ROUTE_TIMEOUT, interval=2)
    check(not any(r.get("runId") for r in paused.get("routes") or []), f"暂停后事件产生了 Run：{paused}")
    client.poll_until(lambda: cronjob(ctx, timed)["spec"].get("suspend") is True, timeout=ROUTE_TIMEOUT, interval=3)
    manual_run = expect_success(ctx, flows.start(ctx, hook, revision), ["a"])["id"]
    flows.post(ctx.admin, ctx, "definition-resume", definitionId=hook["id"])
    resumed = started_route(ctx, hook, fire(ctx, hook))["runId"]
    expect_success(ctx, resumed, ["a"])
    return [manual_run, resumed]


def sleeper(ctx, name, when_busy):
    prompt = ("Use the Bash tool to run exactly: sleep {{{input.seconds}}} && echo slept\n"
              "Then reply with only the text that the command printed.")
    return flows.definition(ctx, name, [flows.step("a", prompt, task_inputs=["seconds"])],
                            trigger={"kind": "webhook"}, policy={"timeoutMinutes": 10, "whenBusy": when_busy})


def busy(ctx):
    value = sleeper(ctx, "busy", "skip")
    revision = flows.publish(ctx, value)
    first = flows.start(ctx, value, revision, inputs={"seconds": "60"})
    client.poll_until(lambda: flows.node(flows.get_run(ctx, first), "a").get("status") == "running",
                      timeout=ROUTE_TIMEOUT, interval=2)
    skipped = route(ctx, value, fire(ctx, value, {"seconds": "1"}), lambda r: r.get("status") == "skipped")
    check(skipped.get("failure") == "skipped_busy", f"路由为 {skipped}")
    started = time.monotonic()
    extra = flows.start(ctx, value, revision, inputs={"seconds": "1"})
    check(extra != first and flows.elapsed(started) < 10, "忙时手动运行没有立即返回新的 runId")
    flows.post(ctx.admin, ctx, "run-cancel", runId=extra)
    saved = flows.get(ctx.admin, ctx, "definition-get", definitionId=value["id"])
    queued_value = {**value, "policy": {"timeoutMinutes": 10, "whenBusy": "queue"}}
    saved = flows.save(ctx, queued_value, expected=saved["revision"])
    flows.post(ctx.admin, ctx, "definition-publish", definitionId=value["id"], expectedRevision=saved["revision"])
    event = fire(ctx, value, {"seconds": "1"})
    check(flows.get_run(ctx, first)["status"] in flows.ACTIVE, "第一个 Run 在排队断言前已经结束")
    queued = started_route(ctx, value, event)["runId"]
    check(flows.get_run(ctx, first)["status"] in flows.TERMINAL, "第一个 Run 结束前，排队的 Run 已经开始")
    expect_success(ctx, first, ["a"])
    expect_success(ctx, queued, ["a"])
    return [first, extra, queued] + waiting_not_active(ctx)


def waiting_not_active(ctx):
    """waiting 的 Run 不算活动 Run：skip 策略下新的 Webhook 事件立即准入。"""
    value = flows.definition(ctx, "busy-gate", [flows.step("a", flows.echo_prompt(), env_vars={"MARK_X": "MARK_A"},
                                                           approval=True, approvers=[ctx.admin_id])],
                             trigger={"kind": "webhook"}, policy={"timeoutMinutes": 10, "whenBusy": "skip"})
    revision = flows.publish(ctx, value)
    held = flows.expect_waiting(ctx, flows.start(ctx, value, revision))["id"]
    admitted = started_route(ctx, value, fire(ctx, value))["runId"]
    for run_id in (held, admitted):
        flows.post(ctx.admin, ctx, "run-cancel", runId=run_id)
    return [held, admitted]


def cowork_event(ctx, event_id):
    return ctx.admin.request("GET", "/api/v1/cowork-events/event-get",
                             query={"workspaceId": ctx.workspace, "source": "cowork", "eventId": event_id})


def trial(ctx):
    value = env_a_echo(ctx, "trial")
    revision = flows.publish(ctx, value)
    draft = flows.get(ctx.admin, ctx, "definition-get", definitionId=value["id"])
    changed = {**value, "name": "E2E trial (draft)"}
    flows.save(ctx, changed, expected=draft["revision"])
    run = flows.post(ctx.admin, ctx, "run-trial", definitionId=value["id"], inputs={})
    check(run.get("trial") is True, "run-trial 返回的 Run 没有 trial=true")
    final = expect_success(ctx, run["id"], ["a"])
    check(not final.get("deliverTo"), "试运行冻结了结果去向")
    terminal = cowork_event(ctx, run["id"] + ":succeeded")["event"]["data"]
    check(terminal.get("trial") is True and "deliverTo" not in terminal, f"终态事件为 {terminal}")
    flows.expect_api_error(404, lambda: cowork_event(ctx, run["id"] + ":turn-completed"))
    summaries = flows.get(ctx.admin, ctx, "flow-summary-list")
    check({f["id"]: f.get("publishedRevision") for f in summaries}.get(value["id"]) == revision, "已发布版本号变了")
    flows.expect_api_error(403, lambda: flows.post(ctx.member, ctx, "run-trial", definitionId=value["id"], inputs={}))
    return [run["id"]]


def timeout(ctx):
    prompt = "Use the Bash tool to run exactly: sleep 120 && echo late\nThen reply with only: done"
    value = flows.definition(ctx, "timeout", [flows.step("a", prompt)], policy={"timeoutMinutes": 1})
    run = flows.expect_run(ctx, flows.start(ctx, value, flows.publish(ctx, value)), "failed", "run_timeout")
    return [run["id"]]


def budget(ctx):
    """第一步连续调用 3 次工具。预算取单步运行费用的一半，所以第一步一定超出预算。"""
    prompt = ("Use the Bash tool three times, one command per call, in this order: echo one; echo two; echo three.\n"
              "Then reply with only: done")
    usd = round(ctx.notes.get("step_cost_micros", 140000) * 0.5 / 1e6, 6)
    value = flows.definition(ctx, "budget", [flows.step("a", prompt), flows.step("b", flows.echo_prompt(), after=["a"])],
                             policy={"timeoutMinutes": 10, "budgetUsd": usd})
    run = flows.expect_run(ctx, flows.start(ctx, value, flows.publish(ctx, value)), "failed", "budget_exceeded")
    check(not flows.attempted(run, "b"), "超出预算后 b 仍有尝试")
    return [run["id"]]


def environment_guard(ctx):
    value = env_a_echo(ctx, "env-guard")
    flows.save(ctx, value)
    body = flows.expect_api_error(409, lambda: delete_environment(ctx, ctx.env_a))
    check(body.get("code") == "environment.in_use", f"错误码为 {body.get('code')}")
    users = {u["id"]: u for u in (body.get("data") or {}).get("users") or []}
    check(users.get(value["id"], {}).get("stepIds") == ["a"], f"使用方中没有 {value['id']} 的步骤 a")
    spare = save_environment(ctx, "e2e-spare-" + uuid.uuid4().hex[:6], {})
    delete_environment(ctx, spare)
    return []


def deliver(ctx):
    """OrbStack 没有 Lark 租户，只断言检查拒绝没有绑定的群。实际发送未端到端验证。

    群绑定存储已配置，但工作区没有绑定，所以错误码是 deliver_target_invalid。
    没有群绑定存储时，错误码是 deliver_target_unavailable。两者都表示不能投递。
    """
    value = env_a_echo(ctx, "deliver", deliver_to="oc_e2e_unbound")
    body = flows.expect_api_error(400, lambda: flows.post(ctx.admin, ctx, "definition-check", definition=value))
    check(any(code in body.get("info", "") for code in DELIVER_REFUSALS), f"检查结果为 {body.get('info')}")
    return []


# ---- 环境 ----

def environments(ctx, path="", method="GET", body=None, query=None):
    return ctx.admin.request(method, "/api/v1/environment-config" + path, body, query=query)


def save_environment(ctx, name, values):
    """创建环境并写入值，返回环境 id。"""
    env = environments(ctx, "/environments/save", "POST", {
        "environment": {"workspaceId": ctx.workspace, "name": name, "description": "Fusion Agents e2e"}, "expectedRevision": 0})
    for key, value in values.items():
        environments(ctx, "/platform-values/save", "POST",
                     {"environmentId": env["id"], "key": key, "value": value, "expectedRevision": 0})
    return env["id"]


def delete_environment(ctx, environment_id):
    current = next(e for e in environments(ctx, "/environments", query={"workspaceId": ctx.workspace})
                   if e["id"] == environment_id)
    environments(ctx, "/environments/delete", "POST", {"environmentId": environment_id, "expectedRevision": current["revision"]})


# 每个运行时在子进程环境中有一个只属于它的变量，提示词只打印变量名，不打印值。
RUNTIME_VARS = {"claude": "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "codex": "CODEX_CONFIG", "pi": "FUSION_PI_MODEL"}


def runtime_prompt():
    names = " ".join(RUNTIME_VARS.values())
    command = (f'mkdir -p outputs && echo "$MARK_X" > outputs/mark.txt && cat outputs/mark.txt && '
               f'for v in {names}; do printenv "$v" >/dev/null && echo "runtime-var:$v"; done')
    return (f"Run this shell command exactly:\n{command}\n"
            "Then reply with only the lines that the command printed, nothing else.")


def runtimes(ctx):
    """模型的协议决定运行时：anthropic-messages 用 claude，openai-responses 用 codex，
    openai-chat-completions 用 pi。三个并行步骤各用一个模型，检查环境变量、文件、用量和运行时。"""
    models = {m["runtime"]: f"{smoke.GATEWAY_ID}::{m['name']}" for m in smoke.CATALOG["models"]}
    steps = [flows.step(runtime, runtime_prompt(), env_vars={"MARK_X": "MARK_A"}, model=models[runtime])
             for runtime in RUNTIME_VARS]
    value = flows.definition(ctx, "runtimes", steps)
    run = expect_success(ctx, flows.start(ctx, value, flows.publish(ctx, value)), list(RUNTIME_VARS))
    for runtime, variable in RUNTIME_VARS.items():
        result, node = flows.result_of(run, runtime), flows.node(run, runtime)
        markers = {name for name in RUNTIME_VARS.values() if f"runtime-var:{name}" in result}
        check(MARK_A in result, f"{runtime} 的 result 不含 MARK_A：{result!r}")
        check(markers == {variable}, f"{runtime} 的运行时变量为 {sorted(markers)}，期望 {variable}")
        files = (node.get("output") or {}).get(flows.FILES) or []
        check([f["name"] for f in files] == ["mark.txt"], f"{runtime} 的 files 为 {files}")
        check(node["usage"].get("costMicros", 0) > 0, f"{runtime} 的用量没有费用：{node['usage']}")
    return [run["id"]]

def ensure_environments(ctx_admin, workspace):
    """返回 env-a 和 env-b 的 id。已有同名环境时复用。"""
    shell = flows.Context(ctx_admin, None, workspace, "", "", "", None)
    existing = {e["name"]: e["id"] for e in environments(shell, "/environments", query={"workspaceId": workspace})}
    return tuple(existing.get(name) or save_environment(shell, name, {key: mark})
                 for name, key, mark in (("e2e-env-a", "MARK_A", MARK_A), ("e2e-env-b", "MARK_B", MARK_B)))


SCENARIOS = [
    ("manual", manual), ("rerun", rerun), ("cross-environment", cross_environment), ("artifacts", artifacts),
    ("approval", approval), ("parallel-gates", parallel_gates), ("webhook", webhook_trigger),
    ("schedule", schedule), ("pause-resume", pause_resume), ("busy", busy), ("trial", trial),
    ("timeout", timeout), ("budget", budget), ("environment-guard", environment_guard),
    ("deliver", deliver), ("runtimes", runtimes),
]
# 这些场景读取 manual 场景保存的结果。只选择它们时，run.selected 自动加入 manual。
REQUIRES = {"rerun": "manual", "artifacts": "manual"}
