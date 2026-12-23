// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import { AgentACPTimeline } from "./agent-acp-timeline";
import { AgentActionModeControl } from "./agent-action-mode-control";
import { translate } from "../lib/i18n";
import { localizeColleague } from "../lib/i18n/chat-colleague-projection";
import { mapEmployee } from "../lib/colleague-api";
import type { ChatConversationEvent } from "../lib/types";

function LanguageControl() {
  const { toggleLanguage } = useConsolePreferences();
  return <button onClick={toggleLanguage}>Switch language</button>;
}

beforeEach(() => window.localStorage.clear());
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const events: ChatConversationEvent[] = [{
  cursor: 1, sequence: 1, turnId: "turn-1", type: "agent.acp", occurredAt: "2026-10-08T00:00:00Z",
  data: { kind: "tool", toolId: "call-1", status: "running" },
}, {
  cursor: 2, sequence: 2, turnId: "turn-1", type: "agent.acp", occurredAt: "2026-10-08T00:00:01Z",
  data: {
    kind: "permission",
    permission: {
      id: "perm-1",
      title: "Permission required",
      kind: "execute",
      input: JSON.stringify({ command: "git status", cwd: "/workspace" }),
      options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
    },
  },
}];

describe("聊天界面实时语言", () => {
  it("同一事件对象在切换语言后更新默认工具名、权限动作说明与授权说明", () => {
    render(<ConsolePreferencesProvider><LanguageControl /><AgentACPTimeline events={events} turns={[]} onPermission={() => undefined} /><AgentActionModeControl value="smart_approval" onValueChange={() => undefined} maximum="confirm_each" /></ConsolePreferencesProvider>);
    expect(screen.getByRole("button", { name: "工具调用 · 执行中" })).toBeTruthy();
    expect(screen.getByText("请求执行命令")).toBeTruthy();
    expect(screen.getByText("工作目录：/workspace")).toBeTruthy();
    expect(screen.getByRole("button", { name: "允许一次" })).toBeTruthy();
    expect(screen.getAllByText("超出工作区允许的最高自动化级别").length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: "Switch language" }));
    expect(screen.getByRole("button", { name: "Tool call · Executing" })).toBeTruthy();
    expect(screen.getByText("Request to run command")).toBeTruthy();
    expect(screen.getByText("Working directory: /workspace")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Allow once" })).toBeTruthy();
    expect(screen.getAllByText("Exceeds the workspace automation limit").length).toBeGreaterThan(0);
    expect(screen.queryByText("工具调用")).toBeNull();
  });

  it("缓存的员工默认职责随语言变化，用户填写的职责保持原文", () => {
    const wire = { employeeId: "root-1", displayName: "用户昵称", kind: "root", lifecycle: "active", revision: 1, readiness: { state: "ready", reasons: [] } };
    const employees = [mapEmployee(wire), mapEmployee({ ...wire, employeeId: "root-2", responsibility: "用户填写的职责" })];
    const zh = employees.map(employee => localizeColleague(employee, (key, values) => translate("zh-CN", key, values)));
    const en = employees.map(employee => localizeColleague(employee, (key, values) => translate("en", key, values)));
    expect(zh[0].responsibility).toBe("理解目标、组织交付");
    expect(en[0].responsibility).toBe("Understand goals and organize delivery");
    expect(en[1].responsibility).toBe("用户填写的职责");
    expect(employees[0].responsibility).toBe("理解目标、组织交付");
  });

  it("英文工具数量使用单复数，中文保留同一数量语义", () => {
    expect(translate("en", "chat.agentToolGroup.toolCalls", { count: 1, value1: 1 })).toBe("1 tool call");
    expect(translate("en", "chat.agentToolGroup.toolCalls", { count: 2, value1: 2 })).toBe("2 tool calls");
    expect(translate("zh-CN", "chat.agentToolGroup.toolCalls", { count: 2, value1: 2 })).toBe("2 项工具执行");
  });
});
