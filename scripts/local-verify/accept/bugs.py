"""Run 显示断言。返回错误说明，没有错误时返回 None。"""

import re

CLOCK = re.compile(r"\d{2}:\d{2}:\d{2}")
SUCCESS = "ACCEPT_COLLECTED_12"


def list_failure_error(status, conclusion, page_text, success_texts):
    """失败或取消的列表行必须显示失败原因，不能显示更早步骤的成功摘要。"""
    if status not in ("failed", "canceled"):
        return f"运行状态不是失败或取消：{status}"
    blob = f"{conclusion or ''}\n{page_text or ''}"
    for text in success_texts:
        if text and text in blob:
            return f"列表行显示了更早步骤的成功摘要：{text}"
    if status == "failed" and not _has_failure_copy(conclusion, page_text):
        return "列表行没有失败原因"
    return None


def _has_failure_copy(conclusion, page_text):
    blob = f"{conclusion or ''}\n{page_text or ''}"
    return "失败" in blob or "取消" in blob


def repeated_code_error(page_text, code):
    if not code:
        return "页面没有失败码"
    count = (page_text or "").count(code)
    if count > 1:
        return f"失败码在页面上出现了 {count} 次：{code}"
    return None


def raw_code_headline_error(page_text, code):
    text = page_text or ""
    for prefix in ("运行失败：", "运行已取消："):
        if f"{prefix}{code}" in text:
            return f"失败标题直接显示了机器码：{prefix}{code}"
    return None


def open_attempt_error(attempts):
    for attempt in attempts or []:
        status = attempt.get("status")
        finished = str(attempt.get("finishedAt") or "")
        if status == "running" and (finished == "" or finished.startswith("0001-")):
            return f"尝试 {attempt.get('number')} 仍是 running，没有结束时间"
    return None


def timeline_error(activity_text, failed_attempts):
    if failed_attempts <= 0:
        return None
    found = (activity_text or "").count("失败")
    if found < failed_attempts:
        return f"运行过程只出现了 {found} 次失败，失败尝试有 {failed_attempts} 次"
    return None


def attempt_times_error(attempt_text):
    text = attempt_text or ""
    if "失败" not in text:
        return "尝试记录里没有失败"
    if CLOCK.search(text) is None:
        return "失败尝试没有时间"
    return None


def queued_shown_as_running_error(db_status, page_text):
    """数据库仍是 queued 时，页面不得把这次运行显示成「运行中」且总耗时 0ms。"""
    if db_status != "queued":
        return f"数据库状态不是 queued：{db_status}"
    text = page_text or ""
    running = "运行中" in text or "正在运行" in text
    zero = "0ms" in text
    if running and zero:
        return "排队的运行被显示成「运行中」，总耗时 0ms"
    if running:
        return "排队的运行被显示成「运行中」"
    if zero:
        return "排队的运行总耗时是 0ms"
    return None


JSON_KEY = '"headline"'
JSON_HEADLINE = "ACCEPT_JSON_HEADLINE"


def raw_json_output_error(page_text):
    """步骤输出不得把 JSON 文档原样放进页面。"""
    text = page_text or ""
    if JSON_KEY in text and JSON_HEADLINE in text:
        return "步骤输出以原始 JSON 展示"
    return None


def completed_count_error(page_text, succeeded, total):
    """失败步骤不得计入已完成数量。"""
    matches = [(int(done), int(shown)) for done, shown in re.findall(r"(\d+) / (\d+)", page_text or "") if int(shown) == total]
    if not matches:
        return "页面没有步骤进度"
    done, shown = matches[0]
    if done > succeeded:
        return f"失败步骤被算进已完成数量：页面是 {done} / {shown}，成功步骤只有 {succeeded}"
    return None


def collapsed_invalid(status, payload):
    code, info = _fault(payload)
    return status == 400 and code == "cowork.invalid" and "invalid cowork request" in info.lower()


def unpublished_admission_error(status, payload):
    """未发布修订不得被收成笼统的 HTTP 400 invalid。"""
    code, info = _fault(payload)
    if collapsed_invalid(status, payload):
        return f"未发布修订被收成 HTTP 400 invalid：{info}"
    specific = status == 404 or "not_found" in code or "not found" in info.lower() or "unpublished" in info.lower() or "not_published" in info.lower()
    if specific:
        return None
    return f"未发布修订没有返回明确的未发布错误：HTTP {status} {code} {info}"


def missing_key_admission_error(status, payload):
    """缺 Workspace Key 不得被收成笼统的 HTTP 400 invalid。503 也不是凭据错误。"""
    code, info = _fault(payload)
    if collapsed_invalid(status, payload):
        return f"缺 Workspace Key 被收成 HTTP 400 invalid：{info}"
    if status == 422 and code == "cowork.workspace_credential_required":
        return None
    if status == 503 and code == "cowork.unavailable":
        return f"缺 Workspace Key 返回了 HTTP 503 {code}，没有给出凭据错误"
    return f"缺 Workspace Key 没有返回凭据错误：HTTP {status} {code} {info}"


def replay_collapsed_error(status, payload):
    code, info = _fault(payload)
    if collapsed_invalid(status, payload):
        return f"补回 Workspace Key 后，同一 Idempotency-Key 仍被收成 HTTP 400 invalid：{info}"
    return None


def _fault(payload):
    if not isinstance(payload, dict):
        return "", ""
    return str(payload.get("code") or ""), str(payload.get("info") or "")
