"""在 OrbStack 上用真实模型冒烟单节点 Fusion Agents 运行。

前置条件：deploy-agents-e2e.sh 已安装环境，写入 credentials.env，并把 ApiGo 密钥配置为平台 LLM 凭据。
脚本验证 4 项：模型选择、ANTHROPIC_AUTH_TOKEN 鉴权、fusion/usage 按单次调用上报、
工具权限自动批准并能写入工作目录。

每个 Run 的 Sandbox 在 Run 结束时删除，所以探针在 Control Plane Pod 内运行：Sandbox 使用同一个镜像，
有同样的 claude-agent-acp。探针需要的模型密钥由本脚本从 ~/.config/fusion/llm-api-key 读取，
只经 kubectl exec 的 stdin 交给探针，不进入 argv 或输出。
"""

import hashlib
import json
import os
import pathlib
import subprocess
import sys
import time
import urllib.request
import uuid

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import client  # noqa: E402

ROOT = pathlib.Path(__file__).resolve().parents[4]
STATE = pathlib.Path(os.environ.get("FUSION_AGENTS_E2E_STATE", ROOT / "deploy/.local/agents-e2e"))
KUBE_CONTEXT = os.environ.get("FUSION_KUBE_CONTEXT", "orbstack")
NAMESPACE = os.environ.get("FUSION_HELM_NAMESPACE", "fusion")
# 网关和模型清单与 deploy-agents-e2e.sh 写入平台 LLM 网关的清单是同一个文件。
CATALOG = json.loads((pathlib.Path(__file__).resolve().parent / "models.json").read_text(encoding="utf-8"))
GATEWAY_ID, MODEL = CATALOG["gatewayId"], "claude-sonnet-5"
MODEL_REF = f"{GATEWAY_ID}::{MODEL}"
TERMINAL = ("succeeded", "failed", "canceled")
# 探针的引导代码：stdin 第一行是模型分配 JSON，其余是 acp_probe.py。argv 中没有密钥。
PROBE_BOOTSTRAP = ("import sys\n"
                   "line = sys.stdin.readline()\n"
                   "source = sys.stdin.read()\n"
                   "exec(compile(source, 'acp_probe.py', 'exec'), {'__name__': '__main__', 'PROBE_MODEL_LINE': line})")


class SetupError(RuntimeError):
    """环境缺少 deploy-agents-e2e.sh 应该写入的配置。"""

def kubectl(*args, **kwargs):
    return subprocess.run(["kubectl", "--context", KUBE_CONTEXT, "--namespace", NAMESPACE, *args],
                          check=True, capture_output=True, text=True, **kwargs)


def reachable(base_url):
    try:
        with urllib.request.urlopen(base_url + "/readyz", timeout=3):
            return True
    except OSError:
        return False


def ensure_port_forward(base_url):
    """base_url 不可达时启动 port-forward，并返回该进程（可达时返回 None）。"""
    if reachable(base_url):
        return None
    port = base_url.rsplit(":", 1)[1]
    process = subprocess.Popen(["kubectl", "--context", KUBE_CONTEXT, "--namespace", NAMESPACE, "port-forward",
                                "service/fusion-http", f"{port}:8080"],
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    client.poll_until(lambda: reachable(base_url), timeout=60, interval=1)
    return process


def ensure_model_admission(api):
    """确认平台 LLM 网关含清单中的全部模型，并且平台凭据已经配置。

    所有运行都使用工作区密钥，没有时使用平台密钥，所以准入不需要用户凭据。
    deploy-agents-e2e.sh 写入网关和平台凭据；本函数只检查，不修改配置。
    """
    hint = "请重新运行 tests/e2e/agents/deploy-agents-e2e.sh"
    try:
        gateway = api.request("GET", "/api/v1/llm-gateway/get", query={"id": GATEWAY_ID}) or {}
    except client.APIError as error:
        if error.status != 404:
            raise
        raise SetupError(f"平台 LLM 网关 {GATEWAY_ID} 不存在；{hint}") from None
    missing = {m["name"] for m in CATALOG["models"]} - {m.get("logicalName") for m in gateway.get("models") or []}
    if missing:
        raise SetupError(f"平台 LLM 网关 {GATEWAY_ID} 缺少模型 {sorted(missing)}；{hint}")
    status = api.request("GET", "/api/v1/platform-llm-credential/status", query={"gatewayId": GATEWAY_ID}) or []
    if not any(item.get("gatewayId") == GATEWAY_ID and item.get("configured") for item in status):
        raise SetupError(f"平台 LLM 网关 {GATEWAY_ID} 没有平台凭据；{hint}")


def probe_model(ref=MODEL_REF, key_file=None):
    """返回探针使用的模型分配。密钥默认从 ~/.config/fusion/llm-api-key 读取，与本地部署脚本相同。"""
    path = pathlib.Path(key_file) if key_file else pathlib.Path.home() / ".config" / "fusion" / "llm-api-key"
    try:
        secret = path.read_text(encoding="utf-8").rstrip()
    except OSError:
        raise SetupError(f"ApiGo 密钥文件不可读：{path}") from None
    if not secret:
        raise SetupError(f"ApiGo 密钥文件为空：{path}")
    gateway_id, _, name = ref.partition("::")
    model = next(m for m in CATALOG["models"] if gateway_id == GATEWAY_ID and m["name"] == name)
    # 与 Control Plane 的 RuntimeBaseURL 相同：OpenAI 协议的模型加 /v1。
    base_url = CATALOG["baseUrl"] + ("/v1" if model["protocol"].startswith("openai-") else "")
    return {"modelId": model["modelId"], "baseUrl": base_url, "secret": secret}


def probe_input(script, model):
    """返回 kubectl exec 的 stdin：第一行是模型分配，其余是探针脚本。"""
    return json.dumps(model) + "\n" + script

def smoke_definition(workspace, definition_id, nonce):
    prompt = ("Use the Bash tool to run this command exactly: "
              f"mkdir -p outputs && printf '%s\\n' {nonce} > outputs/probe.txt && sha256sum outputs/probe.txt\n"
              "Then set answer to the 64-character hex digest that the command printed.")
    node = {"id": "probe", "name": "Probe", "prompt": prompt, "inputs": [],
            "outputs": [{"name": "answer", "type": "string", "required": True}], "skills": [], "mcps": [],
            "model": MODEL_REF, "modelMode": "fixed", "timeout": "5m", "retries": "0"}
    return {"id": definition_id, "workspaceId": workspace, "name": "E2E smoke", "description": "", "revision": 0,
            "executionClass": "job", "activation": "manual", "workGraph": {"workNodes": [node], "edges": []}}


def run_smoke(api, workspace, timeout):
    """保存、发布并运行单节点编排，返回终态 Run、耗时（秒）和期望的摘要值。"""
    nonce = "fusion-e2e-" + uuid.uuid4().hex[:12]
    definition_id = "smoke-" + uuid.uuid4().hex[:12]
    saved = api.request("POST", "/api/v1/cowork/definition-save", {
        "workspaceId": workspace, "definition": smoke_definition(workspace, definition_id, nonce), "expectedRevision": 0})
    published = api.request("POST", "/api/v1/cowork/definition-publish", {
        "workspaceId": workspace, "definitionId": definition_id, "expectedRevision": saved["revision"]})
    started = time.monotonic()
    run = api.request("POST", "/api/v1/cowork/run-create", {
        "workspaceId": workspace, "definitionId": definition_id,
        "revision": published["definition"]["revision"], "inputs": {}})

    def terminal():
        value = api.request("GET", "/api/v1/cowork/run-get", query={"workspaceId": workspace, "runId": run["id"]})
        return value if value["status"] in TERMINAL else None

    final = client.poll_until(terminal, timeout=timeout, interval=3)
    expected = hashlib.sha256((nonce + "\n").encode()).hexdigest()
    return final, time.monotonic() - started, expected


def runner_image():
    """返回 Control Plane 的 -runner-image，即 Run Sandbox 使用的 运行时镜像（fusion-runtime）。"""
    args = json.loads(kubectl("get", "deployment/fusion-control-plane", "-o", "json").stdout)[
        "spec"]["template"]["spec"]["containers"][0].get("args", [])
    image = next((arg.split("=", 1)[1] for arg in args if arg.startswith("-runner-image=")), "")
    if not image:
        raise SetupError("Control Plane 没有 -runner-image 参数")
    return image


def run_probe():
    """在 运行时镜像（fusion-runtime）的临时 Pod 内运行 acp_probe.py（与 Run Sandbox 同一个镜像）；脚本和模型分配都经 stdin 传入，输出不含凭据。"""
    script = (pathlib.Path(__file__).resolve().parent / "acp_probe.py").read_text(encoding="utf-8")
    pod = "fusion-e2e-probe-" + uuid.uuid4().hex[:8]
    result = kubectl("run", pod, "--rm", "-i", "--quiet", "--restart=Never", f"--image={runner_image()}",
                     "--command", "--", "python3", "-c", PROBE_BOOTSTRAP, MODEL_REF,
                     input=probe_input(script, probe_model()), timeout=600)
    return json.loads(result.stdout)


def evaluate(run, expected, probe):
    """返回 4 项验证的 (名称, 是否通过, 说明) 列表。"""
    node = (run.get("nodes") or [{}])[0]
    answer = (node.get("output") or {}).get("answer", "")
    updates = probe.get("usageUpdates") or []
    per_call = sum(u.get("outputTokens", 0) for u in updates)
    turn = (probe.get("turnTokens") or {}).get("outputTokens")
    other_models = sorted({row["model"] for row in probe.get("modelUsage") or []} - {MODEL})
    return [
        ("模型选择", run["status"] == "succeeded" and probe.get("currentModel") == MODEL,
         f"Run={run['status']} failure={run.get('failure', '')!r} 当前模型={probe.get('currentModel')}"),
        ("ANTHROPIC_AUTH_TOKEN 鉴权", run["status"] == "succeeded" and probe.get("stopReason") == "end_turn",
         f"probe stopReason={probe.get('stopReason')}"),
        ("fusion/usage 按单次调用上报",
         len(updates) >= 2 and all(u.get("scope") == "model_call" for u in updates) and per_call == turn,
         f"更新 {len(updates)} 次，单次输出合计 {per_call}，本轮输出 {turn}，其他模型 {other_models or '无'}"),
        ("工具自动批准并写入工作目录", answer == expected, f"answer={answer[:16]}… 期望={expected[:16]}…"),
    ]


def platform_checks(api, workspace, run):
    """返回平台 LLM 网关的 2 项验证：编辑页的模型列表来自网关，Run 冻结了平台密钥的绑定。

    e2e 工作区没有工作区密钥，所以 Run 使用平台密钥。绑定只有来源和版本，没有端点和密钥。
    """
    listed = {m.get("key") for m in api.request("GET", "/api/v1/cowork/model-list", query={"workspaceId": workspace}) or []}
    wanted = {f"{GATEWAY_ID}::{m['name']}" for m in CATALOG["models"]}
    binding = next((b for b in run.get("models") or [] if b.get("ref") == MODEL_REF), {})
    leaked = sorted({"secret", "baseUrl"} & set(binding))
    return [
        ("模型列表来自平台网关", wanted <= listed, f"缺少 {sorted(wanted - listed) or '无'}"),
        ("Run 冻结平台凭据的绑定", binding.get("credentialSource") == "platform" and binding.get("credentialRevision", 0) > 0 and not leaked,
         f"来源={binding.get('credentialSource')} 版本={binding.get('credentialRevision')} 多余字段={leaked or '无'}"),
    ]


def report(run, elapsed, checks, probe):
    print(f"runId: {run['id']}")
    print(f"耗时: {elapsed:.1f}s")
    print(f"usage: {json.dumps(probe.get('turnTokens'), ensure_ascii=False)}")
    print(f"modelUsage: {json.dumps(probe.get('modelUsage'), ensure_ascii=False)}")
    for name, passed, detail in checks:
        print(f"[{'通过' if passed else '失败'}] {name}：{detail}")
    return all(passed for _, passed, _ in checks)


def main():
    credentials = client.load_credentials(STATE / "credentials.env")
    base_url, workspace = credentials["FUSION_E2E_BASE_URL"], credentials["FUSION_E2E_WORKSPACE_ID"]
    forward = ensure_port_forward(base_url)
    try:
        api = client.Client(base_url)
        api.login(credentials["FUSION_E2E_ADMIN_EMAIL"], credentials["FUSION_E2E_ADMIN_PASSWORD"])
        ensure_model_admission(api)
        run, elapsed, expected = run_smoke(api, workspace, timeout=int(os.environ.get("FUSION_E2E_RUN_TIMEOUT", "600")))
        probe = run_probe()
        checks = evaluate(run, expected, probe) + platform_checks(api, workspace, run)
    finally:
        if forward:
            forward.terminate()
    return 0 if report(run, elapsed, checks, probe) else 1


if __name__ == "__main__":
    sys.exit(main())
