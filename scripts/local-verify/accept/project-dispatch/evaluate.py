#!/usr/bin/env python3
"""真实模型的自然语言调度策略评测；不调用产品命令，不能替代业务 E2E。"""
from __future__ import annotations

import argparse
import json
import re
import subprocess
from pathlib import Path


def model_decision(output: str) -> dict:
    text = output.strip()
    if text.startswith("```"):
        text = re.sub(r"^```(?:json)?\s*|\s*```$", "", text)
    value = json.loads(text)
    if not isinstance(value, dict) or value.get("action") not in {
        "direct", "dispatch", "reuse", "clarify", "plan", "proposal"
    }:
        raise ValueError("invalid model decision")
    return value


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--model", required=True, help="已配置认证的 Pi 模型；不在参数中传密钥")
    parser.add_argument("--pi", default="pi")
    parser.add_argument("--repeats", type=int, default=3)
    parser.add_argument("--thinking", default="off", choices=["off", "low", "high", "max"])
    parser.add_argument("--cases", type=Path, default=Path(__file__).with_name("cases.json"))
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    if not 2 <= args.repeats <= 10:
        parser.error("repeats must be between 2 and 10")
    root = Path(__file__).resolve().parents[4]
    source = (root / "components/control-plane/internal/bot/chat/project_thread_tools.go").read_text()
    prompt = re.search(r"const projectThreadPrompt = `([\s\S]*?)`", source)
    if prompt is None:
        raise RuntimeError("projectThreadPrompt missing")
    policy = prompt.group(1) + """
本轮是无副作用的调度策略评测。根据用户目标、mode和已有items选择首个动作。
只返回JSON：{"action":"direct|dispatch|reuse|clarify|plan|proposal","workItemId":"复用时填写"}。
解释/读取结果/低成本查询用direct；独立持续目标用dispatch；明确同一目标用reuse；多个合理候选才clarify。
plan只计划；confirm_each独立执行先proposal。不要使用工具或执行实际工作。
"""
    dataset = json.loads(args.cases.read_text())
    rows = []
    for case in dataset["cases"]:
        for repeat in range(args.repeats):
            request = {key: case[key] for key in ("mode", "message", "items")}
            command = [args.pi, "--print", "--mode", "text", "--no-session", "--no-tools",
                       "--no-extensions", "--no-skills", "--no-context-files", "--no-mcp",
                       "--no-prompt-templates", "--system-prompt", policy, "--model", args.model,
                       "--thinking", args.thinking,
                       "--", json.dumps(request, ensure_ascii=False)]
            row = {"id": case["id"], "repeat": repeat + 1, "expected": case["expected"]}
            try:
                result = subprocess.run(command, cwd=root, capture_output=True, text=True, timeout=180)
                if result.returncode:
                    row.update(status="UNVERIFIED", error="model_cli_failed", exitCode=result.returncode)
                else:
                    decision = model_decision(result.stdout)
                    passed = decision["action"] == case["expected"]
                    if case.get("expectedWorkItem"):
                        passed = passed and decision.get("workItemId") == case["expectedWorkItem"]
                    row.update(status="PASS" if passed else "FAIL", decision=decision)
            except (OSError, subprocess.TimeoutExpired, ValueError):
                row.update(status="UNVERIFIED", error="model_result_unavailable")
            rows.append(row)
            print(json.dumps(row, ensure_ascii=False), flush=True)
            if row["status"] == "UNVERIFIED":
                break
        if rows[-1]["status"] == "UNVERIFIED":
            break
    report = {"kind": "model_policy_eval_not_business_e2e", "model": args.model, "thinking": args.thinking,
              "sampleReviewStatus": dataset["reviewStatus"], "rows": rows,
              "plannedRuns": len(dataset["cases"]) * args.repeats}
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    return 0 if len(rows) == report["plannedRuns"] and all(r["status"] == "PASS" for r in rows) else 1


if __name__ == "__main__":
    raise SystemExit(main())
