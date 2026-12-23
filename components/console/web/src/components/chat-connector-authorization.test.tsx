// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";
import { AssistantExecutionReply } from "./assistant-execution-detail";
import { AgentACPReply } from "./agent-execution-detail";
import { ChatExecutionWorkspace } from "./chat-execution-details";

const turn = { id: "turn", workspaceId: "workspace-a", status: "succeeded" } as ChatConversationTurn;
const required = (extra: Record<string, unknown> = {}): ChatConversationEvent => ({
  cursor: 2, sequence: 2, turnId: turn.id, type: "connector.authorization_required", occurredAt: "2026-11-10T00:00:00Z",
  data: { workspaceId: turn.workspaceId, connectionId: "connection", provider: "feishu", reason: "missing_scope", missingScopes: ["docx:document:create"], ...extra },
});
const native: ChatConversationEvent = { cursor: 1, sequence: 1, turnId: turn.id, type: "agent.acp", occurredAt: "2026-11-10T00:00:00Z", data: { kind: "message", text: "需要重新授权，但模型没有输出链接。" } };
afterEach(cleanup);

it("原生 Agent 的最终回复没有 Markdown 链接时仍有确定的授权操作", async () => {
  render(<ChatExecutionWorkspace scopeKey="workspace"><AgentACPReply sourceKey="source" title="会话" events={[native, required(), required()]} turns={[turn]} turnId={turn.id} onPermission={vi.fn()} /></ChatExecutionWorkspace>);
  expect(await screen.findByText("需要重新授权，但模型没有输出链接。")).toBeTruthy();
  const link = screen.getByRole("link", { name: "前往授权" });
  expect(link.getAttribute("href")).toBe("/w/workspace-a/connectors?type=enterprise&connector=enterprise%3Afeishu");
  expect(link.getAttribute("target")).toBe("_blank");
  expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  expect(screen.getAllByRole("link", { name: "前往授权" })).toHaveLength(1);
});

it.each([undefined, "历史恢复后的最终回复"])("原生会话只有授权事件时仍显示入口，兼容正文回退 %s", async text => {
  render(<ChatExecutionWorkspace scopeKey="workspace"><AgentACPReply sourceKey="source" title="会话" events={[required()]} turns={[{ ...turn, text }]} turnId={turn.id} onPermission={vi.fn()} /></ChatExecutionWorkspace>);
  expect(screen.getAllByRole("link", { name: "前往授权" })).toHaveLength(1);
  if (text) expect(await screen.findByText(text)).toBeTruthy();
});

it("内置助手没有正文或工具快照时仍显示恢复入口，不显示在执行详情副本中", () => {
  render(<ChatExecutionWorkspace scopeKey="workspace"><AssistantExecutionReply sourceKey="source" title="会话" events={[required()]} turns={[turn]} turnId={turn.id} /><AssistantExecutionReply presentation="detail" sourceKey="source" title="会话" events={[required()]} turns={[turn]} turnId={turn.id} /></ChatExecutionWorkspace>);
  expect(screen.getAllByRole("link", { name: "前往授权" })).toHaveLength(1);
});

it("不从模型正文推断授权，也不混入其他轮次、工作区或未知供应商的事件", () => {
  const events = [required({ workspaceId: "other" }), { ...required(), turnId: "other" }, required({ provider: "https://untrusted.example" }), required({ reason: "unknown" })];
  render(<ChatExecutionWorkspace scopeKey="workspace"><AssistantExecutionReply sourceKey="source" title="会话" events={events} turns={[turn]} turnId={turn.id}><p>飞书 missing_scope，需要重新授权。</p></AssistantExecutionReply></ChatExecutionWorkspace>);
  expect(screen.queryByRole("link", { name: "前往授权" })).toBeNull();
});

it("组织应用缺权限时说明管理员操作，入口忽略上报 URL 和命令参数", () => {
  render(<ChatExecutionWorkspace scopeKey="workspace"><AssistantExecutionReply sourceKey="source" title="会话" events={[required({ reason: "application_scope_missing", url: "https://untrusted.example", arguments: "PRIVATE_ARGUMENTS", token: "PRIVATE_TOKEN" })]} turns={[turn]} turnId={turn.id} /></ChatExecutionWorkspace>);
  expect(screen.getByText("组织应用尚未开放所需权限，请联系管理员")).toBeTruthy();
  expect(screen.getByRole("link", { name: "前往授权" }).getAttribute("href")).toMatch(/^\/w\/workspace-a\/connectors\?/);
  expect(document.body.textContent).not.toContain("PRIVATE");
  expect(document.body.innerHTML).not.toContain("untrusted.example");
});

it("支持非飞书连接器链接、授权完成自动恢复提示及手动立即继续兜底", () => {
  const onContinue = vi.fn();
  const gitPending = required({ connectorKind: "git", connectorId: "github-com", provider: "github", waitId: "wait-git", waitState: "pending", reason: "authorization_required" });
  const larkAuthorized = required({ connectorKind: "lark", connectorId: "conn-2", waitId: "wait-lark", waitState: "authorized" });
  render(
    <ChatExecutionWorkspace scopeKey="workspace">
      <AssistantExecutionReply
        sourceKey="source"
        title="会话"
        events={[gitPending, { ...larkAuthorized, cursor: 3, sequence: 3 }]}
        turns={[turn]}
        turnId={turn.id}
        onContinueAuthorization={onContinue}
      />
    </ChatExecutionWorkspace>,
  );
  expect(screen.getByText("等待授权")).toBeTruthy();
  const status = screen.getByRole("status");
  expect(status.textContent).toContain("授权已完成，正在自动恢复执行");
  const links = screen.getAllByRole("link", { name: "前往授权" });
  expect(links[0]!.getAttribute("href")).toBe("/w/workspace-a/connectors?connector=git%3Agithub-com");
  expect(links[1]!.getAttribute("href")).toBe("/w/workspace-a/connectors?type=enterprise&connector=enterprise%3Afeishu");
  const buttons = screen.getAllByRole("button", { name: "手动立即继续" });
  expect(buttons).toHaveLength(1);
  fireEvent.click(buttons[0]!);
  expect(onContinue).toHaveBeenCalledTimes(1);
});
