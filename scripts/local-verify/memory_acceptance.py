"""用真实 Sandbox 和测试模型验收项目记忆、员工经验与 Automation 记忆。"""

import argparse
import json
import os
from pathlib import Path
import subprocess
from uuid import uuid4

from automation_memory import HERE, RUNTIMES, Journey, poll_until, require, write_json
from lib import APIError, BASE_URL, COOKIE_FILE, STATE, Client
from seed import ensure_environment
from task_memory import TaskMemoryJourney, prepare_task_memory

SUITES = ("project", "employee", "automation")


def parse_model(value):
    gateway, separator, model = value.partition("::")
    if not separator or not gateway or not model or "::" in model:
        raise argparse.ArgumentTypeError("模型格式为 gateway-id::logical-model")
    return gateway, model


def run_acceptance(args):
    require(args.cookie_file.is_file(), f"找不到已登录的 Console cookie 文件：{args.cookie_file}")
    api = Client(BASE_URL, args.cookie_file)
    workspace = args.workspace_id or api.workspace_id()
    os.umask(0o077)
    output = STATE / "memory-acceptance" / uuid4().hex[:10]
    output.mkdir(parents=True)
    print(f"验收证据目录：{output}", flush=True)
    chrome = subprocess.check_output([
        "bash", "-ec", 'source "$1"; ensure_playwright "$2"; resolve_chrome',
        "memory-acceptance", str(HERE / "browser.sh"), str(STATE),
    ], text=True).strip()
    models = {rt: getattr(args, rt) for rt in args.runtime}
    keys = {"::".join(ref) for ref in models.values()}
    query = {"workspaceId": workspace}

    def catalog():
        current = {m["key"]: m["modelId"] for m in api.send("GET", "/api/v1/cowork/model-list", query=query)}
        return current if keys <= current.keys() else None

    model_ids = poll_until(catalog, timeout=45, interval=2)
    task_suites = set(args.suite) & {"project", "employee"}
    if task_suites:
        git = prepare_task_memory(api, workspace, models, args, task_suites)
    if "automation" in args.suite:
        environment = ensure_environment(api, workspace)
    report = {}
    for runtime, ref in models.items():
        record = report[runtime] = {}
        if task_suites:
            journey = TaskMemoryJourney(api, workspace, output, chrome, runtime, ref, model_ids["::".join(ref)], git)
            for suite, evidence in journey.execute(task_suites):
                record[suite] = evidence
                write_json(output / "report.json", report)
        if "automation" in args.suite:
            record["automation"] = Journey(api, workspace, environment, output, chrome, runtime, ref).execute()
            write_json(output / "report.json", report)
    print(f"记忆验收通过：{output / 'report.json'}", flush=True)


def main(default_suite=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cookie-file", type=Path, default=COOKIE_FILE, help="已登录的本地 Console Netscape cookie")
    parser.add_argument("--workspace-id", help="默认使用当前账号的公共工作区")
    parser.add_argument("--runtime", action="append", choices=RUNTIMES, help="可重复指定，默认执行三个运行端")
    parser.add_argument("--suite", action="append", choices=SUITES, help="可重复指定，默认执行全部")
    parser.add_argument("--repository", help="Task 使用的测试仓库 HTTPS 地址")
    parser.add_argument("--git-connector", help="测试仓库对应的启用中的 Git connector ID")
    parser.add_argument("--base-branch", help="测试仓库的基准分支")
    for runtime in RUNTIMES:
        parser.add_argument(f"--{runtime}-model", dest=runtime, type=parse_model, metavar="GATEWAY::MODEL")
    args = parser.parse_args()
    args.runtime = list(dict.fromkeys(args.runtime or RUNTIMES))
    args.suite = list(dict.fromkeys(args.suite or ([default_suite] if default_suite else SUITES)))
    for runtime in args.runtime:
        if getattr(args, runtime) is None:
            parser.error(f"缺少 --{runtime}-model")
    if set(args.suite) & {"project", "employee"}:
        if not all((args.repository, args.git_connector, args.base_branch)):
            parser.error("项目或员工验收需要 --repository、--git-connector 和 --base-branch")
    try:
        run_acceptance(args)
    except (APIError, RuntimeError, TimeoutError, subprocess.SubprocessError, json.JSONDecodeError) as err:
        parser.exit(1, f"记忆验收失败：{err}\n")


if __name__ == "__main__":
    main()
