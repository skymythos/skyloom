#!/usr/bin/env python3
"""用已配置真实模型的隔离环境验证 Hub Agent → Run → Context7 → 工具轨迹。

不替换模型或 MCP 响应，不直接改写 Run 状态；凭据只从本地私有 JSON 读取。
"""

import argparse
import json
import pathlib
import re
import sys
import time
import uuid

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1]))
from lib import Client  # noqa: E402

TOOLS = ["resolve-library-id", "query-docs"]
TERMINAL = {"succeeded", "failed", "canceled"}


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2), encoding="utf-8")


def call_named(calls, name):
    names = {"mcp__context7__" + name, "mcp.context7." + name, "mcp_context7_" + name}
    return [call for call in calls if call.get("name") in names]


def content_text(call, key):
    return (call.get(key) or {}).get("text", "")


def verify_document_run(run, calls):
    require(run["status"] == "succeeded", f"Run failed: {run.get('failure')}")
    node = run["nodes"][0]
    require((node.get("usage") or {}).get("inputTokens", 0) > 0, "No real model usage recorded")
    resolve = call_named(calls, "resolve-library-id")
    docs = call_named(calls, "query-docs")
    require(resolve and docs, "Model did not select both Context7 tools")
    require(resolve[0]["sequence"] < docs[0]["sequence"], "Model queried docs before resolving the library")
    require(resolve[0]["status"] == "completed" and docs[0]["status"] == "completed", "Context7 tool failed")
    require("react" in content_text(resolve[0], "input").lower(), "Wrong library selected")
    output = node.get("output") or {}
    library = output.get("libraryId", "")
    require(library.startswith("/") and library in content_text(resolve[0], "output"), "Library ID was not returned by Context7")
    require(library in content_text(docs[0], "input"), "Documentation lookup used a different library ID")
    doc_text = content_text(docs[0], "output")
    require("useEffect" in doc_text and re.search(r"cleanup|return", doc_text, re.I), "Tool returned no relevant documentation")
    source = output.get("sourceUrl", "")
    require(source.startswith(("https://react.dev/", "https://github.com/reactjs/react.dev/")) and source in doc_text, "Model citation is absent from actual documentation")
    require(output.get("docsVerified") is True and "cleanup" in output.get("result", "").lower(), "Model did not use the documentation")
    return {"libraryId": library, "sourceUrl": source, "inputTokens": node["usage"]["inputTokens"]}


def verify_blocked_run(run, calls, changed):
    require(changed, "Policy was never changed while the task was running")
    require(run["status"] == "succeeded", f"Model did not handle denial: {run.get('failure')}")
    docs = call_named(calls, "query-docs")
    require(docs, "No attempt through the task's cached tool catalog")
    failure = content_text(docs[0], "output")
    require(docs[0]["status"] == "failed" and re.search(r"forbidden|disabled|unknown tool|not found|not allowed|\bmcp_tool_unavailable\b", failure, re.I), "No explicit policy denial returned")
    output = run["nodes"][0].get("output") or {}
    require(output.get("docsVerified") is False and output.get("sourceUrl", "") == "", "Model fabricated successful documentation after denial")
    return {"deniedTool": docs[0]["name"], "toolStatus": docs[0]["status"], "policyChangedAt": changed}


def verify_hidden_run(run, calls):
    require(run["status"] == "succeeded", "Model did not handle unavailable documentation")
    require(call_named(calls, "resolve-library-id"), "Allowed Context7 tool was not selected")
    require(not call_named(calls, "query-docs"), "Disabled tool was exposed to a new task")
    output = run["nodes"][0].get("output") or {}
    require(output.get("docsVerified") is False and output.get("sourceUrl", "") == "", "Model fabricated unavailable documentation")
    return {"hiddenTool": "query-docs"}


class Journey:
    def __init__(self, args):
        credentials = json.loads(args.credentials.read_text())
        self.api = Client(base_url=credentials["baseURL"], cookie_file=args.out / "session.cookies")
        self.api.send("POST", "/auth/login", {"email": credentials["email"], "password": credentials["password"]})
        me = self.api.send("GET", "/api/v1/auth/me")
        self.workspace = credentials.get("workspaceId") or me["workspaceMemberships"][0]["workspaceId"]
        self.model, self.out = args.model, args.out
        self.binding, self.agent_ref, self.environment = None, None, None

    def post(self, operation, **body):
        return self.api.send("POST", "/api/v1/" + operation, body)

    def get(self, operation, **query):
        return self.api.send("GET", "/api/v1/" + operation, query=query)

    def prepare(self):
        assets = self.get("marketplace/asset-list", kind="mcp", scope="public")
        asset = next(value for value in assets if value["name"] == "context7")
        require(asset.get("builtin"), "Context7 is not the production preset")
        release = next(value for value in asset["releases"] if value["version"] == "1.0.0")
        self.binding = {"workspaceId": self.workspace, "assetId": asset["id"], "version": release["version"], "environmentId": "default"}
        env = self.post("environment-config/environments/save", environment={"workspaceId": self.workspace, "name": "Context7 Agent " + uuid.uuid4().hex[:8], "capabilities": [{"kind": "mcp", "ref": f"mcp/{asset['id']}@1.0.0"}]}, expectedRevision=0)
        self.environment = env["id"]
        self.binding["environmentId"] = self.environment
        gateway, model = self.model.split("::", 1)
        name = "context7-agent-" + uuid.uuid4().hex[:8]
        content = {"agentKind": "fusion_managed_role", "schemaVersion": "v1", "name": name, "description": "Context7 real model verification", "version": "1.0.0", "instructions": "Use the declared tools and report their actual results. Never fabricate documentation or citations. Do not bypass a disabled tool with HTTP, browser, files, or another service.", "roles": [], "defaultModel": {"gatewayId": gateway, "model": model}, "capabilityRefs": [{"kind": "mcp", "name": "context7", "assetId": asset["id"], "version": "1.0.0", "digest": "sha256:" + release["digest"].removeprefix("sha256:")}]}
        agent = self.post("marketplace/asset-create", kind="agent", scope="workspace", workspaceId=self.workspace, name=name, displayName="Context7 Agent Test", content=content)
        published = self.post("marketplace/asset-publish", assetId=agent["id"], scope="workspace", version="1.0.0", notes="real model verification", expectedRevision=agent["revision"])
        locked = published["releases"][0]
        self.agent_ref = {"assetId": agent["id"], "releaseId": locked["id"], "version": locked["version"], "digest": locked["digest"]}
        self.set_policy(TOOLS)
        write_json(self.out / "resources.json", {"workspaceId": self.workspace, "binding": self.binding, "agentRef": self.agent_ref, "model": self.model})

    def set_policy(self, tools):
        return self.post("marketplace/mcp-tool-policy-save", **self.binding, allowedTools=tools)

    def start(self, name, pause=False):
        task = "Use Context7 to look up React useEffect cleanup semantics. Resolve the React library ID first; no ID is supplied. Then query the relevant documentation. Explain cleanup on dependency changes and unmount, with a short example. Set libraryId to the exact returned ID, sourceUrl to a verbatim Source URL from the tool result (react.dev or github.com/reactjs/react.dev), docsVerified=true only when documentation was actually retrieved, and result to an explanation including the word cleanup. If documentation is unavailable, set docsVerified=false, sourceUrl='', and explain the denial without answering from memory. Use each Context7 tool at most once."
        if pause:
            task += " After resolve-library-id completes, BEFORE query-docs, use your shell command tool to run exactly `printf 'context7-policy-window\\n'; sleep 35`. Wait for this command to finish before attempting query-docs once, even if you expect it to fail."
        outputs = [{"name": key, "type": kind, "required": True} for key, kind in [("result", "string"), ("libraryId", "string"), ("sourceUrl", "string"), ("docsVerified", "boolean")]]
        definition = {"id": name + "-" + uuid.uuid4().hex[:8], "workspaceId": self.workspace, "name": name, "revision": 0, "executionClass": "job", "activation": "manual", "environmentId": self.environment, "policy": {"timeoutMinutes": 7}, "workGraph": {"workNodes": [{"id": "docs", "name": "React documentation", "agentRef": self.agent_ref, "task": task, "inputs": [], "outputs": outputs, "timeout": "6m", "retries": "0"}], "edges": []}}
        saved = self.post("cowork/definition-save", workspaceId=self.workspace, definition=definition, expectedRevision=0)
        published = self.post("cowork/definition-publish", workspaceId=self.workspace, definitionId=saved["id"], expectedRevision=saved["revision"])
        run = self.post("cowork/run-create", workspaceId=self.workspace, definitionId=saved["id"], revision=published["definition"]["revision"], inputs={})
        print(json.dumps({"case": name, "runId": run["id"]}), flush=True)
        return run["id"]

    def tools(self, run_id):
        page = self.get("cowork/run-tools", workspaceId=self.workspace, runId=run_id)
        calls = []
        for item in page["items"]:
            calls.append(self.post("cowork/run-tool-content", workspaceId=self.workspace, runId=run_id, callId=item["id"], reveal=True))
        return calls

    def finish(self, run_id, name, revoke=False, hidden=False):
        deadline, changed, previous = time.monotonic() + 480, None, None
        while time.monotonic() < deadline:
            run = self.get("cowork/run-get", workspaceId=self.workspace, runId=run_id)
            calls = self.tools(run_id)
            state = (run["status"], tuple((call["name"], call["status"]) for call in calls))
            if state != previous:
                print(json.dumps({"case": name, "status": state[0], "tools": state[1]}), flush=True)
                previous = state
            if revoke and not changed and any(call["status"] == "completed" for call in call_named(calls, "resolve-library-id")):
                self.set_policy(["resolve-library-id"])
                changed = time.time()
                print("Context7 query-docs disabled during active task", flush=True)
            write_json(self.out / (name + "-run.json"), run)
            write_json(self.out / (name + "-tools.json"), calls)
            if run["status"] in TERMINAL:
                if hidden:
                    evidence = verify_hidden_run(run, calls)
                else:
                    evidence = verify_blocked_run(run, calls, changed) if revoke else verify_document_run(run, calls)
                return {"runId": run_id, "status": run["status"], **evidence}
            time.sleep(1)
        raise TimeoutError("Real Agent task did not reach a terminal state")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--credentials", type=pathlib.Path, required=True)
    parser.add_argument("--out", type=pathlib.Path, required=True)
    parser.add_argument("--model", required=True)
    args = parser.parse_args()
    args.out.mkdir(parents=True, exist_ok=True)
    journey = Journey(args)
    journey.prepare()
    evidence = {}
    try:
        run_id = journey.start("context7-documents")
        evidence["documents"] = journey.finish(run_id, "documents")
        run_id = journey.start("context7-policy", pause=True)
        evidence["policy"] = journey.finish(run_id, "policy", revoke=True)
        run_id = journey.start("context7-hidden")
        evidence["hidden"] = journey.finish(run_id, "hidden", hidden=True)
    finally:
        journey.set_policy(TOOLS)
    write_json(args.out / "evidence.json", {"model": args.model, "mockedModel": False, "mockedMCP": False, **evidence})
    print("PASS real Agent Context7 journey", flush=True)


if __name__ == "__main__":
    main()
