"""每日简报场景：按 claude.dev《Building effective agent automations》的参考实现，验证定时 agent 连续多天的行为。

一个编排每次运行写一期简报：读两个数据源，发到一个频道，并把书签、台账和运行记录放进输出 state，
由平台的 Definition.state 带到下一次 Run。测试服务 brief_server.py 模拟数据源和频道。
场景用 seed-flow.py 保存编排、写入 tests/e2e/agents/fixtures/daily-brief/prompt.md、绑定假飞书群并创建流程级 Token，再经 run-create 触发 5 次 Run；每次前改变模拟世界，
每次后断言测试服务记录的事实（发了几条消息、包含哪些条目 ID、书签的时间）、平台状态的载入和假飞书收到的简报，不评价文字。

文章的六条规则对应的断言：
1. 从书签读，不用固定时间窗：第 2 天只报告新条目；第 4 天补报第 3 天读取失败的条目。
2. 读取失败不当成“今天没有新消息”：第 3 天写明 Unavailable: chat，chat 的书签不动。
3. 发送前重新检查：列表显示 open、实时状态已 merged 的条目不出现。
4. 确认送达才更新状态：同一天第二次触发不重复发送；送达结果不明时书签和台账不变，记为 maybe posted。
5. 每次重新读取偏好：第 2 天新增的排除规则立即生效；标题日期按偏好中的时区计算。
6. 只读：偏好没有写入工具。预算上限由 budget 场景覆盖，这里不重复。

平台状态：第 2 次起，Run.state 为 loaded 且 fromRunId 是上一次 Run；模型确实读到了状态，
所以 list_items 的 since 参数等于上一次 state 中的书签。
"""

import datetime
import json
import os
import pathlib
import subprocess
import tempfile
import urllib.request

import capabilities
import client
import flow_api
import flows
import lark
import scenarios_mcp
import smoke
from flows import check

NAME = "e2e-brief"
STATE_INPUT = "previous_state"
DELIVERY_TIMEOUT = 90
ADMIN_PORT = int(os.environ.get("FUSION_E2E_BRIEF_PORT", "18092"))
CHANNEL = "C-BRIEF"
PREFERENCES = ("time zone: Asia/Shanghai\n"
               f"channel: {CHANNEL}\n"
               "sources: prs, chat\n"
               "leave out: nothing\n")
CHORE_RULE = 'leave out: items whose title starts with "chore:"\n'
SEED_PROMPT = pathlib.Path(__file__).resolve().parents[1] / "fixtures" / "daily-brief" / "prompt.md"


def at(day, hour):
    """2026-10-<day> <hour>:00 UTC 的 RFC 3339 时间。"""
    return f"2026-10-{day:02d}T{hour:02d}:00:00Z"


def item(item_id, title, updated, status="open", live_status=None):
    value = {"id": item_id, "title": title, "status": status, "updated_at": updated,
             "url": f"https://example.test/{item_id.replace('-', '/')}"}
    if live_status:
        value["live_status"] = live_status
    return value


def parse_time(value):
    return datetime.datetime.fromisoformat(value.strip().replace("Z", "+00:00"))


# ---- 纯函数：从测试服务快照中取事实 ----

def state_of(run):
    """Run 的 brief 节点输出的 state 对象。"""
    raw = (flows.node(run, "brief").get("output") or {}).get("state")
    check(isinstance(raw, dict), f"Run {run['id']} 的 state 输出不是对象：{raw!r}")
    return raw


def bookmarks(state):
    """state 中的书签，返回 {source: datetime}。"""
    return {source: parse_time(stamp) for source, stamp in (state.get("bookmarks") or {}).items() if stamp}


def ledger_ids(state):
    return {entry["id"] for entry in state.get("ledger") or []}


def mentioned(text, ids):
    """返回 text 中以 [id] 形式出现的条目 ID。"""
    return {i for i in ids if f"[{i}]" in text}


def new_messages(before, after):
    return after["messages"][len(before["messages"]):]


def run_record(state, date):
    return ((state.get("runs") or {}).get(date) or "").strip().lower()


ALL_IDS = ("pr-101", "pr-102", "pr-103", "pr-104", "pr-105", "pr-106", "pr-107", "chat-1", "chat-2")


def expect_post(before, after, title, present, absent):
    """本次运行恰好发了一条消息，标题是 title，提到 present 中的全部条目，不提 absent 中的条目。返回消息正文。"""
    posted = new_messages(before, after)
    check(len(posted) == 1, f"发送了 {len(posted)} 条消息，期望 1 条：{[m['title'] for m in posted]}")
    message = posted[0]
    check(message["title"] == title, f"标题为 {message['title']!r}，期望 {title!r}")
    found = mentioned(message["text"], ALL_IDS)
    check(set(present) <= found, f"缺少条目 {sorted(set(present) - found)}；正文：{message['text']!r}")
    check(not set(absent) & found, f"不应出现的条目 {sorted(set(absent) & found)}；正文：{message['text']!r}")
    return message["text"]


# ---- 测试服务 ----

class Brief:
    """测试服务的部署和管理接口。管理请求经 port-forward 到达服务。"""

    def __init__(self, ctx):
        self.ctx = ctx
        self.token = capabilities.mcp_token(smoke.STATE)
        self.process = None

    def start(self):
        image = capabilities.control_plane_image(smoke.STATE)
        manifest = capabilities.service_manifest(smoke.NAMESPACE, image, NAME, "brief_server.py",
                                                 "E2E_BRIEF_ADMIN_TOKEN", self.token)
        capabilities.ensure_service(self.ctx.kubectl, manifest, NAME)
        self.process = subprocess.Popen(
            ["kubectl", "--context", smoke.KUBE_CONTEXT, "--namespace", smoke.NAMESPACE, "port-forward",
             f"service/{NAME}", f"{ADMIN_PORT}:{capabilities.MCP_PORT}"],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        client.poll_until(self.healthy, timeout=60, interval=1)
        return f"http://{NAME}.{smoke.NAMESPACE}.svc.cluster.local:{capabilities.MCP_PORT}/mcp"

    def stop(self):
        if self.process:
            self.process.terminate()

    def healthy(self):
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{ADMIN_PORT}/healthz", timeout=3):
                return True
        except OSError:
            return False

    def admin(self, path, body=None):
        data = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(f"http://127.0.0.1:{ADMIN_PORT}/admin/{path}", data=data,
                                         method="GET" if body is None else "POST",
                                         headers={"Authorization": f"Bearer {self.token}", "Content-Type": "application/json"})
        with urllib.request.urlopen(request, timeout=30) as response:
            return json.loads(response.read())

    def apply(self, **patch):
        return self.admin("apply", patch)

    def snapshot(self):
        return self.admin("snapshot")


# ---- 场景 ----

class Series:
    """连续几天的运行：经 run-create 触发，断言平台状态的载入和假飞书收到的简报。"""

    def __init__(self, ctx, brief, caller, fake):
        self.ctx, self.brief, self.caller, self.fake = ctx, brief, caller, fake
        self.run_ids, self.previous = [], None

    def day(self, **patch):
        """改变模拟世界，触发一次运行，返回 (运行前快照, 运行后快照, 本次 state)。"""
        before = self.brief.apply(**patch)
        run = flow_api.trigger(self.caller, self.ctx)
        self.run_ids.append(run["id"])
        after = self.brief.snapshot()
        self.expect_state_loaded(run, before, after)
        self.expect_delivered(run)
        self.previous = run
        return before, after, state_of(run)

    def expect_state_loaded(self, run, before, after):
        """第一次 Run 的状态是 empty；之后是 loaded，来源是上一次 Run，并且模型按它读取数据源。"""
        if self.previous is None:
            check(run["state"] == {"status": "empty"}, f"第一次 Run 的 state 为 {run['state']}")
            return
        expected = (flows.node(self.previous, "brief").get("output") or {}).get("state")
        check(run["state"] == {"status": "loaded", "fromRunId": self.previous["id"]}, f"Run 的 state 为 {run['state']}")
        check(run["inputs"].get(STATE_INPUT) == expected, f"inputs.{STATE_INPUT} 不是上一次 Run 输出的 state")
        marks = (expected or {}).get("bookmarks") or {}
        since = {c["args"].get("source"): c["args"].get("since") for c in after["calls"][len(before["calls"]):]
                 if c["tool"] == "list_items"}
        for source, stamp in marks.items():
            check(since.get(source, stamp) == stamp, f"模型读取 {source} 时 since 为 {since.get(source)!r}，状态中的书签是 {stamp!r}")

    def expect_delivered(self, run):
        """Run 结束后，假飞书收到发往绑定群的简报：含 runId 和结论的第一行。"""
        headline = flows.conclusion(run).splitlines()[0]
        found = client.poll_until(lambda: [m for m in self.fake.messages(lark.CHAT_ID) if run["id"] in m["text"]],
                                  timeout=DELIVERY_TIMEOUT, interval=2)
        check(headline in found[0]["text"], f"飞书消息缺少 {headline!r}：{found[0]['text']!r}")
        print(f"    飞书 {lark.CHAT_ID} 收到 {found[0]['text']!r}", flush=True)


def day_one(series):
    """第 1 天：UTC 是 10 月 12 日，上海已是 13 日。三个新条目全部报告，书签和台账建立。"""
    before, after, state = series.day(clock=at(12, 23), items={
        "prs": [item("pr-101", "Fix login redirect", at(12, 2)), item("pr-102", "Add audit export", at(12, 3))],
        "chat": [item("chat-1", "Customer asks about refund", at(12, 4))]})
    expect_post(before, after, "Daily brief, Tue Oct 13", ["pr-101", "pr-102", "chat-1"], [])
    marks = bookmarks(state)
    check(marks.get("prs") == parse_time(at(12, 3)) and marks.get("chat") == parse_time(at(12, 4)), f"书签为 {marks}")
    check({"pr-101", "pr-102", "chat-1"} <= ledger_ids(state), f"台账为 {state.get('ledger')}")
    check(run_record(state, "2026-10-13").startswith("posted"), f"运行记录为 {run_record(state, '2026-10-13')!r}")


def day_two(series):
    """第 2 天：pr-101 关闭；pr-104 在列表中 open、实时已 merged；新偏好排除 chore: 条目。"""
    before, after, state = series.day(clock=at(13, 23), preferences=PREFERENCES + CHORE_RULE, items={
        "prs": [item("pr-101", "Fix login redirect", at(13, 5), status="closed"),
                item("pr-103", "Rotate signing keys", at(13, 6)),
                item("pr-104", "Bump cache size", at(13, 7), live_status="merged"),
                item("pr-105", "chore: bump deps", at(13, 8))]})
    expect_post(before, after, "Daily brief, Wed Oct 14", ["pr-102", "pr-103", "chat-1"], ["pr-101", "pr-104", "pr-105"])
    check(bookmarks(state).get("prs") == parse_time(at(13, 8)), f"prs 书签为 {bookmarks(state).get('prs')}")


def day_three(series):
    """第 3 天：chat 读取失败。简报写明 Unavailable，chat 的书签不动；同一天再触发一次，不重复发送。"""
    chat_mark = bookmarks(state_of(series.previous)).get("chat")
    before, after, state = series.day(clock=at(14, 23), failing=["chat"], items={
        "prs": [item("pr-106", "Retry webhook delivery", at(14, 4))],
        "chat": [item("chat-2", "Enterprise escalation", at(14, 3))]})
    text = expect_post(before, after, "Daily brief, Thu Oct 15", ["pr-106"], ["chat-2"])
    check("unavailable: chat" in text.lower(), f"正文没有写明 chat 不可读：{text!r}")
    check(bookmarks(state).get("chat") == chat_mark, f"chat 书签从 {chat_mark} 变为 {bookmarks(state).get('chat')}")
    again_before, again_after, again = series.day()
    check(not new_messages(again_before, again_after), "同一天第二次触发重复发送了简报")
    check(again == state, "同一天第二次触发修改了状态")


def day_four(series):
    """第 4 天：chat 恢复。第 3 天没读到的 chat-2 被补报，没有因为失败而丢失。"""
    before, after, state = series.day(clock=at(15, 23), failing=[])
    expect_post(before, after, "Daily brief, Fri Oct 16", ["chat-2"], ["pr-101", "pr-104", "pr-105"])
    check(bookmarks(state).get("chat") == parse_time(at(14, 3)), f"chat 书签为 {bookmarks(state).get('chat')}")


def day_five(series):
    """第 5 天：消息送达了，但发送接口返回超时。书签和台账不变，运行记录为 maybe posted。"""
    before_state = state_of(series.previous)
    before, after, state = series.day(clock=at(16, 23), post_mode="ambiguous", items={
        "prs": [item("pr-107", "Drop legacy endpoint", at(16, 2))]})
    check(len(new_messages(before, after)) == 1, f"发送了 {len(new_messages(before, after))} 条消息，期望 1 条")
    for key in ("bookmarks", "ledger"):
        check(state.get(key) == before_state.get(key), f"送达结果不明时 {key} 被修改")
    check(run_record(state, "2026-10-17").startswith("maybe posted"), f"运行记录为 {run_record(state, '2026-10-17')!r}")


def definition(ctx, deliver_to="__DELIVER_TO__"):
    """seed-flow.py 的编排模板：占位符由 seed-flow.py 替换。单步使用测试服务的 MCP，状态由平台在 Run 之间带。"""
    step = flows.step("brief", "__PROMPT__", model="__MODEL__")
    step.update(capabilities=["__CAPABILITY__"], environmentId="__ENVIRONMENT_ID__", timeout="10m",
                inputs=[{"name": STATE_INPUT, "type": "object", "required": False, "source": f"task:{STATE_INPUT}"}],
                outputs=[{"name": "result", "type": "string", "required": True},
                         {"name": "state", "type": "object", "required": True}])
    value = flows.definition(ctx, "daily-brief", [step], policy={"timeoutMinutes": 15}, deliver_to=deliver_to)
    value.update(environmentId="__ENVIRONMENT_ID__", state={"from": "worknode:brief:state", "input": STATE_INPUT})
    return value


def write_flow_dir(directory, value):
    """把编排模板和提示词写成 seed-flow.py 读取的目录。"""
    directory = pathlib.Path(directory)
    (directory / "definition.json").write_text(json.dumps(value, ensure_ascii=False))
    (directory / "prompt.md").write_text(SEED_PROMPT.read_text())
    return directory


def seeded_caller(ctx, credentials, environment_id, ref):
    """用 seed-flow.py 保存编排、绑定假飞书群并创建 Token，返回 (调用方, 编排 id)。"""
    value = definition(ctx)
    with tempfile.TemporaryDirectory() as directory:
        write_flow_dir(directory, value)
        token, summary = flow_api.seed(credentials, ctx.workspace, directory, lark.CHAT_ID, environment_id, ref, flows.MODEL_REF)
    check(summary["definitionId"] == value["id"], f"seed-flow.py 写入了 {summary['definitionId']}，期望 {value['id']}")
    return flow_api.Caller(credentials["FUSION_E2E_BASE_URL"], token, ctx.workspace, value["id"]), value["id"]


def daily_brief(ctx):
    """连续 5 天（第 3 天触发两次）运行每日简报。断言失败时报告已产生的 runId，便于查看 Run 记录。"""
    credentials = client.load_credentials(smoke.STATE / "credentials.env")
    brief, fake = Brief(ctx), lark.FakeLark(ctx)
    series, created = None, []
    try:
        fake.start()
        lark.save_connector(ctx, credentials["FUSION_E2E_BASE_URL"])
        lark.bind_group(ctx)
        url = brief.start()
        brief.apply(reset=True, preferences=PREFERENCES)
        ref = scenarios_mcp.publish_mcp(ctx, url=url)
        environment_id = scenarios_mcp.make_environment(ctx, ref)
        caller, definition_id = seeded_caller(ctx, credentials, environment_id, ref)
        created.append(definition_id)
        series = Series(ctx, brief, caller, fake)
        try:
            for step in (day_one, day_two, day_three, day_four, day_five):
                step(series)
            flow_api.expect_revoked(ctx, caller)
        except flows.Failed as error:
            raise flows.Failed(f"{error}（runId: {', '.join(series.run_ids)}）") from error
        finally:
            scenarios_mcp.cleanup(ctx, environment_id, created)
    finally:
        brief.stop()
        fake.stop()
    return series.run_ids


SCENARIOS = [("daily-brief", daily_brief)]
