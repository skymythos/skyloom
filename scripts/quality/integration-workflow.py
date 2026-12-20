#!/usr/bin/env python3
"""串行执行归集分支的验证，保存日志，并保留失败或缺少前置条件的结果。"""

import argparse
import datetime
import json
import os
import pathlib
import subprocess
import sys
import time

from check_cache import source_fingerprint

ROOT = pathlib.Path(__file__).resolve().parents[2]


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT).decode().strip()


def snapshot():
    return {"head": git("rev-parse", "HEAD"), "branch": git("branch", "--show-current"),
            "source_sha256": source_fingerprint("repo", ROOT)}


def steps(phase, base, output):
    if phase == "quick":
        return [
            ("diff-check", ["git", "diff", "--check"], ROOT),
            ("lint", ["python3", "scripts/quality/check_cache.py", "go-lint", "go", "--", "scripts/quality/go-check.sh", "lint", base], ROOT),
            ("dispatch", ["python3", "deploy/tests/test-automation-dispatch.py"], ROOT),
            ("e2e-helpers", ["python3", "deploy/tests/test-agents-e2e-helpers.py"], ROOT),
        ]
    if phase == "regression":
        return [(name, ["python3", "scripts/quality/check_cache.py", f"integration-{name}", "repo", "--", *cmd]
                 if name in {"check", "test"} else cmd, ROOT) for name, cmd in [
            ("dependencies", ["pnpm", "install", "--frozen-lockfile"]),
            ("check", ["make", "check"]), ("test", ["make", "test"]),
            ("postgres", ["make", "test-postgres"]), ("build", ["make", "build"]),
        ]]
    if phase == "coverage":
        module = ROOT / "components/control-plane"
        cover, xml = output / "cover.out", output / "coverage.xml"
        convert = ["go", "run", "github.com/boumenot/gocover-cobertura@v1.5.0"]
        return [
            ("coverage-test", ["go", "test", "-race", f"-coverprofile={cover}",
                               "./internal/model/gateway", "./internal/agents"], module),
            ("coverage-xml", convert, module),
            ("diff-coverage", [os.getenv("DIFF_COVER_BIN", "diff-cover"), str(xml),
                               f"--compare-branch={base}", "--fail-under=80", "--include",
                               "components/control-plane/internal/model/gateway/model_discovery_pricing.go",
                               "components/control-plane/internal/agents/budget_pricing.go",
                               "--markdown-report", str(output / "diff-cover.md")], ROOT),
        ]
    return [("e2e", ["python3", "deploy/tests/agents_e2e/run.py", "smoke", "manual",
                     "budget", "daily-brief"], ROOT)]


def prerequisites(phase):
    if phase == "e2e":
        key = pathlib.Path.home() / "Downloads" / "apigo-key"
        if not key.is_file() or key.stat().st_size == 0:
            return "需要可读的 ~/Downloads/apigo-key"
        state = pathlib.Path(os.getenv("FUSION_AGENTS_E2E_STATE", ROOT / "deploy/.local/agents-e2e"))
        if not (state / "credentials.env").is_file():
            return "缺少本地 e2e credentials.env，先部署当前提交的本地环境"
        cmd = ["kubectl", "--context", os.getenv("FUSION_KUBE_CONTEXT", "orbstack"),
               "--namespace", os.getenv("FUSION_HELM_NAMESPACE", "fusion"),
               "get", "deployment/fusion-control-plane", "-o", "json"]
        try:
            result = subprocess.run(cmd, capture_output=True, text=True, timeout=15)
            ready = result.returncode == 0 and json.loads(result.stdout).get("status", {}).get("readyReplicas", 0) > 0
        except (OSError, ValueError, subprocess.TimeoutExpired):
            ready = False
        if not ready:
            return "本地 fusion-control-plane 未就绪，先部署并确认当前提交的镜像"
    return None


def execute(name, cmd, cwd, output):
    started = time.monotonic()
    env = dict(os.environ, GOWORK="off")
    with (output / f"{name}.log").open("w") as log:
        try:
            if name == "coverage-xml":
                with (output / "cover.out").open() as source, (output / "coverage.xml").open("w") as dest:
                    code = subprocess.run(cmd, cwd=cwd, env=env, stdin=source, stdout=dest, stderr=log).returncode
            else:
                code = subprocess.run(cmd, cwd=cwd, env=env, stdout=log, stderr=subprocess.STDOUT).returncode
        except OSError as error:
            log.write(f"{type(error).__name__}: {error}\n")
            code = 127
    return {"step": name, "status": "PASS" if code == 0 else "FAIL", "exit_code": code,
            "seconds": round(time.monotonic() - started, 1), "log": str(output / f"{name}.log")}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("phase", choices=["quick", "coverage", "regression", "e2e"])
    parser.add_argument("--base", default="origin/main")
    parser.add_argument("--output", type=pathlib.Path)
    args = parser.parse_args()
    timestamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
    output = (args.output or pathlib.Path("/tmp/fusion-workflow") / timestamp).resolve()
    output.mkdir(parents=True, exist_ok=False)
    report = {"phase": args.phase, "source": snapshot(), "base": git("rev-parse", args.base),
              "results": [], "limitations": "本地检查；真实桌面视口与交互、生产部署和完整 CI 尚需单独验收"}
    report_path = output / "report.json"
    reason = prerequisites(args.phase)
    if reason:
        report["results"].append({"step": "prerequisites", "status": "BLOCKED", "reason": reason})
    else:
        for name, cmd, cwd in steps(args.phase, report["base"], output):
            result = execute(name, cmd, cwd, output)
            report["results"].append(result)
            report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
            print(f"{result['status']} {name} ({result['seconds']}s)", flush=True)
            if result["status"] != "PASS":
                break
    if snapshot() != report["source"]:
        report["results"].append({"step": "source-consistency", "status": "FAIL",
                                  "reason": "验证期间代码或分支发生变化，必须重新验证"})
    report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    print(report_path, flush=True)
    return 0 if all(result["status"] == "PASS" for result in report["results"]) else 1


if __name__ == "__main__":
    sys.exit(main())
