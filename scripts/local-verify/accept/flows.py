"""经产品 API 保存、发布并创建 Run。"""

import sys
import uuid
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import seed  # noqa: E402


def node(node_id, name, task, agent_ref, after=None, retries="0", outputs=None):
    inputs = []
    if after:
        inputs = [{"name": f"{after}_result", "type": "string", "required": True, "source": f"worknode:{after}:result"}]
    return {
        "id": node_id, "name": name, "task": task, "managedAgentRef": agent_ref, "inputs": inputs,
        "outputs": outputs or [], "timeout": "5m", "retries": retries,
    }


def result_output():
    return [{"name": "result", "type": "string", "required": True}]


def state_output():
    return result_output() + [{"name": "state", "type": "object", "required": True}]


def definition(workspace, environment, name, nodes, state=None):
    edges = []
    for item in nodes:
        for field in item["inputs"]:
            if field["source"].startswith("worknode:") and field["type"] == "string":
                edges.append({"source": field["source"].split(":")[1], "target": item["id"]})
    value = {
        "id": "accept-" + uuid.uuid4().hex[:12], "workspaceId": workspace, "name": name,
        "description": "Run 验收", "revision": 0, "executionClass": "job", "authoringVersion": 2, "activation": "manual",
        "workGraph": {"workNodes": nodes, "edges": edges}, "environmentId": environment,
        "policy": {"timeoutMinutes": 10}, "trigger": {"kind": "manual"},
    }
    if state:
        value["state"] = state
    return value


def publish(api, workspace, value):
    saved = api.send("POST", "/api/v1/cowork/definition-save", {
        "workspaceId": workspace, "definition": value, "expectedRevision": 0, "draftOnly": True})
    published = api.send("POST", "/api/v1/cowork/definition-publish", {
        "workspaceId": workspace, "definitionId": value["id"], "expectedRevision": saved["revision"]})
    revision = published["definition"]["revision"]
    if not isinstance(revision, int) or revision < 1:
        raise RuntimeError(f"发布没有返回版本号：{published}")
    return value["id"], revision


def start(api, workspace, definition_id, revision):
    run = api.send("POST", "/api/v1/cowork/run-create", {
        "workspaceId": workspace, "definitionId": definition_id, "revision": revision, "inputs": {}})
    return run["id"]


def prepare_local(api, workspace):
    """本地栈需要假网关、Workspace Key 和运行环境。这些都走产品 API。"""
    seed.ensure_model(api)
    seed.ensure_workspace_key(api, workspace)
    return seed.ensure_environment(api, workspace)
