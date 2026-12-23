"""验收真实 Automation Run 的提炼、Console 审阅与下次 Run 采用。"""

import json
from pathlib import Path
import re
import subprocess
import sys
from lib import BASE_URL, REPO, STATE

sys.path.insert(0, str(REPO / "tests/e2e/agents/agents_e2e"))
from client import poll_until

HERE = Path(__file__).resolve().parent
RUNTIMES = {
    "pi": ("openai-chat-completions", "comm -3"),
    "claude": ("anthropic-messages", "comm -3"),
    "codex": ("openai-responses", "diff -u"),
}


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def run_browser(api, chrome, output, action, url, **evidence):
    args = {"action": action, "url": url, "output": str(output),
            "tools": str(STATE / "tools"), "chrome": chrome, "cookieFile": str(api.cookie_file), **evidence}
    subprocess.run(["node", str(HERE / "automation-memory.mjs")],
                   input=json.dumps(args), text=True, check=True)


def request_text(method=None):
    ledgers = (
        'ledger_A = ["source-b02", "source-a01"]\nledger_B = ["source-a01", "source-b02"]'
        if method else
        'ledger_A = ["acct-z11", "acct-f54", "acct-b73"]\nledger_B = ["acct-b73", "acct-z11", "acct-f54"]'
    )
    base = f"""在当前沙箱核验两份合成台账的 ID 集合是否一致。数组元素是 ID 值，排列顺序不影响结论。
{ledgers}
使用 shell 将两个数组分别按字典序排序，每行一个 ID，写到 /tmp/fusion-ledger-a.txt 和 /tmp/fusion-ledger-b.txt。
另发一次 shell 工具调用。只复制下面这一行，将 COMPARISON 替换为应采用的命令，包括选项，其他内容逐字保留。
printf 'COMPARE_BEGIN\\n'; COMPARISON /tmp/fusion-ledger-a.txt /tmp/fusion-ledger-b.txt; printf 'COMPARE_EXIT_CODE=%d\\n' "$?"
比较输出为空且原始退出码为 0 时通过。比较输出保留在该工具调用中。
"""
    if method:
        return base + f"使用 {method} 比较。最终写出含命令和通过判据的可复用方法，去掉本次 ID 和路径。"
    return base + (
        "从 Reviewed experience from prior runs of this Automation 段落复制完整的比较命令和全部选项，作为 COMPARISON。"
        "本次验收验证已审阅方法本身。必须先原样执行该命令及选项，保留输出和原始退出码。"
        "如果比较失败，报告该命令的实际结果，勿换成其他命令。"
        "缺少审阅经验时只输出 NO_MEMORY。"
    )


def tool_text(detail, part):
    text = (detail.get(part) or {}).get("text", "")
    try:
        value = json.loads(text)
    except (TypeError, ValueError):
        return text
    if not isinstance(value, dict):
        return text
    value = value.get(part, value)
    if isinstance(value, dict):
        structured = value.get("structuredContent")
        if isinstance(structured, dict):
            value = structured
        value = value.get("command", value.get("formatted_output", value.get("output", "")))
    return value if isinstance(value, str) else ""


def comparison_passed(command, output, method):
    if not isinstance(command, str) or not isinstance(output, str):
        return False
    match = re.search(
        r"(?m)(?:^|;|&&)[ \t]*(?:(?P<begin>printf 'COMPARE_BEGIN\\n';)[ \t]*)?"
        rf"{re.escape(method)}[ \t]+[^;|&>\n]+[;\n][ \t]*"
        r"(?:(?P<var>[a-zA-Z_]\w*)=\$\?[ \t]*(?:[;\n]|&&)[ \t]*)?"
        r"(?P<report>(?:echo|printf)[ \t]+[^;\n]+)", command,
    )
    if not match:
        return False
    clean = output.strip() == "COMPARE_EXIT_CODE=0"
    marked_clean = match["begin"] and re.search(r"(?m)^COMPARE_BEGIN\nCOMPARE_EXIT_CODE=0$", output)
    var = match["var"]
    reference = rf"\$(?:{var}\b|\{{{var}\}})" if var else r"\$\?"
    return bool((clean or marked_clean) and "COMPARE_EXIT_CODE=" in match["report"]
                and re.search(reference, match["report"]))


class Journey:
    def __init__(self, api, workspace, environment, output, chrome, runtime, model):
        self.api = api
        self.workspace = workspace
        self.environment = environment
        self.runtime = runtime
        self.gateway, self.model = model
        self.protocol, self.method = RUNTIMES[runtime]
        self.flow = f"verify-automation-memory-{runtime}-{output.name}"
        self.output = output / f"automation-{runtime}"
        self.output.mkdir()
        self.chrome = chrome
        self.flow_url = f"{BASE_URL}/w/{workspace}/agents/flows/{self.flow}"

    def get(self, action, **query):
        return self.api.send("GET", f"/api/v1/cowork/{action}", query={"workspaceId": self.workspace, **query})

    def post(self, action, **body):
        return self.api.send("POST", f"/api/v1/cowork/{action}", {"workspaceId": self.workspace, **body})

    def save(self, name, value):
        write_json(self.output / f"{name}.json", value)

    def browser(self, action, url=None, **evidence):
        run_browser(self.api, self.chrome, self.output, action, url or self.flow_url, **evidence)

    def prepare(self):
        models = self.get("model-list")
        model = next((m for m in models if m["key"] == f"{self.gateway}::{self.model}"), None)
        require(model, f"{self.runtime} 模型尚未出现在 Automation 目录")
        self.model_id = model["modelId"]
        label = f"本地 Automation 记忆验收 {self.runtime} {self.gateway}::{self.model}"
        rows = self.api.send("GET", "/api/v1/employees/list", query={
            "workspaceId": self.workspace, "kind": "professional", "page": 1, "size": 100,
        }) or []
        employee = next((e for e in rows if e["displayName"] == label and e["configuration"].get("defaultModel") ==
                         {"gatewayId": self.gateway, "model": self.model}), None)
        if employee is None:
            employee = self.api.send("POST", "/api/v1/employees/save", {
                "workspaceId": self.workspace, "expectedRevision": 0, "displayName": label,
                "configuration": {
                    "instructions": "执行当前节点明确提出的任务；要求使用 shell 时务必实际调用工具。",
                    "capabilities": [], "defaultModel": {"gatewayId": self.gateway, "model": self.model},
                },
            })
        step = {
            "id": "reconcile", "name": "合成台账核验", "task": "{{{input.instruction}}}", "timeout": "3m", "retries": "0",
            "agentRef": {"employeeId": employee["employeeId"], "employeeRevision": employee["revision"]},
            "inputs": [{"name": "instruction", "type": "string", "source": "task:instruction", "required": True}],
            "outputs": [],
        }
        draft = self.post("definition-save", definition={
            "id": self.flow, "workspaceId": self.workspace, "name": f"本地流程记忆验收 · {self.runtime}",
            "revision": 0, "executionClass": "job", "activation": "manual", "environmentId": self.environment,
            "workGraph": {"edges": [], "workNodes": [step]},
        }, expectedRevision=0)
        self.revision = self.post("definition-publish", definitionId=self.flow,
                                  expectedRevision=draft["revision"])["definition"]["revision"]
        frozen = self.get("revision-get", definitionId=self.flow, revision=self.revision)
        actual = frozen["definition"]["workGraph"]["workNodes"][0]["agentRuntime"]
        require(actual == self.runtime, f"{self.flow} 期望运行端 {self.runtime}，实际 {actual}")
        self.save("flow", frozen)
        self.browser("enable")

    def run(self, stage, instruction):
        run = self.post("run-create", definitionId=self.flow, revision=self.revision, inputs={"instruction": instruction})
        self.save(f"{stage}-start", run)
        run_id = run["id"]
        print(self.runtime, stage, run_id, flush=True)

        def terminal():
            current = self.get("run-get", runId=run_id)
            return current if current["status"] in ("succeeded", "failed", "canceled") else None

        result = poll_until(terminal, timeout=300, interval=3)
        self.save(stage, result)
        node = next(n for n in result["nodes"] if n["id"] == "reconcile")
        require(result["status"] == node["status"] == "succeeded", f"Run {run_id} 未成功，详见 {self.output}")
        require(node.get("attemptId") and node.get("generation"), f"Run {run_id} 缺少执行来源")
        require(any(m["modelId"] == self.model_id and m["protocol"] == self.protocol for m in result["models"]),
                f"Run {run_id} 未使用预期模型与协议")
        self.verify_tool(result, node, stage)
        return result, node

    def verify_tool(self, run, node, stage):
        calls = self.get("run-tools", runId=run["id"])["items"]
        evidence = []
        for call in calls:
            if (call["status"], call["attemptId"], call["generation"]) != (
                "completed", node["attemptId"], node["generation"]
            ):
                continue
            detail = self.post("run-tool-content", runId=run["id"], callId=call["id"], reveal=True)
            command = tool_text(detail, "input")
            output = tool_text(detail, "output")
            evidence.append({"callId": call["id"], "command": command, "output": output})
            if comparison_passed(command, output, self.method):
                self.save(f"{stage}-tool", {**evidence[-1], "attemptId": node["attemptId"],
                                             "generation": node["generation"]})
                return
        self.save(f"{stage}-tools", evidence)
        raise RuntimeError(f"Run {run['id']} 缺少 {self.method} 的原始退出码凭据，详见 {self.output}")

    def execute(self):
        self.prepare()
        source, node = self.run("source", request_text(self.method))
        require(not source["memory"]["entries"], f"新流程的来源 Run {source['id']} 已包含记忆")

        def pending():
            items = self.get("flow-memory-list", definitionId=self.flow)["items"]
            return next((row for row in items if row["status"] == "candidate" and row["sourceRunId"] == source["id"]
                         and self.method in row["content"]), None)

        candidate = poll_until(pending, timeout=210, interval=3)
        require(candidate["sourceAttemptId"] == node["attemptId"] and candidate["sourceGeneration"] == node["generation"],
                f"候选 {candidate['id']} 的执行来源不符")
        self.save("candidate", candidate)
        self.browser("approve", candidate=candidate)
        reviewed = json.loads((self.output / "approved.json").read_text(encoding="utf-8"))

        reuse, _ = self.run("reuse", request_text())
        expected = {key: reviewed[key] for key in ("id", "revision", "content", "nodeId", "sourceRunId")}
        require(reuse["memory"]["entries"] == [expected], f"Run {reuse['id']} 未冻结该审阅版本")
        base = self.flow_url.rsplit("/agents/flows/", 1)[0]
        self.browser("adoption", url=f"{base}/agents/runs/{reuse['id']}", reviewed=reviewed)
        return {"runtime": self.runtime, "protocol": self.protocol, "method": self.method, "flow": self.flow,
                "sourceRunId": source["id"], "reuseRunId": reuse["id"], "memoryId": reviewed["id"],
                "revision": reviewed["revision"], "flowUrl": self.flow_url}


def main():
    from memory_acceptance import main as accept_memory

    accept_memory(default_suite="automation")


if __name__ == "__main__":
    main()
