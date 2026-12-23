"""运行结果通知的有限模型；检查目标设计，不代表生产实现符合模型。"""

from dataclasses import dataclass, replace
import json
from pathlib import Path

from model import explore, update_at


@dataclass(frozen=True)
class Notification:
    terminal: int = 0
    event: bool = False
    run_starts: int = 1
    configuration: int = 1
    frozen_target: int = 1
    enabled: tuple = (True, True)
    # 0=not projected, 1=pending, 2=delivered, 3=dead
    deliveries: tuple = (0, 0)
    rows: tuple = (0, 0)
    attempts: tuple = (0, 0)
    # Evidence records target version, current authorization and exported fields at send.
    sent: tuple = ((), ())


def notification_steps(state, mutation=""):
    if state.configuration == 1:
        yield "EditNotificationURL(v2)", replace(state, configuration=2)
    for index, enabled in enumerate(state.enabled):
        if enabled:
            yield f"DisableEndpoint({index})", replace(state, enabled=update_at(state.enabled, index, False))
    if not state.terminal:
        for outcome in (1, 2, 3):
            yield f"CommitTerminalResult({outcome})", replace(
                state, terminal=outcome, event=mutation != "lose_terminal_event")
    if state.event:
        for index, status in enumerate(state.deliveries):
            if status == 0 or (mutation == "duplicate_outbox" and state.rows[index] < 2):
                yield f"ProjectEventToDelivery({index})", replace(
                    state, deliveries=update_at(state.deliveries, index, 1),
                    rows=update_at(state.rows, index, state.rows[index] + 1))
    for index, status in enumerate(state.deliveries):
        if status == 1:
            yield from send_steps(state, index, mutation)


def send_steps(state, index, mutation):
    if not state.enabled[index] and mutation != "send_disabled_endpoint":
        yield f"RefuseDisabledEndpoint({index})", replace(
            state, deliveries=update_at(state.deliveries, index, 3))
        return
    version = state.configuration if mutation == "retarget_queued_delivery" else state.frozen_target
    fields = 15 if mutation == "export_all_fields" else 3
    evidence = (version, state.enabled[index], fields)
    for response in ("2xx", "503", "ack_lost"):
        attempt = state.attempts[index] + 1
        status = 2 if response == "2xx" else (3 if attempt == 2 else 1)
        yield f"Send(endpoint={index}, result={response})", replace(
            state, deliveries=update_at(state.deliveries, index, status),
            attempts=update_at(state.attempts, index, attempt),
            sent=update_at(state.sent, index, evidence),
            run_starts=2 if mutation == "rerun_on_notification" else state.run_starts)


def properties(state):
    return {
        "运行终态与持久结果事件一起提交": bool(state.terminal) == state.event,
        "通知重试不重新执行流程": state.run_starts == 1,
        "同一事件与目标只有一条投递记录": all(count <= 1 for count in state.rows),
        "未完成运行不能产生结果通知": not any(state.deliveries) or bool(state.terminal),
        "排队通知不能被配置编辑改投其他地址": all(
            not sent or sent[0] == state.frozen_target for sent in state.sent),
        "已禁用目标不能继续发送": all(not sent or sent[1] for sent in state.sent),
        "只发送明确导出的结果字段": all(not sent or sent[2] & ~3 == 0 for sent in state.sent),
    }


def main():
    verified = explore(Notification(), notification_steps, properties)
    assert verified["ok"], verified
    expected = {
        "lose_terminal_event": "运行终态与持久结果事件一起提交",
        "duplicate_outbox": "同一事件与目标只有一条投递记录",
        "retarget_queued_delivery": "排队通知不能被配置编辑改投其他地址",
        "send_disabled_endpoint": "已禁用目标不能继续发送",
        "export_all_fields": "只发送明确导出的结果字段",
        "rerun_on_notification": "通知重试不重新执行流程",
    }
    counterexamples = {}
    for mutation, expected_property in expected.items():
        result = explore(Notification(), lambda state: notification_steps(state, mutation), properties)
        assert not result["ok"] and result["property"] == expected_property, (mutation, result)
        counterexamples[mutation] = result
    report = {
        "scope": "一次正式运行、三种终态、两个独立通知目标、两版目标配置、每目标最多两次发送",
        "verified": verified,
        "counterexamples": counterexamples,
        "assumptions": ["发布结果和事件的事务原子性", "执行授权判断可信", "固定版本配置和导出快照"],
        "limits": ["未证明生产实现", "未证明跨模型组合", "未证明真实HTTP签名或SSRF防护",
                   "未证明外部效果恰好一次；ack_lost后可以重复发送", "未证明任意故障下最终送达"],
    }
    destination = Path(__file__).with_name("notifications_results.json")
    destination.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps({"verified": verified, "mutations_detected": len(counterexamples),
                      "report": str(destination)}, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
