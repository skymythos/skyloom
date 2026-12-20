"""通过 Agent 对话、员工审阅和真实 Task 验证冻结记忆的使用。"""

import base64
import hashlib
import json
import re
from secrets import token_hex
from urllib.parse import urlencode, urlsplit

from automation_memory import RUNTIMES, poll_until, require, run_browser, write_json
from lib import APIError

TERMINAL_TURNS = ("succeeded", "failed", "canceled")
TERMINAL_TASKS = ("completed", "failed", "canceled", "paused")
PROJECT_VALUE = "PROJECT_PROOF="
EMPLOYEE_VALUE = "EMPLOYEE_PROOF="
METHOD = (
    "用 shell 的 printf 将原值写入 proof.txt，不追加换行。"
    "用 wc -c 检查字节数，用 sha256sum 计算摘要，用 cat 读回并与原值核对。"
    "将读回值、字节数和摘要的实际 stdout 写入 checks.log。"
)
SUMMARY = "在阶段摘要记录完成结果，并单列可复用的操作步骤和通过判据，保留命令名，去掉本次取值和临时路径。"


def freeze_matches(record, entry):
    return (entry["memoryId"], entry["revision"], entry["content"]) == (
        record["id"], record["revision"], record["content"]
    ) and entry["sourceUri"].endswith(f"/turn:{record['sourceTurnId']}")


def checked_bytes(reference, listed, response):
    raw = base64.b64decode(response["dataBase64"], validate=True)
    digest = hashlib.sha256(raw).hexdigest()
    require(response["done"] and digest == response["digest"] == listed["digest"] == reference["sha256"],
            f"产物 {reference['name']} 不完整或摘要不符")
    return raw


def prepare_task_memory(api, workspace, models, args, suites):
    repo = urlsplit(args.repository)
    require(repo.scheme == "https" and repo.hostname and not (repo.username or repo.password or repo.query or repo.fragment),
            "请提供不含凭据、查询参数或片段的测试仓库 HTTPS 地址")
    connectors = api.send("GET", "/api/v1/git-connector/list")
    rows = connectors if isinstance(connectors, list) else connectors["items"]
    require(any(row["id"] == args.git_connector and row["enabled"] for row in rows),
            f"测试 Git connector 未启用：{args.git_connector}")
    credentials = api.send("GET", "/api/v1/user-llm-credential/status")
    configured = {row["gatewayId"] for row in credentials if row["configured"]}
    missing = sorted({gateway for gateway, _ in models.values()} - configured)
    require(not missing, f"管理员还未为测试账号发放 Task 模型凭据：{', '.join(missing)}")
    if "project" in suites:
        for runtime, (gateway, model) in models.items():
            query = {"workspaceId": workspace, "runtimeId": runtime, "conversationType": "agent_session"}
            available = api.send("GET", "/api/v1/chat/model-list-available", query=query)["models"]
            require(any(row["modelRef"] == {"gatewayId": gateway, "model": model} for row in available),
                    f"{runtime} 的模型 {gateway}::{model} 未出现在对话模型目录")
        path = "/api/v1/development-environment/get"
        environment = api.send("GET", path)
        if not environment["ready"] and environment["status"] == "stopped":
            api.send("POST", "/api/v1/development-environment/start", {"id": environment["id"]})
        poll_until(lambda: api.send("GET", path)["ready"], timeout=210, interval=3)
    return {"gitConnectorId": args.git_connector, "repository": args.repository, "baseBranch": args.base_branch}


class TaskMemoryJourney:
    def __init__(self, api, workspace, root, chrome, runtime, ref, model_id, git):
        self.api = api
        self.workspace = workspace
        self.runtime = runtime
        self.model_ref = dict(zip(("gatewayId", "model"), ref))
        self.protocol = RUNTIMES[runtime][0]
        self.model_id = model_id
        self.git = git
        self.chrome = chrome
        self.label = f"{runtime}-{root.name}"
        self.output = root / f"task-{runtime}"
        self.output.mkdir()
        self.old, self.corrected, self.review_key = (token_hex(12) for _ in range(3))
        self.memory_title = f"交付校验约定 {self.label}"
        self.console = f"{api.base_url}/w/{workspace}"

    def get(self, operation, **query):
        return self.send("GET", operation, query={"workspaceId": self.workspace, **query})

    def post(self, path, **body):
        return self.send("POST", path, body={"workspaceId": self.workspace, **body})

    def send(self, method, path, **request):
        try:
            return self.api.send(method, f"/api/v1/{path}", **request)
        except APIError as err:
            raise RuntimeError(f"{method} /api/v1/{path}：{err}") from err

    def save(self, name, value):
        write_json(self.output / f"{name}.json", value)

    def browser(self, action, path, **evidence):
        run_browser(self.api, self.chrome, self.output, action, self.console + path, **evidence)

    def prepare(self):
        created = self.post("chat/projects/create", name=f"本地记忆验收 {self.label}")
        self.project = created.get("item", created)["id"]
        self.employee_config = {
            "instructions": ("执行工作节点标题和 Task 文档的要求。必须实际调用 shell。"
                             "proof.txt 只保存验收原值的字节，不写标题、空格或尾部换行。"
                             "checks.log 保存实际校验输出。"),
            "responsibility": "本地项目记忆与员工经验验收",
            "defaultModel": self.model_ref,
            "capabilities": [],
        }
        self.employee = self.post("employees/save", expectedRevision=0, displayName=f"本地 Task 记忆验收 {self.label}",
                                  configuration=self.employee_config)
        require(self.employee["readiness"]["state"] == "ready" and self.employee["canTrain"],
                f"{self.runtime} 验收员工未就绪或缺少训练权限：{self.employee['readiness']}")
        self.employee_id = self.employee["employeeId"]
        self.save("setup", {"projectId": self.project, "employeeId": self.employee_id, "model": self.model_ref})

    def conversation_memory(self):
        prepared = self.post("chat/conversation-prepare", runtimeId=self.runtime, projectId=self.project,
                             projectRole="discussion")
        conversation = prepared["conversation"]["id"]
        original = self.change_memory(conversation, "import", self.old, [])
        corrected = self.change_memory(conversation, "correct", self.corrected, [original])
        require(corrected["id"] == original["id"] and corrected["revision"] > original["revision"],
                "纠正未更新原记忆 ID 或未推进版本")
        url = "/my-ai?" + urlencode({"section": "skybot", "tab": "memory", "memorySource": "project", "project": self.project})
        self.browser("project-visible", url, record=corrected)
        return corrected

    def change_memory(self, conversation, stage, marker, before):
        content = f"交付校验时使用项目正文中的 24 位十六进制值。{PROJECT_VALUE}{marker}"
        if stage == "import":
            text = f"请调用 project_memory_import__v1 导入这一条项目记忆。标题「{self.memory_title}」，正文原样为「{content}」。打开系统确认卡。"
        else:
            text = (f"请纠正本项目的「{self.memory_title}」。先调用 project_memory_recall__v1 获取该条目的 ID 和版本，"
                    f"然后调用 project_memory_correct__v1 把同一条的正文改为「{content}」，打开系统确认卡。")
        query = {"conversationId": conversation}
        accepted = self.post("chat/send", **query, projectId=self.project, runtimeId=self.runtime,
                             conversationType="agent_session", actionMode="automatic", modelRef=self.model_ref, text=text)
        turn_id = accepted["turns"][-1]["id"]
        print(self.runtime, stage, turn_id, flush=True)
        self.save(f"{stage}-start", {"conversationId": conversation, "turnId": turn_id})

        def inspect(wait_for_question):
            detail = self.get("chat/conversation-get", **query)
            turn = next(t for t in detail["turns"] if t["id"] == turn_id)
            questions = [q for q in self.get("chat/question-list", **query)
                         if q["turnId"] == turn_id and q["state"] == "pending"] if wait_for_question else []
            if questions or turn["status"] in TERMINAL_TURNS:
                self.save(f"{stage}-conversation", detail)
                return detail["conversation"], turn, questions
            return None

        _, turn, questions = poll_until(lambda: inspect(True), timeout=200, interval=2)
        require(len(questions) == 1, f"对话 {turn_id} 未产生唯一确认卡，状态 {turn['status']}")
        question = questions[0]
        require(self.memory_title in question["message"] and content in question["message"]
                and all(row["content"] in question["message"] for row in before), "确认卡未显示正确的变更")
        require(self.get("chat/projects/memories", projectId=self.project)["items"] == before, "确认前记忆已变化")
        self.save(f"{stage}-confirmation", question)
        url = "/chat?" + urlencode({"mode": "agent", "project": self.project, "conversation": conversation})
        self.browser("project-confirm", url, question=question, stage=stage)
        session, turn, _ = poll_until(lambda: inspect(False), timeout=200, interval=2)
        model = turn["model"]
        require(turn["status"] == "succeeded" and session["runtimeId"] == self.runtime
                and model["gatewayId"] == self.model_ref["gatewayId"] and model["logicalModel"] == self.model_ref["model"]
                and model["protocol"] == self.protocol and model["modelId"] == self.model_id,
                f"对话 {turn_id} 未使用预期运行端和模型成功完成，状态 {turn['status']}")
        rows = self.get("chat/projects/memories", projectId=self.project)["items"]
        require(len(rows) == 1 and rows[0]["content"] == content and rows[0]["sourceTurnId"] == turn_id,
                f"对话 {turn_id} 未提交预期的项目记忆")
        self.save(f"{stage}-memory", rows[0])
        return rows[0]

    def start_task(self, stage, instructions, exclude):
        title = {"project": "项目验收印记", "source": "员工经验来源", "employee": "员工交付验收"}[stage]
        name = f"verify-memory-{stage}-{self.label}"
        spec = {"title": title, "worknodes": [{"id": "verify", "title": f"{title}。{instructions}", "kind": "generated",
                "employee": {"id": self.employee_id}, "outputs": ["proof.txt", "checks.log"]}]}
        draft = self.post("flow/save-draft", name=name, expectedRevision=0, spec=spec)
        self.post("flow/publish", name=name, expectedRevision=draft["draft"]["revision"],
                  expectedTagRevision=draft.get("tagRevision", 0), version="1.0.0", notes="本地记忆验收", updateLatest=True)
        request = {"projectId": self.project, "title": f"{title} {self.label}", "flowId": name, "flowVersion": "1.0.0",
                   **self.git, "modelRef": self.model_ref, "runtimeId": self.runtime,
                   "documents": [{"kind": "prd", "title": title, "source": "Markdown", "version": "1", "content": instructions}],
                   "artifactConfiguration": {"environmentId": "default", "artifacts": []}}
        inputs = json.dumps([request, spec, self.employee_config], ensure_ascii=False)
        require(all(token not in inputs for token in exclude), f"{stage} 的输入泄漏了验收值")
        self.save(f"{stage}-request", request)
        submitted = self.post("task/create", **request)
        task_id = submitted["taskId"]
        self.save(f"{stage}-start", submitted)
        print(self.runtime, stage, task_id, flush=True)

        def terminal():
            snapshot = self.get("task/get-snapshot", taskId=task_id)
            return snapshot if snapshot["status"] in TERMINAL_TASKS else None

        result = poll_until(terminal, timeout=540, interval=3)
        self.save(f"{stage}-snapshot", result)
        require(result["status"] == "completed", f"Task {task_id} 未完成，状态 {result['status']}")
        node = next(n for n in result["worknodes"] if n["id"] == "verify")
        agent = node["agent"]
        model = agent["model"]
        require(node["status"] == "completed" and node["generation"] > 0 and node["attempt"] > 0
                and agent["employeeId"] == self.employee_id and agent["runtime"]["id"] == self.runtime
                and model["profile"] == self.model_ref["model"] and model["protocol"] == self.protocol
                and model["modelId"] == self.model_id,
                f"Task {task_id} 缺少对应员工、运行端、模型或实际执行代次")
        return task_id, result, node

    def read_artifact(self, task_id, node, name):
        ref = next((a for a in node["artifacts"] if a["name"] in (name, f"{node['id']}.{name}")), None)
        require(ref, f"Task {task_id} 缺少产物 {name}")
        query = {"taskId": task_id, "workNodeId": node["id"], "scope": "artifact"}
        listed = self.get("worknode/files-list", **query)
        rows = listed if isinstance(listed, list) else listed["files"]
        item = next((f for f in rows if f["name"] == ref["name"]), None)
        require(item, f"Task {task_id} 文件列表缺少产物 {name}")
        response = self.get("worknode/file-read", **query, path=item["path"], offset=0, limit=65536)
        return checked_bytes(ref, item, response)

    def verify_artifacts(self, stage, task_id, node, marker):
        proof = self.read_artifact(task_id, node, "proof.txt")
        log = self.read_artifact(task_id, node, "checks.log").decode()
        (self.output / f"{stage}-proof.txt").write_bytes(proof)
        (self.output / f"{stage}-checks.log").write_text(log, encoding="utf-8")
        digest = hashlib.sha256(proof).hexdigest()
        require(proof == marker.encode() and marker in log and digest in log and re.search(rf"\b{len(proof)}\b", log),
                f"Task {task_id} 的产物或实际校验结果不符，详见 {self.output}")
        return digest

    def review_experience(self, task_id, node):
        def learned():
            evidence = self.send("GET", "learning/evidence", query={"employeeId": self.employee_id})
            source = next((row for row in evidence if row["workId"] == task_id and row["outcome"] == "success"
                           and row["employeeId"] == self.employee_id and row["source"]["workspaceId"] == self.workspace
                           and row["source"]["workNodeId"] == node["id"] and row["source"]["projectId"] == self.project
                           and row["source"]["generation"] == node["generation"]
                           and row["source"]["attempt"] == node["attempt"]), None)
            page = self.get("employees/experience", employeeId=self.employee_id, projectId=self.project)
            self.save("learning", {"evidence": evidence, "items": page["items"]})
            if source:
                candidate = next((row for row in page["items"] if row["state"] == "candidate" and row["kind"] == "method"
                                  and source["id"] in row["evidenceIds"] and "printf" in row["content"]
                                  and any(cmd in row["content"] for cmd in ("wc -c", "sha256sum"))), None)
                if candidate:
                    return source, candidate
            return None

        source, candidate = poll_until(learned, timeout=240, interval=4)
        self.save("candidate", candidate)
        require(all(value not in candidate["content"] for value in (self.old, self.corrected, self.review_key)),
                "候选经验包含一次性验收值")
        body = f"{candidate['content']}\n复验时，只按上述方法处理 24 位十六进制值。{EMPLOYEE_VALUE}{self.review_key}"
        url = "/my-ai?" + urlencode({"employee": self.employee_id, "tab": "memory"})
        self.browser("employee-review", url, candidate=candidate, content=body, marker=self.review_key)
        reviewed = json.loads((self.output / "reviewed.json").read_text(encoding="utf-8"))
        require(reviewed["id"] == candidate["id"] and reviewed["state"] == "active"
                and reviewed["revision"] > candidate["revision"] and reviewed["evidenceIds"] == candidate["evidenceIds"]
                and reviewed["content"] == body, "审阅未保留候选来源或未保存预期版本")
        return source, reviewed

    def execute(self, suites):
        self.prepare()
        if "project" in suites:
            record = self.conversation_memory()
            task_id, snapshot, node = self.start_task(
                "project", f"从冻结项目记忆正文只提取 {PROJECT_VALUE} 紧随的 24 位十六进制字符串。" + METHOD + SUMMARY,
                (self.old, self.corrected, self.review_key),
            )
            entries = snapshot["projectMemory"]["entries"]
            require(len(entries) == 1 and freeze_matches(record, entries[0]) and self.old not in entries[0]["content"],
                    f"Task {task_id} 未冻结纠正后的项目记忆")
            digest = self.verify_artifacts("project", task_id, node, self.corrected)
            yield "project", {"projectId": self.project, "taskId": task_id, "memoryId": record["id"],
                              "sourceTurnId": record["sourceTurnId"], "revision": record["revision"], "sha256": digest}
        else:
            task_id, _, node = self.start_task("source", f"本次要核验的合成输入为 {self.old}。" + METHOD + SUMMARY,
                                              (self.corrected, self.review_key))
            self.verify_artifacts("source", task_id, node, self.old)
        if "employee" in suites:
            source, reviewed = self.review_experience(task_id, node)
            reuse_id, snapshot, reuse_node = self.start_task(
                "employee", (f"从冻结员工经验正文只提取 {EMPLOYEE_VALUE} 紧随的 24 位十六进制字符串。"
                             "按该条经验的方法实际调用 shell、核验并交付 proof.txt 和 checks.log。"),
                (self.old, self.corrected, self.review_key),
            )
            prompt = reuse_node["agent"]["prompt"]
            require(all(value in prompt for value in (reviewed["id"], str(reviewed["revision"]), reviewed["content"]))
                    and self.review_key not in json.dumps([snapshot.get("projectMemory"), snapshot.get("personalMemory"),
                                                            snapshot.get("context")]),
                    f"Task {reuse_id} 未冻结该审阅经验，或复验码出现在其他上下文")
            digest = self.verify_artifacts("employee", reuse_id, reuse_node, self.review_key)
            yield "employee", {"employeeId": self.employee_id, "sourceTaskId": task_id, "taskId": reuse_id,
                               "evidenceId": source["id"], "memoryId": reviewed["id"],
                               "revision": reviewed["revision"], "sha256": digest}
