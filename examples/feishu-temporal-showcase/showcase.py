#!/usr/bin/env python3
"""用官方飞书长连接或 GitHub PR 轮询触发现有 Fusion Automation。"""
import argparse
import fcntl
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
import urllib.parse
import urllib.request

REPOSITORY = "SkyMythos-ai/fusion-harness"
PR = re.compile(r"https://github\.com/SkyMythos-ai/fusion-harness/pull/([1-9][0-9]*)(?=$|[\s/)#?\]])")
CLI = ["npm", "exec", "--yes", "--package", "@larksuite/cli@1.0.98", "--", "lark-cli"]


def message_request(event, chat_id):
    """仅明确的用户命令触发；群消息与 PR 正文都不作为 shell 代码。"""
    if event.get("chat_id") != chat_id or event.get("sender_type") != "user":
        return None
    text = event.get("content", "")
    if not isinstance(text, str) or "/showcase temporal " not in text:
        return None
    match = PR.search(text)
    if not match or not event.get("message_id"):
        return None
    return int(match[1]), "feishu:" + event["message_id"]


def github_pr(number):
    raw = subprocess.check_output(
        ["gh", "api", f"repos/{REPOSITORY}/pulls/{number}"], timeout=30
    )
    pr = json.loads(raw)
    return {"number": pr["number"], "url": pr["html_url"], "title": pr["title"],
            "head": pr["head"]["sha"], "updatedAt": pr["updated_at"]}


class Fusion:
    def __init__(self, args):
        url = urllib.parse.urlsplit(args.base)
        if url.scheme != "http" or url.hostname not in ("localhost", "127.0.0.1"):
            raise ValueError("showcase 仅连接本机 Fusion，不向远程地址发送会话")
        self.args = args
        jar = http.cookiejar.MozillaCookieJar(args.cookies)
        jar.load(ignore_discard=True, ignore_expires=True)
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))

    def start(self, number, event_key):
        pr = github_pr(number)
        identity = json.dumps([self.args.workspace, self.args.flow, self.args.revision,
                               pr["number"], pr["head"]], separators=(",", ":"))
        key = "showcase-" + hashlib.sha256(identity.encode()).hexdigest()
        # 两个入口共用账本与锁；请求失去响应后仍以同一幂等键重试。
        with self.args.state.with_suffix(".lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            seen = json.loads(self.args.state.read_text()) if self.args.state.exists() else {}
            if key in seen:
                receipt = {**seen[key], "eventKey": event_key, "reused": True}
            else:
                receipt = self.create(pr, event_key, key)
                seen[key] = receipt
                temporary = self.args.state.with_suffix(".tmp")
                temporary.write_text(json.dumps(seen, ensure_ascii=False, indent=2))
                temporary.replace(self.args.state)
        print(json.dumps(receipt, ensure_ascii=False), flush=True)
        return receipt

    def create(self, pr, event_key, key):
        body = {"workspaceId": self.args.workspace, "definitionId": self.args.flow,
                "revision": self.args.revision, "inputs": {
                    "pr": json.dumps(pr, ensure_ascii=False),
                    "request": "增加独立 Temporal/Fusion Automation 测试案例，验证成功、503重试、失败、取消；不改核心、不提交推送。"}}
        if getattr(self.args, "module_ref", None):
            body["inputs"]["source_files"] = [json.loads(self.args.module_ref.read_text())]
        req = urllib.request.Request(self.args.base + "/api/v1/cowork/run-create",
            data=json.dumps(body).encode(), method="POST", headers={
                "Origin": self.args.base, "Content-Type": "application/json", "Idempotency-Key": key})
        with self.opener.open(req, timeout=60) as response:
            result = json.load(response)
        if result.get("code") != "ok":
            raise RuntimeError("Fusion 拒绝触发：" + str(result.get("code")))
        run = result["data"]
        receipt = {"eventKey": event_key, "runId": run["id"], "pr": pr,
                   "url": f"{self.args.base}/w/{self.args.workspace}/agents/runs/{run['id']}"}
        return receipt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["feishu", "pr", "once"])
    parser.add_argument("--base", default="http://localhost:18080")
    parser.add_argument("--cookies", required=True)
    parser.add_argument("--workspace", required=True)
    parser.add_argument("--flow", default="feishu-pr-temporal-showcase")
    parser.add_argument("--revision", type=int, required=True)
    parser.add_argument("--chat-id")
    parser.add_argument("--profile")
    parser.add_argument("--module-ref", type=Path, help="Temporal故障注入源码的ArtifactRef JSON文件")
    parser.add_argument("--catch-up", action="store_true", help="处理目标群最近10条中的显式 showcase 命令")
    parser.add_argument("--pr", type=int, default=135)
    parser.add_argument("--duration", type=int, default=1200)
    parser.add_argument("--state", type=Path, required=True)
    args = parser.parse_args()
    if not 1 <= args.duration <= 1800:
        parser.error("duration 必须在 1–1800 秒之间")
    if args.mode == "feishu" and not re.fullmatch(r"oc_[a-zA-Z0-9]+", args.chat_id or ""):
        parser.error("feishu 模式需要 --chat-id")
    os.umask(0o077)
    args.state.parent.mkdir(parents=True, exist_ok=True)
    fusion = Fusion(args)
    start = fusion.start

    if args.mode == "once":
        pr = github_pr(args.pr)
        start(args.pr, f"github:{args.pr}:{pr['head']}")
    elif args.mode == "pr":
        deadline = time.monotonic() + args.duration
        while time.monotonic() < deadline:
            pr = github_pr(args.pr)
            start(args.pr, f"github:{args.pr}:{pr['head']}")
            time.sleep(min(15, max(0, deadline - time.monotonic())))
    else:
        if args.catch_up:
            command = CLI + (["--profile", args.profile] if args.profile else []) + [
                "api", "GET", "/open-apis/im/v1/messages", "--as", "bot", "--params",
                json.dumps({"container_id_type": "chat", "container_id": args.chat_id,
                            "page_size": 10, "sort_type": "ByCreateTimeDesc"})]
            result = json.loads(subprocess.check_output(command, timeout=30))
            if result.get("ok") is not True:
                raise RuntimeError("无法读取指定群消息：" + str(result.get("error", {}).get("code")))
            for message in reversed(result.get("data", {}).get("items", [])):
                content = json.loads(message.get("body", {}).get("content", "{}"))
                request = message_request({"chat_id": args.chat_id,
                    "sender_type": message.get("sender", {}).get("sender_type"),
                    "message_id": message.get("message_id"), "content": content.get("text", "")}, args.chat_id)
                if request:
                    start(*request)
        # CLI 在输出事件前过滤目标群；stderr 保留 ready 与断线诊断。
        expression = 'select(.chat_id == ' + json.dumps(args.chat_id) + ')'
        command = CLI + (["--profile", args.profile] if args.profile else []) + ["event", "consume", "im.message.receive_v1", "--as", "bot",
                         "--timeout", f"{args.duration}s", "--jq", expression]
        with subprocess.Popen(command, stdout=subprocess.PIPE, text=True) as process:
            try:
                for line in process.stdout:
                    event = json.loads(line)
                    request = message_request(event, args.chat_id)
                    if request:
                        start(*request)
                if process.wait():
                    raise RuntimeError("飞书监听失败，查看 stderr")
            finally:
                if process.poll() is None:
                    process.terminate()
                    process.wait(timeout=15)


if __name__ == "__main__":
    main()
