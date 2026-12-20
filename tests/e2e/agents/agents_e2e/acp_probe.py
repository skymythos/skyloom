"""在与 Run Sandbox 同一镜像的 Pod 内直接驱动 claude-agent-acp，报告 Automation 执行器不保存的观测值。

smoke.py 通过 kubectl exec 的 stdin 传入模型分配和本脚本：第一行是模型分配 JSON
（modelId、baseUrl、secret），其余是脚本。Worker 不保存模型密钥，所以脚本不读取进程环境。
脚本按 Automation 执行器的方式设置 Claude 环境，发送一次需要工具调用的提示词，
只向 stdout 输出不含凭据的 JSON 摘要。也可以单独运行：python3 acp_probe.py REF < model.json。
"""

import json
import os
import subprocess
import sys
import tempfile

MODEL_REF = sys.argv[1] if len(sys.argv) > 1 else "apigo::claude-sonnet-5"
PROMPT = "Use the Bash tool to run: echo fusion-probe. Then reply with the single word done."


def claude_environment(model, home):
    """与 acpdriver.Driver.environment("claude") 相同：非 anthropic 提供方用 ANTHROPIC_AUTH_TOKEN。"""
    env = {"HOME": home, "TMPDIR": home, "PATH": os.environ.get("PATH", "")}
    env.update({
        "ANTHROPIC_MODEL": model["modelId"],
        "ANTHROPIC_BASE_URL": model["baseUrl"],
        "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
        "ANTHROPIC_API_KEY": "",
        "ANTHROPIC_AUTH_TOKEN": model["secret"],
    })
    return env


class Session:
    def __init__(self, process):
        self.process = process
        self.next_id = 0
        self.usage = []

    def send(self, message):
        self.process.stdin.write(json.dumps(message) + "\n")
        self.process.stdin.flush()

    def call(self, method, params):
        self.next_id += 1
        self.send({"jsonrpc": "2.0", "id": self.next_id, "method": method, "params": params})
        while True:
            message = json.loads(self.process.stdout.readline() or "null")
            if message is None:
                raise RuntimeError("claude-agent-acp 提前退出")
            if message.get("id") == self.next_id and "method" not in message:
                if "error" in message:
                    raise RuntimeError(f"{method} 失败：{message['error'].get('message', '')}")
                return message["result"]
            self.handle(message)

    def handle(self, message):
        method = message.get("method")
        if method == "session/update":
            update = message["params"]["update"]
            meta = (update.get("_meta") or {}).get("fusion/usage")
            if update.get("sessionUpdate") == "usage_update" and meta:
                self.usage.append(meta)
        elif method == "session/request_permission":
            options = message["params"]["options"]
            chosen = next(o["optionId"] for o in options if o["kind"] in ("allow_once", "allow_always"))
            self.send({"jsonrpc": "2.0", "id": message["id"], "result": {"outcome": {"outcome": "selected", "optionId": chosen}}})
        elif "id" in message:
            self.send({"jsonrpc": "2.0", "id": message["id"], "error": {"code": -32601, "message": "not supported"}})


def model_option(session):
    for option in session.get("configOptions") or []:
        if option.get("category") == "model" or option.get("id") == "model":
            return option
    return None


def load_model(stdin=sys.stdin):
    """返回模型分配。smoke.py 的引导代码已经读出第一行并放在 PROBE_MODEL_LINE 中；单独运行时读 stdin 第一行。"""
    line = globals().get("PROBE_MODEL_LINE") or stdin.readline()
    model = json.loads(line)
    missing = [key for key in ("modelId", "baseUrl", "secret") if not model.get(key)]
    if missing:
        raise ValueError(f"模型分配缺少 {missing}")
    return model


def main():
    model = load_model()
    home = tempfile.mkdtemp(prefix="acp-probe-")
    process = subprocess.Popen(["claude-agent-acp"], cwd=home, env=claude_environment(model, home), text=True,
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    try:
        acp = Session(process)
        acp.call("initialize", {"protocolVersion": 1, "clientInfo": {"name": "fusion-e2e-probe", "version": "1"}})
        session = acp.call("session/new", {"cwd": home, "mcpServers": []})
        option = model_option(session)
        offered = [o.get("value") for o in (option or {}).get("options", [])]
        result = acp.call("session/prompt", {"sessionId": session["sessionId"], "prompt": [{"type": "text", "text": PROMPT}]})
    finally:
        process.kill()
    quota = (result.get("_meta") or {}).get("quota") or {}
    print(json.dumps({
        "modelRef": MODEL_REF,
        "modelId": model["modelId"],
        "offeredModels": offered,
        "currentModel": (option or {}).get("currentValue"),
        "stopReason": result.get("stopReason"),
        "usageUpdates": acp.usage,
        "turnTokens": quota.get("token_count"),
        "modelUsage": quota.get("model_usage"),
    }))


if __name__ == "__main__":
    main()
