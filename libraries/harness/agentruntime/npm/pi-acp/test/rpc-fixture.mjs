import { createInterface } from "node:readline";
import { spawn } from "node:child_process";
const send = (value) => process.stdout.write(JSON.stringify(value) + "\n");
let streaming = false;
process.on("SIGTERM", () => {});
setInterval(() => {}, 1000);
send({
  type: "extension_ui_request",
  method: "notify",
  message: "fusion_acp_bridge_ready",
});
createInterface({ input: process.stdin }).on("line", (line) => {
  const q = JSON.parse(line);
  const reply = (data) =>
    send({ type: "response", id: q.id, command: q.type, success: true, data });
  if (q.type === "get_state") {
    reply({ pid: process.pid, isStreaming: streaming, pendingMessageCount: 0 });
    return;
  }
  if (q.type === "hang" || (q.type === "steer" && q.message === "hang")) return;
  if (q.type === "invalid") {
    process.stdout.write("not-json\n");
    return;
  }
  if (q.type === "oversized") {
    process.stdout.write("x".repeat((12 << 20) + 1));
    return;
  }
  if (q.type === "descendant") {
    const child = spawn(
      process.execPath,
      [
        "-e",
        "process.on('SIGTERM',()=>{});process.stdout.write('ready');setInterval(()=>{},1000)",
      ],
      { stdio: ["ignore", "pipe", "ignore"] },
    );
    child.stdout.once("data", () => reply({ pid: child.pid }));
    return;
  }
  if (q.type === "prompt") {
    reply();
    if (q.message === "handled") return;
    if (q.message === "exit-after-settled") {
      send({ type: "agent_settled" });
      process.exit(9);
    }
    streaming = true;
    send({ type: "agent_start" });
    send({
      type: "message_update",
      assistantMessageEvent: {
        type: "text_delta",
        delta: "中文\u2028继续\u2029完成",
      },
    });
    send({ type: "agent_end" });
    return;
  }
  if (q.type === "settle") {
    streaming = false;
    send({ type: "agent_settled" });
    reply();
    return;
  }
  if (q.type === "abort") {
    streaming = false;
    send({ type: "agent_settled" });
    reply();
    return;
  }
  reply();
});
