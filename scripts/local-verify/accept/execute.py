"""准备本地栈或 real-run，并读取 Run 的 API、数据库和页面。"""

import json
import os
import subprocess
import sys
import time
import urllib.request
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import lib  # noqa: E402
import seed  # noqa: E402

from flows import prepare_local  # noqa: E402

REPO = lib.REPO
REAL_RUN = REPO / "scripts/local-verify/real-run.sh"
E2E_STATE = Path(os.environ.get("FUSION_AGENTS_E2E_STATE", REPO / "deploy/.local/agents-e2e"))
PROBE = {"done": False, "queued": False}


class Unverified(RuntimeError):
    def __init__(self, skips):
        self.skips = list(skips)
        super().__init__("UNVERIFIED\n" + "\n".join(f"- {item}" for item in self.skips))


class JourneyFailure(RuntimeError):
    pass


class Target:
    def __init__(self, api, workspace, environment, model, kind):
        self.api = api
        self.workspace = workspace
        self.environment = environment
        self.agent_ref = seed.ensure_managed_agent(api, workspace, model)
        self.kind = kind


def _healthy(url):
    try:
        with urllib.request.urlopen(url, timeout=3) as response:
            return response.status == 200
    except OSError:
        return False


def ensure_local():
    if not _healthy(lib.BASE_URL + "/healthz"):
        completed = subprocess.run([str(REPO / "scripts/local-verify/stack.sh"), "up"], check=False)
        if completed.returncode != 0:
            raise JourneyFailure(f"stack.sh up 退出码 {completed.returncode}")
    api = lib.Client()
    api.login()
    workspace = api.workspace_id()
    environment = prepare_local(api, workspace)
    return Target(api, workspace, environment, "local::fake-model", "local")


def _credentials():
    path = E2E_STATE / "credentials.env"
    if not path.is_file():
        raise JourneyFailure(f"缺少 {path}")
    values = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        if "=" not in line:
            continue
        key, value = line.split("=", 1)
        values[key] = value.strip().strip("'")
    return values


def _workspace_environment(api, workspace):
    """平台级 default 不能被编排引用。没有工作区环境时经产品 API 创建一个。"""
    environments = api.send("GET", "/api/v1/environment-config/environments", query={"workspaceId": workspace}) or []
    owned = next((item for item in environments if item.get("id") not in (None, "default")), None)
    if owned:
        return owned["id"]
    created = api.send("POST", "/api/v1/environment-config/environments/save", {
        "environment": {"workspaceId": workspace, "name": "accept-env", "description": "Run 验收"},
        "expectedRevision": 0})
    return created["id"]


def open_e2e():
    creds = _credentials()
    base = creds["FUSION_E2E_BASE_URL"]
    if not _healthy(base + "/readyz") and not _healthy(base + "/healthz"):
        raise JourneyFailure(f"real-run 控制面不可达：{base}")
    api = lib.Client(base, cookie_file=lib.STATE / "e2e.cookies")
    api.login(creds["FUSION_E2E_ADMIN_EMAIL"], creds["FUSION_E2E_ADMIN_PASSWORD"])
    workspace = creds["FUSION_E2E_WORKSPACE_ID"]
    return Target(api, workspace, _workspace_environment(api, workspace), "apigo::claude-sonnet-5", "e2e")


def e2e_ready():
    path = E2E_STATE / "credentials.env"
    if not path.is_file():
        return False
    try:
        base = _credentials()["FUSION_E2E_BASE_URL"]
    except (OSError, KeyError):
        return False
    return _healthy(base + "/readyz") or _healthy(base + "/healthz")


def _probe_local(target):
    if PROBE["done"]:
        return
    PROBE["done"] = True
    from flows import definition, node, publish, result_output, start
    nodes = [node("collect", "收集素材", "FUSION_ACCEPT_SUCCEED", target.agent_ref, outputs=result_output())]
    definition_id, revision = publish(target.api, target.workspace, definition(
        target.workspace, target.environment, "验收探活", nodes))
    run_id = start(target.api, target.workspace, definition_id, revision)
    deadline = time.monotonic() + 20
    status = "queued"
    while time.monotonic() < deadline:
        status = run_get(target, run_id)["status"]
        if status != "queued":
            break
        time.sleep(2)
    PROBE["queued"] = status == "queued"


def ensure_executor(local):
    """本地栈停在 queued 时启动 real-run。失败则标为未验证。"""
    if local.kind == "e2e":
        return local
    if e2e_ready():
        return open_e2e()
    _probe_local(local)
    if not PROBE["queued"]:
        return local
    skips = ["本地栈的 Run 在 20 秒后仍是 queued。fake_k8s 不创建 Sandbox，到不了执行终态。"]
    for step in ("setup", "build", "deploy", "fake-llm"):
        print(f"real-run.sh {step}", flush=True)
        completed = subprocess.run([str(REAL_RUN), step], check=False)
        if completed.returncode != 0:
            skips.append(f"real-run.sh {step} 退出码 {completed.returncode}")
            skips.append("跳过了真实执行，不能观察失败列表、时间线、重试、Sandbox 丢失和跨运行状态。")
            raise Unverified(skips)
    return open_e2e()


def run_get(target, run_id):
    return target.api.send("GET", "/api/v1/cowork/run-get", query={"workspaceId": target.workspace, "runId": run_id})


def run_list_item(target, run_id):
    data = target.api.send("GET", "/api/v1/cowork/run-list", query={"workspaceId": target.workspace})
    rows = data if isinstance(data, list) else (data or {}).get("items") or (data or {}).get("runs") or []
    found = next((row for row in rows if row.get("id") == run_id), None)
    if found is None:
        raise JourneyFailure(f"run-list 没有 {run_id}")
    return found


def poll_run(target, run_id, wanted, timeout):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        last = run_get(target, run_id)
        if last.get("status") in wanted or last.get("failure") in wanted:
            return last
        if last.get("status") in {"failed", "canceled", "succeeded"}:
            return last
        time.sleep(3)
    raise Unverified([f"Run {run_id} 在 {timeout} 秒内没有进入 {sorted(wanted)}，最后状态 {None if last is None else last.get('status')}"])


def _psql():
    found = subprocess.run(["bash", "-lc", "ls -d /usr/lib/postgresql/*/bin 2>/dev/null | sort -V | tail -1"], capture_output=True, text=True, check=False)
    directory = found.stdout.strip()
    return str(Path(directory) / "psql") if directory else "psql"


def db_run(target, run_id):
    sql = "select coalesce(status,'') || E'\\x1f' || coalesce(body->>'failure','') || E'\\x1f' || body::text from cowork_dag_runs where id = '%s'" % run_id.replace("'", "")
    if target.kind == "local":
        url = subprocess.check_output(["bash", "-c", f"source <({REPO}/scripts/local-verify/stack.sh env); printf %s \"$FUSION_DATABASE_URL\""], text=True)
        completed = subprocess.run([_psql(), url, "-v", "ON_ERROR_STOP=1", "-qAt", "-c", sql], capture_output=True, text=True, check=False)
    else:
        completed = subprocess.run([
            "kubectl", "--context", os.environ.get("FUSION_KUBE_CONTEXT", "kind-fusion"), "-n", "fusion",
            "exec", "fusion-postgresql-0", "--", "psql", "-U", "fusion", "-d", "fusion", "-v", "ON_ERROR_STOP=1", "-qAt", "-c", sql,
        ], capture_output=True, text=True, check=False)
    if completed.returncode != 0:
        raise JourneyFailure(completed.stderr.strip() or "读取 cowork_dag_runs 失败")
    status, failure, raw = completed.stdout.strip().split("\x1f", 2)
    body = json.loads(raw)
    if body.get("status") != status and status:
        body["status"] = status
    return status, failure, body


def page(target, route, run_id, viewport=1440, wait=None):
    chrome = os.environ.get("FUSION_CHROME")
    if not chrome:
        completed = subprocess.run(["bash", "-c", f"source {REPO}/scripts/local-verify/browser.sh && resolve_chrome"], capture_output=True, text=True, check=False)
        if completed.returncode != 0:
            raise JourneyFailure(completed.stderr.strip() or "找不到 Chrome")
        chrome = completed.stdout.strip()
    subprocess.run(["bash", "-c", f"source {REPO}/scripts/local-verify/browser.sh && ensure_playwright {lib.STATE}"], check=True)
    env = os.environ.copy()
    env["FUSION_CHROME"] = chrome
    env["FUSION_LOCAL_VERIFY_DIR"] = str(lib.STATE)
    if target.kind == "e2e":
        env["FUSION_ACCEPT_COOKIE"] = str(lib.STATE / "e2e.cookies")
    completed = subprocess.run([
        "node", str(Path(__file__).with_name("read_page.mjs")), "--url", target.api.base_url + route,
        "--run", run_id, "--viewport", str(viewport), *(["--wait", wait] if wait else []),
    ], capture_output=True, text=True, check=False, env=env)
    if completed.returncode != 0:
        raise JourneyFailure(completed.stderr.strip() or "读取页面失败")
    return json.loads(completed.stdout)
