"""在 Stop 时收集检查结果，按会话和工作区内容复用，修复后重新验证。"""

import fcntl
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import time


ROOT = Path.cwd()


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def snapshot(base):
    from check_cache import fingerprint
    return fingerprint("go", ["scripts/quality/go-check.sh", "lint", base])


def run_check(name, command, directory):
    log = directory / f"{name}.log"
    started = time.monotonic()
    with log.open("w") as output:
        try:
            result = subprocess.run(
                command, cwd=ROOT, stdout=output, stderr=subprocess.STDOUT, timeout=400,
            )
            code = result.returncode
        except (OSError, subprocess.TimeoutExpired) as error:
            output.write(f"\n检查未完成：{error}\n")
            code = 1
    content = log.read_text(errors="replace")
    excerpt = content if len(content) <= 6000 else content[:3000] + "\n…\n" + content[-3000:]
    return {
        "name": name, "code": code, "seconds": round(time.monotonic() - started, 1),
        "log": str(log), "output": excerpt,
    }


def report(results):
    return "\n\n".join(
        f"{item['name']}：退出码 {item['code']}，耗时 {item['seconds']} 秒\n"
        f"完整日志：{item['log']}\n{item['output']}"
        for item in results
    )


def emit(**fields):
    print(json.dumps(fields, ensure_ascii=False))


def check(payload, base, directory):
    fingerprint = snapshot(base)
    state_path = directory / "state.json"
    state = json.loads(state_path.read_text()) if state_path.exists() else {}
    if state.get("fingerprint") == fingerprint:
        if state.get("passed"):
            return
        if payload.get("stop_hook_active"):
            emit(systemMessage="质量检查未通过，内容没有变化，停止重复执行。请在交付中说明未解决问题。\n"
                 + report(state["results"]))
            return
    results = [
        run_check("lint", ["python3", "scripts/quality/check_cache.py", "go-lint", "go", "--", "scripts/quality/go-check.sh", "lint", base], directory),
    ]
    passed = all(item["code"] == 0 for item in results)
    if snapshot(base) != fingerprint:
        emit(decision="block", reason="检查期间代码发生变化，结果已失效。请完成修改后重新检查。")
        return
    state_path.write_text(json.dumps({
        "fingerprint": fingerprint, "passed": passed, "results": results,
    }, ensure_ascii=False))
    if not passed:
        emit(decision="block", reason=(
            "本轮快速质量检查未通过。请一次处理以下 lint 问题，再结束本轮以自动复检。"
            "不得通过禁用规则跳过检查。无法修复的环境或外部依赖问题，须在交付中逐项说明。\n\n"
            + report(results)
        ))


def main():
    payload = json.load(sys.stdin)
    try:
        base = git("merge-base", "HEAD", "origin/main").decode().strip()
    except subprocess.CalledProcessError:
        message = "质量检查未完成：无法确定与 origin/main 的共同基点。请修复；无法解决时须在交付中说明。"
        if payload.get("stop_hook_active"):
            emit(systemMessage=message)
        else:
            emit(decision="block", reason=message)
        return
    session = hashlib.sha256(str(payload.get("session_id", "default")).encode()).hexdigest()
    directory = Path(os.fsdecode(git("rev-parse", "--git-path", "fusion-quality")).strip()) / session
    directory.mkdir(parents=True, exist_ok=True)
    # git-path 在每个 worktree 下独立；同会话并发 Stop 复用锁内生成的结果。
    with (directory / "lock").open("w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        check(payload, base, directory.resolve())


if __name__ == "__main__":
    main()
