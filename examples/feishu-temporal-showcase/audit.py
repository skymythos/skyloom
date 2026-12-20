#!/usr/bin/env python3
"""指定飞书群中以 /automation 开头的只读仓库查验，并回复原消息。"""
import argparse
import contextlib
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import threading
import time
import urllib.parse
import urllib.request

from showcase import CLI, Fusion, REPOSITORY


def audit_request(event, chat_id):
    if event.get("chat_id") != chat_id or event.get("sender_type") != "user":
        return None
    text = event.get("content", "")
    if not isinstance(text, str):
        return None
    for mention in event.get("mentions", []):
        for value in [mention.get("key"), "@" + mention.get("name", "")]:
            if value and value != "@":
                text = text.replace(value, "")
    command = re.match(r"^\s*/automation(?:\s+|$)(.*)", text, flags=re.DOTALL)
    if not command:
        return None
    request = command[1].strip()
    message_id = event.get("message_id", "")
    if not re.fullmatch(r"om_[a-zA-Z0-9]+", message_id) or not request or len(request) > 6000:
        return None
    return {"messageId": message_id, "request": request}


def local_endpoint(value):
    url = urllib.parse.urlsplit(value)
    if url.scheme != "http" or url.hostname not in ("localhost", "127.0.0.1"):
        raise ValueError("只能使用本机 HTTP 存储地址")
    return value.rstrip("/")


def snapshot(args):
    metadata = json.loads(subprocess.check_output(
        ["gh", "api", f"repos/{REPOSITORY}/commits/main"], timeout=30))
    commit = metadata["sha"]
    if not re.fullmatch(r"[0-9a-f]{40}", commit):
        raise ValueError("GitHub 返回无效 commit")
    with tempfile.TemporaryDirectory() as directory:
        archive = Path(directory) / "repository.tar.gz"
        with archive.open("wb") as stream:
            subprocess.run(["gh", "api", f"repos/{REPOSITORY}/tarball/{commit}"],
                           stdout=stream, check=True, timeout=120)
        if archive.stat().st_size > 100 << 20:
            raise ValueError("仓库快照超过现有 Automation 的 100 MiB 文件上限")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        key = f"automation/{args.workspace}/inputs/{commit}/{digest}/repository.tar.gz"
        subprocess.run(["aws", "--endpoint-url", args.s3_endpoint, "--region", "us-east-1",
                        "s3", "cp", str(archive), f"s3://{args.bucket}/{key}", "--only-show-errors"],
                       check=True, timeout=120, stdout=subprocess.DEVNULL)
        return {"repository": REPOSITORY, "commit": commit, "archiveSha256": digest}, [{
            "uri": f"s3://{args.bucket}/{key}", "name": "repository.tar.gz",
            "mediaType": "application/gzip", "sizeBytes": archive.stat().st_size, "sha256": digest}]


class Audit(Fusion):
    def api(self, path, body=None, key=""):
        headers = {"Origin": self.args.base, "Content-Type": "application/json"}
        if key:
            headers["Idempotency-Key"] = key
        req = urllib.request.Request(self.args.base + path,
            data=json.dumps(body).encode() if body is not None else None, headers=headers)
        with self.opener.open(req, timeout=60) as response:
            result = json.load(response)
        if result.get("code") != "ok":
            raise RuntimeError("Fusion 拒绝请求：" + str(result.get("code")))
        return result["data"]

    @contextlib.contextmanager
    def ledger(self):
        with self.args.state.with_suffix(".lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            jobs = json.loads(self.args.state.read_text()) if self.args.state.exists() else {}
            yield jobs
            temporary = self.args.state.with_suffix(".tmp")
            temporary.write_text(json.dumps(jobs, ensure_ascii=False, indent=2))
            temporary.replace(self.args.state)

    def submit(self, request):
        identity = [self.args.workspace, self.args.flow, self.args.revision, request["messageId"]]
        key = "audit-" + hashlib.sha256(json.dumps(identity).encode()).hexdigest()
        with self.ledger() as jobs:
            if key not in jobs:
                repository, files = snapshot(self.args)
                jobs[key] = {**request, "repository": repository,
                             "workspaceId": self.args.workspace, "definitionId": self.args.flow,
                             "revision": self.args.revision, "inputs": {
                    "request": request["request"], "repository": repository, "source": files}}
        self.create_pending(key)
        return key

    def create_pending(self, key):
        # 先持久化固定输入，丢失创建响应后使用相同载荷及幂等键恢复。
        with self.ledger() as jobs:
            job = jobs[key]
            if "runId" not in job:
                run = self.api("/api/v1/cowork/run-create", {
                    "workspaceId": job["workspaceId"], "definitionId": job["definitionId"],
                    "revision": job["revision"], "inputs": job["inputs"]}, key)
                job["runId"] = run["id"]
                print(json.dumps({"messageId": job["messageId"], "runId": run["id"]}), flush=True)

    def reply_text(self, job, run):
        conclusions = [n.get("output", {}).get("result") for n in run.get("nodes", [])]
        conclusion = ""
        for result in reversed(conclusions):
            if isinstance(result, str):
                try:
                    decoded = json.loads(result)
                    result = decoded.get("result", decoded)
                except (ValueError, AttributeError):
                    if job["repository"]["commit"] in result:
                        conclusion = result
                        break
            if isinstance(result, dict) and result.get("commit") == job["repository"]["commit"]:
                summary = result.get("summary", result.get("conclusion"))
                if isinstance(summary, str):
                    conclusion = summary
                    for field, label in [("evidence", "证据"), ("scope", "检查范围"), ("uncovered", "未覆盖")]:
                        value = result.get(field)
                        if isinstance(value, list):
                            value = "\n".join(str(item) for item in value[:8])
                        if isinstance(value, str) and value:
                            conclusion += f"\n\n{label}：\n{value}"
                    break
        if not conclusion:
            conclusion = f"执行结束，状态：{run['status']}。未生成可验证结论，请查看运行详情。"
        text = (f"Automation 查验结果：{run['status']}\n"
                f"仓库：{REPOSITORY}\ncommit：{job['repository']['commit']}\n\n" + conclusion[:5000]
                + f"\n\n运行：{self.args.base}/w/{self.args.workspace}/agents/runs/{job['runId']}")
        # 仓库文本不能借结果注入 @all 或其他飞书 mention。
        text = re.sub(r"<at\b", "〈at", text, flags=re.IGNORECASE)
        return text

    def reply(self, job, run):
        text = self.reply_text(job, run)
        token = "audit-reply-" + hashlib.sha256((job["messageId"] + ":" + job["runId"]).encode()).hexdigest()[:32]
        command = CLI + ["--profile", self.args.profile, "im", "+messages-reply", "--as", "bot",
                         "--message-id", job["messageId"], "--reply-in-thread",
                         "--idempotency-key", token, "--text", "-"]
        response = json.loads(subprocess.check_output(command, input=text.encode(), timeout=40))
        if response.get("ok") is not True:
            raise RuntimeError("飞书回复失败：" + str(response.get("error", {}).get("code")))
        return response.get("data", {})

    def reconcile(self):
        with self.ledger() as jobs:
            pending = [(key, dict(j)) for key, j in jobs.items() if not j.get("delivered")]
        for key, job in pending:
            if "runId" not in job:
                self.create_pending(key)
                continue
            query = urllib.parse.urlencode({"workspaceId": job["workspaceId"], "runId": job["runId"]})
            run = self.api("/api/v1/cowork/run-get?" + query)
            if run["status"] not in ("succeeded", "failed", "cancelled", "canceled", "timed_out"):
                continue
            delivery = self.reply(job, run)
            with self.ledger() as jobs:
                jobs[key].update(delivered=True, delivery=delivery, status=run["status"])
            print(json.dumps({"messageId": job["messageId"], "delivered": True}), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", default="http://localhost:18080")
    parser.add_argument("--cookies", required=True)
    parser.add_argument("--workspace", required=True)
    parser.add_argument("--flow", default="feishu-repository-audit")
    parser.add_argument("--revision", type=int, required=True)
    parser.add_argument("--chat-id", required=True)
    parser.add_argument("--profile", required=True)
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--s3-endpoint", type=local_endpoint, default="http://localhost:14568")
    parser.add_argument("--bucket", default="fusion-artifacts")
    parser.add_argument("--duration", type=int, default=3600)
    args = parser.parse_args()
    if not re.fullmatch(r"oc_[a-zA-Z0-9]+", args.chat_id) or not 1 <= args.duration <= 43200:
        parser.error("chat-id 无效，或 duration 不在 1–43200 秒范围")
    os.umask(0o077)
    args.state.parent.mkdir(parents=True, exist_ok=True)
    worker = Audit(args)
    stopped = threading.Event()

    def poll():
        while not stopped.is_set():
            try:
                worker.reconcile()
            except Exception as error:
                print(f"查验或回复恢复失败：{type(error).__name__}", flush=True)
            stopped.wait(5)

    thread = threading.Thread(target=poll, daemon=True)
    thread.start()
    command = CLI + ["--profile", args.profile, "event", "consume", "im.message.receive_v1",
        "--as", "bot", "--timeout", f"{args.duration}s", "--jq",
        "select(.chat_id == " + json.dumps(args.chat_id) + ")"]
    with subprocess.Popen(command, stdout=subprocess.PIPE, text=True) as process:
        try:
            for line in process.stdout:
                try:
                    request = audit_request(json.loads(line), args.chat_id)
                    if request:
                        worker.submit(request)
                except Exception as error:
                    print(f"提交查验失败：{type(error).__name__}", flush=True)
            if process.wait():
                raise RuntimeError("飞书监听失败")
        finally:
            if process.poll() is None:
                process.terminate()
                process.wait(timeout=15)
            stopped.set()
            thread.join(timeout=65)


if __name__ == "__main__":
    main()
