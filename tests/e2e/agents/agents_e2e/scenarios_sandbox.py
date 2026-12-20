"""Fusion Agents e2e：每个 Run 在自己的 Sandbox 中执行。

每个场景接收 flows.Context，返回本场景产生的 runId 列表。Sandbox 资源按 fusion.io/run-id 标签查询。
- sandbox-reclaimed：Run 成功后，它的 Sandbox CR、Pod、Service、NetworkPolicy 和 Secret 都被删除。
- wait-releases-sandbox：waiting 的 Run 没有 Sandbox；批准后在实例 2 的新 Sandbox 中完成，然后被删除。
- cancel-waiting：取消 waiting 的 Run 时不创建 Sandbox。
- workspace-cap：工作区同时最多有上限个 Sandbox，多出的 Run 排队，前面的 Run 结束后开始。
- orphan-reaped：控制面没有记录的 Sandbox 被回收器删除。
- sandbox-lost：运行中的 Sandbox 被删除后，Run 以 sandbox_lost 失败，执行中的步骤结果未知。
- restart-keeps-sandbox：控制面重启不影响运行中的 Run，Run 在同一个 Sandbox 中完成。
"""

import time

import client
import flows
import sandboxes
import scenarios
import scenarios_refs
from flows import check

# 与 environments/agents-e2e.yaml 的 automation.sandbox.maxPerWorkspace 相同。
WORKSPACE_CAP = 4
# 回收器每分钟运行一次。
REAP_TIMEOUT = 150
SLEEP_PROMPT = "Use the Bash tool to run exactly: sleep {seconds} && echo $MARK_X\nThen reply with only the text that the command printed, nothing else."


def sleep_flow(ctx, name, seconds):
    return flows.definition(ctx, name, [flows.step("a", SLEEP_PROMPT.format(seconds=seconds), env_vars={"MARK_X": "MARK_A"})])


def wait_running(ctx, run_id):
    value = flows.wait_run(ctx, run_id, statuses=("running",) + flows.TERMINAL)
    check(value["status"] == "running", f"Run {run_id} 为 {value['status']}/{value.get('failure', '')}，期望 running")
    return value


def wait_sandbox(run_id, timeout=120):
    """等待 Run 的 Sandbox CR 出现，返回实例序号列表。"""
    return client.poll_until(lambda: sandboxes.incarnations(run_id) or None, timeout=timeout, interval=1)


def psql(ctx, sql):
    """在内置 PostgreSQL 中执行 SQL。SQL 只含测试生成的 ID。"""
    return ctx.kubectl("exec", "statefulset/fusion-postgresql", "--", "sh", "-c", 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "$0"', sql).stdout


def sandbox_reclaimed(ctx):
    value = scenarios.env_a_echo(ctx, "sandbox-reclaimed")
    run_id = flows.start(ctx, value, flows.publish(ctx, value))
    check(wait_sandbox(run_id) == [1], f"第一个 Sandbox 的实例序号为 {sandboxes.incarnations(run_id)}")
    run = scenarios.expect_success(ctx, run_id, ["a"])
    check(run.get("runtimeGeneration") == 1, f"Run 的 runtimeGeneration 为 {run.get('runtimeGeneration')}")
    seconds = sandboxes.wait_reclaimed(run_id)
    print(f"    Run 结束后 {seconds:.1f}s 删除了全部 Sandbox 资源", flush=True)
    return [run_id]


def wait_releases_sandbox(ctx):
    value = scenarios.gated_flow(ctx, "wait-releases")
    run, wait = scenarios.waiting_run(ctx, value, flows.publish(ctx, value))
    sandboxes.wait_reclaimed(run["id"])
    check(flows.get_run(ctx, run["id"])["status"] == "waiting", "删除 Sandbox 后 Run 不是 waiting")
    flows.resolve(ctx, wait["id"], "approve")
    check(wait_sandbox(run["id"]) == [2], f"批准后的实例序号为 {sandboxes.incarnations(run['id'])}，期望 [2]")
    done = scenarios.expect_success(ctx, run["id"], ["a", "b"])
    check(done.get("runtimeGeneration") == 2, f"恢复后 runtimeGeneration 为 {done.get('runtimeGeneration')}，期望 2")
    sandboxes.wait_reclaimed(run["id"])
    return [run["id"]]


def cancel_waiting(ctx):
    value = scenarios.gated_flow(ctx, "cancel-waiting")
    run, wait = scenarios.waiting_run(ctx, value, flows.publish(ctx, value))
    sandboxes.wait_reclaimed(run["id"])
    flows.post(ctx.admin, ctx, "run-cancel", runId=run["id"])
    flows.expect_run(ctx, run["id"], "canceled")
    check(flows.wait_closed(flows.waits_of(ctx, run["id"]), wait["id"]), "取消后等待项没有关闭")
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        check(sandboxes.resources(run["id"]) == [], f"取消 waiting 的 Run 创建了 {sandboxes.resources(run['id'])}")
        time.sleep(1)
    return [run["id"]]


def workspace_cap(ctx):
    """启动上限 + 1 个 Run。任何时候 Sandbox 不超过上限；最后一个 Run 排队，等前面的 Run 结束后开始。"""
    value = sleep_flow(ctx, "workspace-cap", 45)
    revision = flows.publish(ctx, value)
    flows.wait_idle(ctx)
    run_ids = [flows.start(ctx, value, revision) for _ in range(WORKSPACE_CAP + 1)]
    peak, queued_at_peak = 0, False
    deadline = time.monotonic() + flows.RUN_TIMEOUT
    while time.monotonic() < deadline:
        count = sandboxes.workspace_sandboxes(ctx.workspace)
        check(count <= WORKSPACE_CAP, f"工作区同时有 {count} 个 Sandbox，上限是 {WORKSPACE_CAP}")
        statuses = [flows.get_run(ctx, run_id)["status"] for run_id in run_ids]
        if count == WORKSPACE_CAP and statuses.count("queued") == 1:
            queued_at_peak = True
        peak = max(peak, count)
        if all(status in flows.TERMINAL for status in statuses):
            break
        time.sleep(2)
    check(peak == WORKSPACE_CAP and queued_at_peak, f"峰值 {peak} 个 Sandbox，上限时有 Run 排队：{queued_at_peak}")
    for run_id in run_ids:
        scenarios.expect_success(ctx, run_id, ["a"])
    return run_ids


def orphan_reaped(ctx):
    """删除控制面对 Run 当前 Sandbox 的记录，并让 Run 失败。删除时 Sandbox 不属于任何记录，回收器删除它。"""
    value = sleep_flow(ctx, "orphan", 240)
    run_id = flows.start(ctx, value, flows.publish(ctx, value))
    wait_running(ctx, run_id)
    psql(ctx, f"BEGIN; DELETE FROM cowork_run_sandboxes WHERE run_id='{run_id}'; "
              f"UPDATE cowork_dag_runs SET status='failed',body=body||'{{\"status\":\"failed\",\"failure\":\"e2e_orphan\"}}'::jsonb WHERE id='{run_id}'; COMMIT;")
    check(sandboxes.resources(run_id) != [], "删除记录后 Sandbox 已不在，回收器没有可回收的对象")
    seconds = sandboxes.wait_reclaimed(run_id, timeout=REAP_TIMEOUT)
    print(f"    回收器在 {seconds:.1f}s 后删除了孤儿 Sandbox", flush=True)
    return [run_id]


def sandbox_lost(ctx):
    """运行中的 Sandbox 被删除（例如节点丢失）后，宽限期过后 Run 以 sandbox_lost 失败，执行中的步骤为 unknown。"""
    value = sleep_flow(ctx, "sandbox-lost", 240)
    run_id = flows.start(ctx, value, flows.publish(ctx, value))
    wait_running(ctx, run_id)
    client.poll_until(lambda: flows.node(flows.get_run(ctx, run_id), "a").get("status") == "running", timeout=120, interval=2)
    ctx.kubectl("delete", "sandboxes.agents.x-k8s.io", "-l", f"{sandboxes.RUN_LABEL}={run_id}", "--wait=false")
    run = flows.expect_run(ctx, run_id, "failed", "sandbox_lost")
    node = flows.node(run, "a")
    check(node.get("status") == "unknown", f"步骤 a 为 {node.get('status')}，期望 unknown")
    sandboxes.wait_reclaimed(run_id)
    return [run_id]


def restart_keeps_sandbox(ctx):
    """控制面重启时 Run 的 Sandbox 继续运行，重启后的控制面按保存的 Handle 观察并删除它。"""
    value = sleep_flow(ctx, "restart-keeps", 40)
    run_id = flows.start(ctx, value, flows.publish(ctx, value))
    wait_running(ctx, run_id)
    scenarios_refs.restart_control_plane(ctx)
    run = scenarios.expect_success(ctx, run_id, ["a"])
    check(run.get("runtimeGeneration") == 1, f"重启后 runtimeGeneration 为 {run.get('runtimeGeneration')}，期望 1")
    sandboxes.wait_reclaimed(run_id)
    return [run_id]


SCENARIOS = [
    ("sandbox-reclaimed", sandbox_reclaimed), ("wait-releases-sandbox", wait_releases_sandbox),
    ("cancel-waiting", cancel_waiting), ("workspace-cap", workspace_cap), ("orphan-reaped", orphan_reaped),
    ("sandbox-lost", sandbox_lost), ("restart-keeps-sandbox", restart_keeps_sandbox),
]
# workspace-cap 需要工作区没有其他 Run；restart-keeps-sandbox 重启控制面。
EXCLUSIVE = ("workspace-cap", "restart-keeps-sandbox")
