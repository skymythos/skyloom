"""十二条 Run 旅程。产品显示错误用 JourneyFailure，到不了终态用 Unverified。"""

import json
import os
import subprocess
import sys
import uuid
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import seed  # noqa: E402

import bugs
import execute
import flows

CACHE = {}


def _local():
    if "local" not in CACHE:
        CACHE["local"] = execute.ensure_local()
    return CACHE["local"]


def _executor():
    if "exec" not in CACHE:
        CACHE["exec"] = execute.ensure_executor(_local())
    return CACHE["exec"]


def _publish_start(target, name, nodes, state=None):
    value = flows.definition(target.workspace, target.environment, name, nodes, state)
    definition_id, revision = flows.publish(target.api, target.workspace, value)
    return flows.start(target.api, target.workspace, definition_id, revision)


def _queued():
    if "queued" not in CACHE:
        target = _local()
        nodes = [flows.node("collect", "收集素材", "列出今天的条目。", target.agent_ref, outputs=flows.result_output())]
        CACHE["queued"] = _publish_start(target, "验收列表", nodes)
    return _local(), CACHE["queued"]


def _require_same(api_status, db_status, run_id):
    if api_status != db_status:
        raise execute.JourneyFailure(f"{run_id} 的接口状态 {api_status} 与数据库 {db_status} 不一致")


def _detail(target, run_id, title):
    view = execute.page(target, f"/w/{target.workspace}/agents/runs/{run_id}", run_id, 1440, wait=title)
    if run_id not in view["url"] or title not in view["bodyText"]:
        raise execute.JourneyFailure(f"详情页不是 {title}")
    return view


def _list_view(target, run_id):
    view = execute.page(target, f"/w/{target.workspace}/agents/runs", run_id, 1920)
    if run_id not in (view["bodyText"] + view["rowText"]):
        raise execute.JourneyFailure("列表页没有这次运行")
    if view["resultDisplay"] == "none":
        raise execute.JourneyFailure("列表结论在 1920 视口不可见")
    return view


def j1():
    target, run_id = _queued()
    item = execute.run_list_item(target, run_id)
    status, _, _ = execute.db_run(target, run_id)
    _require_same(item.get("status"), status, run_id)
    view = _list_view(target, run_id)
    if status in ("failed", "canceled"):
        error = bugs.list_failure_error(status, item.get("conclusion"), view["rowText"], [bugs.SUCCESS])
        if error:
            raise execute.JourneyFailure(error)
    elif bugs.SUCCESS in (view["rowText"] or ""):
        raise execute.JourneyFailure(f"列表行显示了成功摘要：{bugs.SUCCESS}")


def j2():
    target, run_id = _queued()
    run = execute.run_get(target, run_id)
    status, _, _ = execute.db_run(target, run_id)
    _require_same(run.get("status"), status, run_id)
    view = _detail(target, run_id, "验收列表")
    if status == "running" and "运行中" not in view["bodyText"] and "正在运行" not in view["bodyText"]:
        raise execute.JourneyFailure("详情页没有显示正在执行")


def _failed_pair():
    if "failed" in CACHE:
        return CACHE["failed"]
    target = _executor()
    nodes = [
        flows.node("collect", "收集素材", "FUSION_ACCEPT_SUCCEED", target.agent_ref, outputs=flows.result_output()),
        flows.node("summarize", "撰写摘要", "FUSION_ACCEPT_FAIL_NODE", target.agent_ref, after="collect", outputs=flows.result_output()),
    ]
    run_id = _publish_start(target, "验收失败运行", nodes)
    run = execute.poll_run(target, run_id, {"failed", "canceled", "succeeded"}, 240)
    _, failure, body = execute.db_run(target, run_id)
    succeeded = [node for node in body.get("nodes") or [] if node.get("status") == "succeeded" and bugs.SUCCESS in json.dumps(node.get("output"), ensure_ascii=False)]
    failed = [node for node in body.get("nodes") or [] if node.get("status") == "failed"]
    if run.get("status") != "failed" or not succeeded or not failed:
        raise execute.Unverified([
            "没有走到「先成功、再失败」的终态，不能观察列表结论。",
            f"status={run.get('status')} failure={failure or run.get('failure')}",
        ])
    CACHE["failed"] = (target, run_id, body)
    return CACHE["failed"]


def j4():
    target, run_id, body = _failed_pair()
    status, _, db_body = execute.db_run(target, run_id)
    if status != "failed" or db_body.get("status") != "failed":
        raise execute.JourneyFailure(f"数据库状态不是 failed：{status}")
    item = execute.run_list_item(target, run_id)
    view = _list_view(target, run_id)
    error = bugs.list_failure_error(status, _text(item.get("conclusion")), view["rowText"], [bugs.SUCCESS])
    if error:
        raise execute.JourneyFailure(error)
    if bugs.SUCCESS in json.dumps(body.get("nodes"), ensure_ascii=False) and bugs.SUCCESS in (view["rowText"] or ""):
        raise execute.JourneyFailure(f"列表行显示了更早步骤的成功摘要：{bugs.SUCCESS}")


def _text(value):
    if value is None:
        return ""
    if isinstance(value, str):
        return value
    return json.dumps(value, ensure_ascii=False)


def _retry():
    if "retry" in CACHE:
        return CACHE["retry"]
    target = _executor()
    prompt = f"FUSION_ACCEPT_FAIL_ONCE {uuid.uuid4().hex}"
    nodes = [flows.node("once", "重试一步", prompt, target.agent_ref, retries="1", outputs=flows.result_output())]
    run_id = _publish_start(target, "验收重试", nodes)
    run = execute.poll_run(target, run_id, {"succeeded", "failed", "canceled"}, 240)
    _, _, body = execute.db_run(target, run_id)
    attempts = ((body.get("nodes") or [{}])[0].get("attempts") or [])
    failed = [item for item in attempts if item.get("status") == "failed"]
    if len(attempts) < 2 or not failed:
        raise execute.Unverified([
            "没有产生失败后再成功的两次尝试。",
            f"status={run.get('status')} attempts={len(attempts)}",
        ])
    CACHE["retry"] = (target, run_id, attempts)
    return CACHE["retry"]


def j3():
    target, run_id, attempts = _retry()
    failed = [item for item in attempts if item.get("status") == "failed"]
    view = _detail(target, run_id, "验收重试")
    error = bugs.timeline_error(view["activityText"] or view["bodyText"], len(failed))
    if error:
        raise execute.JourneyFailure(error)
    error = bugs.attempt_times_error(view["attemptText"] or view["bodyText"])
    if error:
        raise execute.JourneyFailure(error)


def j5():
    target, run_id, attempts = _retry()
    ordered = sorted(attempts, key=lambda item: item.get("number") or 0)
    if ordered[0].get("status") != "failed" or not ordered[0].get("finishedAt"):
        raise execute.JourneyFailure("第一次尝试没有失败或没有结束时间")
    if ordered[-1].get("status") != "succeeded":
        raise execute.JourneyFailure("最后一次尝试没有成功")
    view = _detail(target, run_id, "验收重试")
    error = bugs.attempt_times_error(view["attemptText"] or view["bodyText"])
    if error:
        raise execute.JourneyFailure(error)


def _delete_sandbox(run_id):
    context = os.environ.get("FUSION_KUBE_CONTEXT", "kind-fusion")
    listed = subprocess.run(["kubectl", "--context", context, "get", "sandboxes.agents.x-k8s.io", "-A", "-o", "json"], capture_output=True, text=True, check=False)
    if listed.returncode != 0:
        raise execute.Unverified([listed.stderr.strip() or "列不出 Sandbox", "跳过了 Sandbox 丢失后的尝试关闭。"])
    matched = []
    for item in json.loads(listed.stdout).get("items") or []:
        if run_id in json.dumps(item.get("metadata") or {}):
            matched.append((item["metadata"]["namespace"], item["metadata"]["name"]))
    if not matched:
        raise execute.Unverified(["找不到带有这次 Run ID 的 Sandbox", "跳过了删除 Sandbox 后的失败终态。"])
    for namespace, name in matched:
        deleted = subprocess.run(["kubectl", "--context", context, "-n", namespace, "delete", "sandbox", name, "--wait=false"], check=False)
        if deleted.returncode != 0:
            raise execute.JourneyFailure(f"删除 Sandbox {name} 失败")


def j6():
    target = _executor()
    if target.kind != "e2e":
        raise execute.Unverified(["本地替身没有 Sandbox，跳过了丢失后的尝试关闭和失败文案。"])
    nodes = [flows.node("hang", "挂起", "FUSION_ACCEPT_HANG", target.agent_ref, outputs=flows.result_output())]
    run_id = _publish_start(target, "验收 Sandbox 丢失", nodes)
    run = execute.poll_run(target, run_id, {"running"}, 180)
    if run.get("status") != "running":
        raise execute.Unverified([f"挂起步骤没有进入 running：{run.get('status')} {run.get('failure')}", "跳过了删除 Sandbox。"])
    _delete_sandbox(run_id)
    run = execute.poll_run(target, run_id, {"sandbox_lost"}, 240)
    _, failure, body = execute.db_run(target, run_id)
    if failure != "sandbox_lost" and run.get("failure") != "sandbox_lost":
        raise execute.Unverified([f"终态失败码不是 sandbox_lost：{failure or run.get('failure')}"])
    attempts = []
    for node in body.get("nodes") or []:
        attempts.extend(node.get("attempts") or [])
    error = execute_open(attempts)
    view = _detail(target, run_id, "验收 Sandbox 丢失")
    page_error = bugs.repeated_code_error(view["bodyText"], "sandbox_lost") or bugs.raw_code_headline_error(view["bodyText"], "sandbox_lost")
    found = [item for item in (error, page_error) if item]
    if found:
        raise execute.JourneyFailure("\n".join(found))


def execute_open(attempts):
    return bugs.open_attempt_error(attempts)


def j7():
    target, run_id = _queued()
    status, _, _ = execute.db_run(target, run_id)
    if status != "queued":
        raise execute.Unverified([
            f"数据库状态不是 queued：{status}",
            "跳过了排队显示核对。本地替身没有停在排队。",
        ])
    run = execute.run_get(target, run_id)
    _require_same(run.get("status"), status, run_id)
    view = _detail(target, run_id, "验收列表")
    error = bugs.queued_shown_as_running_error(status, view["bodyText"])
    if error:
        raise execute.JourneyFailure(error)


def j8():
    target = _executor()
    nodes = [flows.node(
        "keep", "记住状态", "FUSION_ACCEPT_STATE\n已有状态：{{{input.previous_state}}}", target.agent_ref,
        outputs=flows.state_output(),
    )]
    nodes[0]["inputs"] = [{"name": "previous_state", "type": "object", "required": False, "source": "task:previous_state"}]
    state = {"from": "worknode:keep:state", "input": "previous_state"}
    value = flows.definition(target.workspace, target.environment, "验收跨运行状态", nodes, state)
    definition_id, revision = flows.publish(target.api, target.workspace, value)
    first = flows.start(target.api, target.workspace, definition_id, revision)
    first_run = execute.poll_run(target, first, {"succeeded", "failed", "canceled"}, 240)
    _, _, body = execute.db_run(target, first)
    output = ((body.get("nodes") or [{}])[0].get("output") or {}).get("state")
    if first_run.get("status") != "succeeded" or not isinstance(output, dict) or output.get("marker") != "accept":
        raise execute.Unverified(["模型输出没有进入 state，不能证明跨运行状态。", f"status={first_run.get('status')} state={output!r}"])
    second = flows.start(target.api, target.workspace, definition_id, revision)
    second_run = execute.poll_run(target, second, {"succeeded", "failed", "canceled"}, 240)
    loaded = (second_run.get("state") or {}).get("status")
    marker = ((second_run.get("inputs") or {}).get("previous_state") or {}).get("marker")
    if loaded != "loaded" or marker != "accept" or first == second:
        raise execute.JourneyFailure(f"第二次运行没有载入上一次状态：status={loaded} marker={marker}")
    _detail(target, second, "验收跨运行状态")


def j9():
    target = _executor()
    nodes = [flows.node("write", "写出结果", "FUSION_ACCEPT_JSON", target.agent_ref, outputs=flows.result_output())]
    run_id = _publish_start(target, "验收原始 JSON", nodes)
    run = execute.poll_run(target, run_id, {"succeeded", "failed", "canceled"}, 240)
    _, _, body = execute.db_run(target, run_id)
    output = json.dumps(((body.get("nodes") or [{}])[0].get("output") or {}), ensure_ascii=False)
    if run.get("status") != "succeeded" or bugs.JSON_HEADLINE not in output:
        raise execute.Unverified([
            "步骤没有成功产出 JSON 结果，不能观察页面上的原始 JSON。",
            f"status={run.get('status')} failure={run.get('failure')}",
        ])
    view = _detail(target, run_id, "验收原始 JSON")
    if bugs.JSON_HEADLINE not in view["bodyText"]:
        raise execute.Unverified(["页面没有 JSON 步骤输出。", "跳过了原始 JSON 展示核对。"])
    error = bugs.raw_json_output_error(view["bodyText"])
    if error:
        raise execute.JourneyFailure(error)


def _succeeded_count(body):
    return len([node for node in body.get("nodes") or [] if node.get("status") == "succeeded"])


def j10():
    target, run_id, body = _failed_pair()
    succeeded = _succeeded_count(body)
    total = len(body.get("nodes") or [])
    if succeeded < 1 or total <= succeeded:
        raise execute.Unverified([
            "没有同时存在成功步骤和失败步骤，不能观察已完成数量。",
            f"succeeded={succeeded} total={total}",
        ])
    view = _detail(target, run_id, "验收失败运行")
    error = bugs.completed_count_error(view["bodyText"], succeeded, total)
    if error:
        raise execute.JourneyFailure(error)


def _run_create(api, workspace, definition_id, revision, key):
    return api.send("POST", "/api/v1/cowork/run-create", {
        "workspaceId": workspace, "definitionId": definition_id, "revision": revision, "inputs": {},
    }, key=key, raw=True)


def _unpublished_error(target):
    nodes = [flows.node("collect", "收集素材", "列出今天的条目。", target.agent_ref, outputs=flows.result_output())]
    value = flows.definition(target.workspace, target.environment, "验收未发布", nodes)
    saved = target.api.send("POST", "/api/v1/cowork/definition-save", {
        "workspaceId": target.workspace, "definition": value, "expectedRevision": 0})
    status, payload = _run_create(target.api, target.workspace, value["id"], saved["revision"], str(uuid.uuid4()))
    return bugs.unpublished_admission_error(status, payload)


def _key_row(api, workspace):
    rows = api.send("GET", "/api/v1/workspace-llmcredential/status", query={"workspaceId": workspace, "gatewayId": seed.GATEWAY["id"]}) or []
    return next((row for row in rows if row.get("gatewayId") == seed.GATEWAY["id"]), None)


def _missing_key_errors(target):
    current = _key_row(target.api, target.workspace)
    if not current or not current.get("configured"):
        raise execute.Unverified(["工作区没有 Workspace Key，不能观察缺 Key 的准入错误。", "跳过了缺 Key 的请求。"])
    nodes = [flows.node("collect", "收集素材", "列出今天的条目。", target.agent_ref, outputs=flows.result_output())]
    definition_id, revision = flows.publish(target.api, target.workspace, flows.definition(
        target.workspace, target.environment, "验收缺密钥", nodes))
    idempotency = str(uuid.uuid4())
    try:
        target.api.send("POST", "/api/v1/workspace-llmcredential/delete", {
            "workspaceId": target.workspace, "gatewayId": seed.GATEWAY["id"], "expectedRevision": current.get("revision", 0)})
        status, payload = _run_create(target.api, target.workspace, definition_id, revision, idempotency)
    finally:
        seed.ensure_workspace_key(target.api, target.workspace)
    found = [bugs.missing_key_admission_error(status, payload), bugs.replay_collapsed_error(*_run_create(
        target.api, target.workspace, definition_id, revision, idempotency))]
    return [item for item in found if item]


def j11():
    target = _local()
    missing = _unpublished_error(target)
    errors = [item for item in (missing, *_missing_key_errors(target)) if item]
    if errors:
        raise execute.JourneyFailure("\n".join(errors))


def j12():
    """投递旅程：假飞书只在 HTTP 边界，覆盖私聊重试、已知成员和失去权限的所有者。"""
    root = Path(__file__).resolve().parents[3]
    completed = subprocess.run(
        ["go", "test", "-count=1", "-timeout", "180s", "-run", "TestFlowDeliveryJourney",
         "./components/control-plane/internal/channel/conversation/"],
        cwd=root, check=False, text=True, capture_output=True,
    )
    sys.stdout.write(completed.stdout)
    if completed.returncode != 0:
        sys.stderr.write(completed.stderr)
        raise execute.JourneyFailure("投递旅程失败")


JOURNEYS = {
    "J1": j1, "J2": j2, "J3": j3, "J4": j4, "J5": j5, "J6": j6, "J7": j7, "J8": j8,
    "J9": j9, "J10": j10, "J11": j11, "J12": j12,
}
