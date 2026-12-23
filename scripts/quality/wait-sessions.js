// 在同一个工具调用中等待已有终端会话；不启动、重试或终止被等待的命令。
(async function waitSessions(sessionIds, { writeStdin, progress, yieldControl, timeoutMs = 240000 }) {
  if (!sessionIds.length || new Set(sessionIds).size !== sessionIds.length ||
      sessionIds.some(id => !Number.isInteger(id) || id < 1) ||
      !Number.isFinite(timeoutMs) || timeoutMs <= 0) {
    throw new Error("需要非空、唯一的终端 session ID 和正数 timeoutMs");
  }
  const deadline = Date.now() + timeoutMs;
  const sessions = sessionIds.map(session_id => ({ session_id, state: "pending", output: "", exit_code: null }));
  let lastNotice = 0;
  while (sessions.some(session => session.state === "pending")) {
    const pending = sessions.filter(session => session.state === "pending");
    const updates = await Promise.allSettled(pending.map(session => writeStdin({
      session_id: session.session_id, chars: "", yield_time_ms: 1000, max_output_tokens: 4000,
    })));
    let changed = false;
    for (let index = 0; index < pending.length; index++) {
      const session = pending[index], update = updates[index];
      if (update.status === "rejected") {
        session.state = "unknown";
        session.error = String(update.reason);
        changed = true;
        continue;
      }
      const value = update.value;
      if (!value || typeof value.output !== "string") {
        session.state = "unknown";
        session.error = "等待工具没有返回有效输出";
        changed = true;
        continue;
      }
      session.output += value.output;
      if (value.original_token_count > 4000 || /Warning: truncated output/.test(value.output)) session.output_truncated = true;
      if (Number.isInteger(value.exit_code)) {
        session.state = "completed";
        session.exit_code = value.exit_code;
        changed = true;
      } else if (value.session_id !== session.session_id) {
        session.state = "unknown";
        session.error = "等待工具没有确认原会话仍在运行";
        changed = true;
      }
    }
    if (changed || Date.now() - lastNotice >= 30000) {
      if (progress) progress(sessions.map(({ output, error, ...status }) => status));
      if (yieldControl) await yieldControl();
      lastNotice = Date.now();
    }
    if (Date.now() >= deadline || sessions.some(session => session.state === "unknown")) break;
  }
  return {
    status: sessions.every(session => session.state === "completed")
      ? sessions.every(session => session.exit_code === 0) ? "passed" : "failed"
      : "pending",
    sessions,
  };
})
