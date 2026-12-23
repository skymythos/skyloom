"""在 OrbStack 上用真实模型运行 Fusion Agents e2e 场景（make e2e-agents）。

前置条件：deploy-agents-e2e.sh 已用当前提交的镜像安装环境，并写入 credentials.env。
运行分三段：先运行冒烟（WP03）；再把其余场景分成多条线并行运行，每条线内按顺序执行；
最后串行运行需要工作区没有其他 Run 的场景，或重启控制面的场景。
每个 Run 在自己的 Sandbox 中执行；Sandbox 删除后日志也被删除，所以脚本在 Sandbox 存在时收集 Worker 日志。
每个场景输出 runId 和耗时；最后输出 Sandbox 启动时间（创建到就绪）和步骤准备时间的中位数。
E2E_PARALLEL 设置同时运行的线数，默认 4，设为 1 时全部串行。
用法：run.py [场景名 ...]；不带参数时运行全部场景。脚本不打印凭据。
冒烟场景的探针读取 ~/.config/fusion/llm-api-key：密钥只经 stdin 交给 Control Plane Pod 内的探针。
"""

import concurrent.futures
import os
import re
import subprocess
import sys
import threading
import time
import traceback
import urllib.error
import urllib.request

import client
import flows
import sandboxes
import scenarios
import scenarios_brief
import scenarios_marketplace
import scenarios_mcp
import scenarios_packages
import scenarios_refs
import scenarios_sandbox
import smoke

# Control Plane 签名的产物下载 URL 指向 publicEndpoint（localhost:14566）。
ARTIFACT_PORT = "14566"
# 这些场景需要工作区没有其他 Run（Sandbox 上限）或重启控制面（重启断开其他线的 port-forward），所以最后单独串行运行。
EXCLUSIVE = ("refs-legacy-migration",) + scenarios_sandbox.EXCLUSIVE
# rerun、artifacts 和 budget 读取 manual 保存的结果，所以和 manual 在同一条线上。
MANUAL_LANE = ("manual", "rerun", "artifacts", "budget")
# 场景的结果行和失败原因整行输出，不和其他线交错。
OUTPUT = threading.Lock()


def kubectl(*args, **kwargs):
    return smoke.kubectl(*args, timeout=600, **kwargs)


def forward(service, local, remote):
    """启动一个 port-forward，并返回进程。"""
    return subprocess.Popen(["kubectl", "--context", smoke.KUBE_CONTEXT, "--namespace", smoke.NAMESPACE, "port-forward",
                             f"service/{service}", f"{local}:{remote}"],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def forward_webhook():
    """为 Webhook 场景转发独立端口，确认请求已经到达。"""
    port = os.environ.get("FUSION_E2E_WEBHOOK_PORT", "18081")
    process = forward("fusion-control-plane", port, "8081")

    def ready():
        if process.poll() is not None:
            raise RuntimeError("Webhook 端口转发提前退出")
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/", timeout=1):
                return False
        except urllib.error.HTTPError as error:
            return error.code == 404
        except OSError:
            return False

    try:
        client.poll_until(ready, timeout=60, interval=1)
    except Exception:
        process.terminate()
        raise
    return process


def connect(credentials):
    """登录管理员和成员，准备模型准入和两个环境，返回 Context。"""
    base_url, workspace = credentials["FUSION_E2E_BASE_URL"], credentials["FUSION_E2E_WORKSPACE_ID"]
    admin, member = client.Client(base_url), client.Client(base_url)
    admin.login(credentials["FUSION_E2E_ADMIN_EMAIL"], credentials["FUSION_E2E_ADMIN_PASSWORD"])
    member.login(credentials["FUSION_E2E_MEMBER_EMAIL"], credentials["FUSION_E2E_MEMBER_PASSWORD"])
    smoke.ensure_model_admission(admin)
    env_a, env_b = scenarios.ensure_environments(admin, workspace)
    admin_id = admin.request("GET", "/api/v1/auth/me")["userId"]
    return flows.Context(admin, member, workspace, admin_id, env_a, env_b, kubectl)


def run_smoke(ctx):
    """场景 0：冒烟，验证模型选择、鉴权、用量上报、文件写入，以及模型列表和凭据来自平台网关。"""
    run, _, expected = smoke.run_smoke(ctx.admin, ctx.workspace, timeout=flows.RUN_TIMEOUT)
    checks = smoke.evaluate(run, expected, smoke.run_probe()) + smoke.platform_checks(ctx.admin, ctx.workspace, run)
    failed = [f"{name}：{detail}" for name, passed, detail in checks if not passed]
    flows.check(not failed, "；".join(failed))
    return [run["id"]]


RUN_ID = re.compile(r"automation-[0-9a-f]{32}")


def failure_causes(logs, message):
    """返回 Worker 日志中错误信息里各 Run 的节点失败行。"""
    run_ids = set(RUN_ID.findall(message))
    return [line for line in logs.splitlines() if "attempt failed" in line and any(r in line for r in run_ids)]


def print_failure_causes(ctx, message):
    """场景失败时立刻打印 Sandbox Worker 记录的失败原因。"""
    if ctx is None or not RUN_ID.search(message):
        return
    for line in failure_causes(sandboxes.worker_logs(), message):
        print(f"    Worker：{line}", flush=True)


def print_latencies():
    """输出 Run Sandbox Pod 从创建到就绪的秒数，以及步骤准备毫秒数的中位数。"""
    starts, prepares, packaged = sandboxes.start_latencies(), sandboxes.prepare_times(), sandboxes.prepare_times(with_packages=True)
    start = sandboxes.median(starts)
    print(f"Sandbox 启动（Pod 创建到就绪）中位数 {start if start is None else round(start, 1)}s（{len(starts)} 个）；"
          f"步骤准备中位数 {sandboxes.median(prepares)} ms（{len(prepares)} 个步骤），"
          f"有包的步骤 {sandboxes.median(packaged)} ms（{len(packaged)} 个，冷缓存）。", flush=True)


def execute(name, scenario, ctx):
    """运行一个场景并输出结果行。返回是否通过。"""
    started = time.monotonic()
    try:
        run_ids = scenario(ctx)
    except Exception as error:  # noqa: BLE001 - 一个场景失败后继续运行其余场景
        with OUTPUT:
            print(f"[失败] {name} 耗时 {flows.elapsed(started):.1f}s：{error}", flush=True)
            if not isinstance(error, flows.Failed):
                traceback.print_exc()
            print_failure_causes(ctx, str(error))
        return False
    with OUTPUT:
        print(f"[通过] {name} 耗时 {flows.elapsed(started):.1f}s runId: {', '.join(run_ids) or '无'}", flush=True)
    return True


def lanes(plan):
    """把选中的场景分成 (冒烟, 并行的线, 独占场景)。

    能力场景共用 Marketplace 发布结果和 env-a 的能力列表，按依赖顺序放在同一条线上；
    manual 和读取它结果的场景放在一条线上；其他场景各占一条线。能力线最长，排在最前。
    """
    capability_names = {name for name, _ in CAPABILITY_SCENARIOS}
    first = [item for item in plan if item[0] == "smoke"]
    last = [item for item in plan if item[0] in EXCLUSIVE]
    rest = [item for item in plan if item not in first and item not in last]
    capability = [item for item in rest if item[0] in capability_names]
    manual = [item for item in rest if item[0] in MANUAL_LANE]
    others = [[item] for item in rest if item not in capability and item not in manual]
    return first, [lane for lane in (capability, manual, *others) if lane], last


def run_lanes(parallel, ctx, workers):
    """用 workers 个线程运行各条线，返回按线顺序排列的结果。"""
    def run_lane(lane):
        return [execute(name, scenario, ctx) for name, scenario in lane]
    with concurrent.futures.ThreadPoolExecutor(max_workers=max(1, workers)) as pool:
        return [ok for results in pool.map(run_lane, parallel) for ok in results]


# 能力场景按依赖顺序排列：先发布 Marketplace 资产，再配置环境和步骤，然后验证下载与 MCP。
CAPABILITY_SCENARIOS = (scenarios_marketplace.SCENARIOS + scenarios_refs.SCENARIOS
                        + scenarios_packages.SCENARIOS + scenarios_mcp.SCENARIOS)


def selected(names):
    """按名称选择场景；不带名称时选择全部场景。依赖其他场景结果的场景会自动带上被依赖的场景。"""
    all_scenarios = ([("smoke", run_smoke)] + scenarios.SCENARIOS + CAPABILITY_SCENARIOS + scenarios_sandbox.SCENARIOS
                     + scenarios_brief.SCENARIOS)
    unknown = set(names) - {name for name, _ in all_scenarios}
    if unknown:
        raise SystemExit(f"未知场景：{', '.join(sorted(unknown))}")
    wanted = set(names) | {scenarios.REQUIRES[name] for name in names if name in scenarios.REQUIRES}
    return [item for item in all_scenarios if not names or item[0] in wanted]


def main(argv):
    plan = selected(argv)
    credentials = client.load_credentials(smoke.STATE / "credentials.env")
    processes = [p for p in (smoke.ensure_port_forward(credentials["FUSION_E2E_BASE_URL"]),
                             forward("fusion-ministack", ARTIFACT_PORT, "4566")) if p]
    started = time.monotonic()
    sandboxes.COLLECTOR.start()
    try:
        processes.append(forward_webhook())
        ctx = connect(credentials)
        first, parallel, last = lanes(plan)
        results = [execute(name, scenario, ctx) for name, scenario in first]
        results += run_lanes(parallel, ctx, int(os.environ.get("E2E_PARALLEL", "4")))
        results += [execute(name, scenario, ctx) for name, scenario in last]
    finally:
        sandboxes.COLLECTOR.stop()
        for process in processes:
            process.terminate()
    print_latencies()
    print(f"通过 {sum(results)}/{len(results)} 个场景，总耗时 {flows.elapsed(started) / 60:.1f} 分钟。"
          "结果投递只验证了去向检查，实际发送未端到端验证。")
    return 0 if all(results) else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
