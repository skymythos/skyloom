// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatMessageActions, ChatReasoning, ChatReply, turnPresentation } from "./chat-message-presentation";
import { ChatMarkdown } from "./chat-markdown";
import type { ChatConversationEvent } from "../lib/types";
afterEach(() => { cleanup(); vi.restoreAllMocks(); });
const event = (turnId: string, trace: string): ChatConversationEvent => ({ cursor: 1, turnId, type: "turn.succeeded", sequence: 2, occurredAt: "2026-09-10T00:00:00Z", data: { presentation: { reasoning: "检查模型返回的摘要。", traceIds: [trace] } } });

describe("Agent Bot 消息呈现", () => {
 it("Slack 消息无正文气泡，相邻回复复用身份并保留时间与操作", () => {
  render(<>
   <ChatReply layout="slack" aria-label="Agent 回复" avatar={<span>Agent 头像</span>} heading="SkyBot" time="10:11" actions={<button>复制这条回复</button>}><p>完整正文</p></ChatReply>
   <ChatReply layout="slack" continued aria-label="Agent 连续回复" avatar={<span>重复头像</span>} heading="重复名称" time="10:12"><p>继续说明</p></ChatReply>
  </>);
  const first = screen.getByRole("article", { name: "Agent 回复" });
  const next = screen.getByRole("article", { name: "Agent 连续回复" });
  expect(first.getAttribute("data-chat-layout")).toBe("slack");
  expect(first.querySelector('[data-slot="chat-reply-bubble"]')).toBeNull();
  const content = first.querySelector('[data-slot="chat-reply-content"]');
  expect(content?.className).not.toContain("bg-muted");
  expect(content?.className).not.toContain("rounded");
  expect(content?.className).toContain("w-full");
  expect(content?.className).not.toContain("max-w-prose");
  expect(first.querySelector('[data-slot="chat-reply-actions"]')?.textContent).toContain("复制这条回复");
  expect(next.querySelector("header")).toBeNull();
  expect(screen.queryByText("重复头像")).toBeNull();
  expect(next.querySelector("time")?.textContent).toBe("10:12");
  expect(next.querySelector('[data-slot="chat-reply-content"]')?.className).toContain("row-start-1");
 });

 it("回复外框默认保留文档布局，气泡将头像、标题与操作区放在气泡外", () => {
  render(<>
   <ChatReply aria-label="普通回复" data-chat-message-id="plain" avatar={<span>普通头像</span>} heading={<span>普通标题</span>} actions={<button>普通操作</button>} tabIndex={-1}><p>普通正文</p></ChatReply>
   <ChatReply layout="bubble" aria-label="项目主会话回复" data-chat-message-id="project" aria-current="location" avatar={<span>项目头像</span>} heading={<span>项目标题</span>} actions={<button>项目操作</button>} tabIndex={-1}><p>项目正文</p></ChatReply>
  </>);
  const plain = screen.getByRole("article", { name: "普通回复" });
  const project = screen.getByRole("article", { name: "项目主会话回复" });
  expect(plain.getAttribute("data-chat-layout")).toBeNull();
  expect(plain.className).toContain("mb-7");
  expect(plain.querySelector('[data-slot="chat-reply-bubble"]')).toBeNull();
  expect(plain.textContent).toContain("普通标题");
  expect(plain.textContent).toContain("普通正文");
  expect(plain.textContent).toContain("普通操作");
  expect(project.getAttribute("data-chat-layout")).toBe("bubble");
  const avatar = project.querySelector('[data-slot="chat-reply-avatar"]');
  const bubble = project.querySelector('[data-slot="chat-reply-bubble"]');
  expect(avatar?.textContent).toBe("项目头像");
  expect(project.className).toContain("grid-cols-[1.75rem_minmax(0,1fr)]");
  expect(project.className).not.toContain("items-end");
  expect(avatar?.className).toContain("row-start-1");
  expect(bubble?.className).toContain("row-start-2");
  expect(bubble?.className).toContain("col-start-2");
  expect(project.querySelector('[data-slot="chat-reply-actions"]')?.className).toContain("group-focus-within:opacity-100");
  expect(bubble?.textContent).toBe("项目正文");
  expect(bubble?.contains(avatar)).toBe(false);
  expect(bubble?.contains(screen.getByText("项目标题"))).toBe(false);
  expect(bubble?.contains(screen.getByRole("button", { name: "项目操作" }))).toBe(false);
  expect(project.contains(screen.getByText("项目标题"))).toBe(true);
  expect(project.contains(screen.getByRole("button", { name: "项目操作" }))).toBe(true);
  expect(project.getAttribute("data-chat-message-id")).toBe("project");
  expect(project.getAttribute("aria-current")).toBe("location");
  expect(project.tabIndex).toBe(-1);
 });
 it("reason 默认折叠、键盘可展开，正文复制保留 Markdown 并按轮次复制 trace", async () => {
  const user = userEvent.setup(); const copy = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
  const events = [event("old", "old-trace"), event("current", "current-trace")];
  render(<><ChatReasoning events={events} turnId="current" /><ChatMessageActions text={"**正文**\n\n```go\nrun()\n```"} events={events} turnId="current" /></>);
  const reason = screen.getByRole("button", { name: "思考过程" });
  expect(reason.getAttribute("aria-expanded")).toBe("false"); reason.focus(); await user.keyboard("{Enter}");
  expect(reason.getAttribute("aria-expanded")).toBe("true");
  await user.click(screen.getByRole("button", { name: "复制 Markdown" }));
  expect(copy).toHaveBeenLastCalledWith("**正文**\n\n```go\nrun()\n```");
  await user.click(screen.getByRole("button", { name: "复制 trace-id" }));
  expect(copy).toHaveBeenLastCalledWith("current-trace");
 });
 it("没有 reason/trace 不显示空控件，剪贴板失败不会报告复制成功", async () => {
  const user = userEvent.setup(); vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("denied"));
  render(<><ChatReasoning /><ChatMessageActions text="answer" /></>);
  expect(screen.queryByRole("button", { name: "思考过程" })).toBeNull();
  expect(screen.queryByRole("button", { name: "复制 trace-id" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "复制 Markdown" }));
  expect(screen.getByRole("status").textContent).toBe("复制失败，请重试");
 });
 it("空白 reasoning 和工具进度不会伪装成思考过程，失败前已有推理仍保留", () => {
  const events: ChatConversationEvent[] = [
   { cursor: 1, turnId: "tool-only", type: "turn.failed", sequence: 2, occurredAt: "2026-09-11T00:00:00Z", data: { presentation: { reasoning: "  \n\t  ", toolProgress: "正在调用工具" } } },
   { cursor: 2, turnId: "failed-after-reasoning", type: "turn.failed", sequence: 3, occurredAt: "2026-09-11T00:00:01Z", data: { presentation: { reasoning: "已完成请求规划。", toolProgress: "工具执行失败" } } },
  ];
  const { rerender } = render(<ChatReasoning events={events} turnId="tool-only" />);
  expect(screen.queryByRole("button", { name: "思考过程" })).toBeNull();
  rerender(<ChatReasoning events={events} turnId="failed-after-reasoning" />);
  expect(screen.getByRole("button", { name: "思考过程" })).toBeTruthy();
 });
 it("只接收完整、受限的工具参数失败元数据", () => {
  const valid: ChatConversationEvent[] = [{ cursor: 1, turnId: "tool-failure", type: "turn.failed", sequence: 2, occurredAt: "2026-09-11T00:00:00Z", data: { presentation: { toolArgumentFailure: { toolName: "read_workspace_file", issue: "invalid_json", argumentBytes: 0, jsonOffset: 0, rawArguments: "{secret" } } } }];
  expect(turnPresentation(valid, "tool-failure").toolArgumentFailure).toEqual({ toolName: "read_workspace_file", issue: "invalid_json", argumentBytes: 0, jsonOffset: 0 });

  const invalid: ChatConversationEvent[] = [{ cursor: 2, turnId: "unsafe-tool-failure", type: "turn.failed", sequence: 3, occurredAt: "2026-09-11T00:00:01Z", data: { presentation: { toolArgumentFailure: { toolName: "read_workspace_file", issue: "provider_error", argumentBytes: -1, jsonOffset: "0", rawArguments: "secret argument", err: "secret error" } } } }];
  expect(turnPresentation(invalid, "unsafe-tool-failure").toolArgumentFailure).toBeUndefined();
 });
 it("真实 Markdown 代码块只有一层容器，并复制原始代码", async () => {
  const user = userEvent.setup(); const copy = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
  const { container } = render(<ChatMarkdown content={'运行 `python`：\n\n```bash\npython context_kg_lint.py [context-kg路径]\n```\n\n| 退出码 | 含义 |\n| --- | --- |\n| 0 | 通过 |'} />);
  await user.click(await screen.findByRole("button", { name: "复制代码" }));
  expect(copy).toHaveBeenLastCalledWith("python context_kg_lint.py [context-kg路径]");
  expect(container.querySelectorAll('[data-slot="chat-code-block"]')).toHaveLength(1);
  expect(container.querySelectorAll("pre")).toHaveLength(1);
  await waitFor(() => expect(screen.getByRole("table")).toBeTruthy());
 });
});
