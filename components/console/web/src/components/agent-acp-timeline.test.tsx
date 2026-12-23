// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { AgentACPTimeline, acpStreamedTurnIds, acpWorkModeConfiguration, hasACPStreamedMessage, projectACPTimeline } from "./agent-acp-timeline";
import { AgentACPReply } from "./agent-execution-detail";
import { ChatExecutionWorkspace } from "./chat-execution-details";
import { ConsolePreferencesProvider } from "./console-preferences";
import { translate } from "../lib/i18n";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

afterEach(() => { cleanup(); localStorage.clear(); });

const event = (cursor: number, kind: string, extra: Record<string, unknown> = {}): ChatConversationEvent => ({ cursor, sequence: cursor, turnId: "turn-1", type: "agent.acp", occurredAt: "2026-09-11T00:00:00Z", data: { kind, ...extra } });

describe("ACP timeline projection", () => {
  it("回复结束与工具失败可以同时保留", () => {
    const result = projectACPTimeline([event(1, "tool", { toolId: "work", status: "failed" }), event(2, "completed")])[0]!;
    expect(result.completed).toBe(true);
    expect(result.tools[0]?.status).toBe("failed");
    expect(translate("zh-CN", "chat.agentAcpTimeline.turnComplete")).toBe("回复结束");
    expect(translate("en", "chat.agentAcpTimeline.turnComplete")).toBe("Reply ended");
  });
  it("工具输入与输出按快照更新，终态保留详情并清除旧截断状态", () => {
    const projection = projectACPTimeline([
      event(1, "tool", { toolId: "bash", title: "bash", status: "running", data: { kind: "execute", input: '{"command":"rg pattern ."}', content: "partial", truncated: true } }),
      event(2, "tool", { toolId: "bash", status: "failed", data: { input: '{"command":"rg pattern ."}', content: "Command exited with code 2", truncated: false } }),
      event(3, "tool", { toolId: "bash", status: "failed" }),
    ])[0]!;
    expect(projection.tools).toEqual([{ id: "bash", title: "bash", status: "failed", kind: "execute", input: '{"command":"rg pattern ."}', content: "Command exited with code 2", terminalIds: [], locations: [] }]);
  });

  it("只接受规范化字符串输入并限制前端预览长度", () => {
    const projection = projectACPTimeline([
      event(1, "tool", { toolId: "long", title: "bash", data: { input: "x".repeat(5000), content: "ok" } }),
      event(2, "tool", { toolId: "invalid", title: "read", data: { input: { private: "not a normalized field" }, truncated: "true" } }),
    ])[0]!;
    expect(projection.tools[0]).toMatchObject({ input: "x".repeat(4096), content: "ok", truncated: true });
    expect(projection.tools[1]).not.toHaveProperty("input");
    expect(projection.tools[1]).not.toHaveProperty("truncated");
  });

  it("完整工具快照显式空值清除旧详情，缺席字段继续保留", () => {
    const projection = projectACPTimeline([
      event(1, "tool", { toolId: "clear", title: "read", data: { input: "old input", content: "old output", terminalIds: ["terminal"], locations: [{ path: "old.go" }] } }),
      event(2, "tool", { toolId: "clear", data: { input: "", content: "", terminalIds: [], locations: [] } }),
      event(3, "tool", { toolId: "clear", status: "completed" }),
      event(4, "tool", { toolId: "diff", title: "edit", data: { content: "", diffs: [{ path: "new.go", oldText: "old", newText: "new" }] } }),
    ])[0]!;
    expect(projection.tools[0]).toEqual({ id: "clear", title: "read", status: "completed", terminalIds: [], locations: [] });
    expect(projection.tools[1]?.content).toBe("--- new.go\nold\n+++\nnew");
  });

  it("预览截断不会留下半个 Unicode 字符", () => {
    const projection = projectACPTimeline([event(1, "tool", { toolId: "unicode", data: { input: "a".repeat(4095) + "🙂", content: "b".repeat(4095) + "🙂" } })])[0]!;
    expect(projection.tools[0]).toMatchObject({ input: "a".repeat(4095), content: "b".repeat(4095), truncated: true });
  });

  it("按序合并 delta、更新同一工具，并在终态保留流式正文", () => {
    const projection = projectACPTimeline([
      event(3, "tool", { toolId: "read", title: "读取文件", status: "running" }),
      event(1, "message", { text: "第一段" }),
      event(2, "message", { text: "第二段" }),
      event(4, "tool", { toolId: "read", title: "读取文件", status: "completed" }),
      event(5, "completed", { text: "完整最终文本，不用于替换 delta" }),
    ]);
    expect(projection).toEqual([expect.objectContaining({ turnId: "turn-1", message: "第一段第二段", completed: true, tools: [{ id: "read", title: "读取文件", status: "completed", terminalIds: [], locations: [] }] })]);
    expect(hasACPStreamedMessage([event(1, "message", { text: "第一段" })], "turn-1")).toBe(true);
  });

  it("只接受标准帧，避免把 provider 私有数据渲染到页面", () => {
    expect(projectACPTimeline([event(1, "vendor.private", { text: "不得显示" })])).toEqual([]);
  });

  it("保留工具更新已有标题，并按 requestId 独立解析并行权限", () => {
    const projection = projectACPTimeline([
      event(1, "tool", { toolId: "read", title: "读取文件", status: "running", data: { kind: "diff", diffs: [{ path: "src/app.ts", oldText: "before", newText: "after" }], terminalIds: ["terminal-1"], locations: [{ path: "src/app.ts" }] } }),
      event(2, "tool", { toolId: "read", status: "completed" }),
      event(3, "permission", { permission: { id: "request-1", title: "读取", options: [] } }),
      event(4, "permission", { permission: { id: "request-2", title: "写入", options: [] } }),
      event(5, "permission_resolved", { requestId: "request-1" }),
    ]);
    expect(projection[0]?.tools).toEqual([{ id: "read", title: "读取文件", status: "completed", kind: "diff", content: "--- src/app.ts\nbefore\n+++\nafter", diffs: [{ path: "src/app.ts", oldText: "before", newText: "after" }], terminalIds: ["terminal-1"], locations: ["src/app.ts"] }]);
    expect(projection[0]?.permissions.map((permission) => permission.id)).toEqual(["request-2"]);
    expect(hasACPStreamedMessage([event(6, "message", { text: "   " })], "turn-1")).toBe(false);
  });

  it("保留消息、工具和后续消息的原始事件顺序", () => {
    const projection = projectACPTimeline([event(1, "message", { text: "开始" }), event(2, "tool", { toolId: "read", title: "读取", status: "running" }), event(3, "message", { text: "结论" })])[0]!;
    expect(projection.items.map((item) => item.type === "tool" ? item.tool.title : item.type === "message" ? item.text : item.type === "question" ? item.id : item.permission.title)).toEqual(["开始", "读取", "结论"]);
  });

  it("将同一轮题目插入首次创建位置，后续更新不复制或移动", () => {
    const projection = projectACPTimeline([
      event(1, "message", { text: "先说明" }),
      { ...event(2, "ignored", { id: "q-1", revision: 1, state: "pending" }), type: "question.updated" as ChatConversationEvent["type"] },
      event(3, "tool", { toolId: "read", title: "读取", status: "running" }),
      event(4, "message", { text: "后续说明" }),
      { ...event(5, "ignored", { id: "q-1", revision: 2, state: "answered" }), type: "question.updated" as ChatConversationEvent["type"] },
    ], [{ id: "q-1", turnId: "turn-1", createdAt: "2026-09-11T00:00:00Z" }])[0]!;
    expect(projection.items.map((item) => item.type === "question" ? item.id : item.type === "tool" ? item.tool.title : item.type === "message" ? item.text : item.permission.title)).toEqual(["先说明", "q-1", "读取", "后续说明"]);
    expect(projection.items.filter((item) => item.type === "question")).toHaveLength(1);
  });

  it("按各自父 Turn 投影题目，缺少创建事件时按 createdAt 放在合适位置", () => {
    const later = (cursor: number, turnId: string, occurredAt: string, kind: string, extra: Record<string, unknown> = {}): ChatConversationEvent => ({ ...event(cursor, kind, extra), turnId, occurredAt });
    const projections = projectACPTimeline([
      later(1, "turn-1", "2026-09-11T00:00:00Z", "message", { text: "第一轮" }),
      later(2, "turn-2", "2026-09-11T00:00:00Z", "message", { text: "第二轮开始" }),
      later(3, "turn-2", "2026-09-11T00:00:02Z", "tool", { toolId: "write", title: "写入", status: "running" }),
    ], [{ id: "q-2", turnId: "turn-2", createdAt: "2026-09-11T00:00:01Z" }]);
    expect(projections.find((item) => item.turnId === "turn-1")?.items.map((item) => item.type)).toEqual(["message"]);
    expect(projections.find((item) => item.turnId === "turn-2")?.items.map((item) => item.type === "question" ? item.id : item.type)).toEqual(["message", "q-2", "tool"]);
  });

  it("让早期时间回退锚点排在较晚的显式创建锚点之前", () => {
    const at = (cursor: number, occurredAt: string, kind: string, extra: Record<string, unknown> = {}): ChatConversationEvent => ({ ...event(cursor, kind, extra), occurredAt });
    const projection = projectACPTimeline([
      at(1, "2026-09-11T00:00:00Z", "message", { text: "开始" }),
      at(3, "2026-09-11T00:00:02Z", "message", { text: "中间" }),
      { ...at(4, "2026-09-11T00:00:03Z", "ignored", { id: "q-created", revision: 1, state: "pending" }), type: "question.updated" as ChatConversationEvent["type"] },
      at(5, "2026-09-11T00:00:04Z", "tool", { toolId: "read", title: "读取", status: "running" }),
    ], [{ id: "q-fallback", turnId: "turn-1", createdAt: "2026-09-11T00:00:01Z" }, { id: "q-created", turnId: "turn-1", createdAt: "2026-09-11T00:00:03Z" }])[0]!;
    expect(projection.items.map((item) => item.type === "question" ? item.id : item.type === "message" ? item.text : item.type === "tool" ? item.tool.title : item.permission.title)).toEqual(["开始", "q-fallback", "中间", "q-created", "读取"]);
  });

  it("同一回退边界内按创建时间排列而非问题 ID", () => {
    const anchors = [
      { id: "a-later", turnId: "turn-1", createdAt: "2026-09-11T00:00:02Z" },
      { id: "z-earlier", turnId: "turn-1", createdAt: "2026-09-11T00:00:01Z" },
    ];
    for (const events of [[], [{ ...event(3, "message", { text: "继续" }), occurredAt: "2026-09-11T00:00:03Z" }]]) {
      expect(projectACPTimeline(events, anchors)[0]!.items.filter((item) => item.type === "question").map((item) => item.id)).toEqual(["z-earlier", "a-later"]);
    }
  });

  it("没有 ACP 帧时也为题目建立可渲染投影", () => {
    const projections = projectACPTimeline([], [{ id: "q-alone", turnId: "turn-alone", createdAt: "2026-09-11T00:00:00Z" }]);
    expect(projections).toEqual([expect.objectContaining({ turnId: "turn-alone", items: [{ type: "question", id: "q-alone" }] })]);
  });
});

it("以实际 configuration 顶层快照读取既有 Turn 的工作模式", () => {
    const configuration = acpWorkModeConfiguration([
      event(1, "configuration", { configuration: { workModes: [{ id: "default", name: "默认" }, { id: "plan", name: "规划" }], currentWorkMode: "default" } }),
      event(2, "configuration", { configuration: { workModes: [{ id: "default", name: "默认" }, { id: "plan", name: "规划" }], currentWorkMode: "plan" } }),
    ], "turn-1");
    expect(configuration).toEqual({ workModes: [{ id: "default", name: "默认" }, { id: "plan", name: "规划" }], currentWorkMode: "plan" });
});


describe("ACP 工具过程", () => {
  it("重连重复工具保留截断预览，不从工具候选生成正文", () => {
    const uiArtifact = { schemaVersion: "fusion.ui/1", spec: { text: "完整内容" } };
    const completed = event(2, "tool", { toolId: "ui", status: "completed", data: { content: "x".repeat(5000), uiArtifact } });
    const projected = projectACPTimeline([event(1, "tool", { toolId: "ui", status: "running" }), completed, completed])[0]!;
    expect(projected.tools).toHaveLength(1);
    expect(projected.items).toHaveLength(1);
    expect(projected.tools[0]).toMatchObject({ truncated: true, status: "completed" });
    expect(projected.tools[0]).not.toHaveProperty("uiArtifact");
  });
  it("普通正文不被投影为载体且不同turn复用toolId互不污染", () => {
    const uiArtifact = { schemaVersion: "fusion.ui/1" };
    const projections = projectACPTimeline([
      event(1, "tool", { toolId: "ui", data: { uiArtifact } }),
      { ...event(2, "tool", { toolId: "ui", data: { content: JSON.stringify(uiArtifact) } }), turnId: "turn-2" },
    ]);
    expect(projections[0]!.tools[0]).not.toHaveProperty("uiArtifact");
    expect(projections[1]!.tools[0].content).toBe(JSON.stringify(uiArtifact));
  });

  it("acpWorkModeConfiguration 在乱序与重复 cursor 下无需拷贝排序且不修改原数组", () => {
    const firstConfig = event(5, "configuration", { configuration: { workModes: [{ id: "default", name: "默认" }, { id: "plan", name: "规划" }], currentWorkMode: "default" } });
    const tiedCursorOlderInArray = event(10, "configuration", { configuration: { workModes: [{ id: "default", name: "默认" }, { id: "plan", name: "规划" }], currentWorkMode: "plan" } });
    const tiedCursorLaterInArray = event(10, "configuration", { configuration: { workModes: [{ id: "default", name: "默认" }, { id: "plan", name: "规划" }], currentWorkMode: "default" } });
    const events = [tiedCursorOlderInArray, firstConfig, tiedCursorLaterInArray];
    const snapshot = events.slice();
    expect(acpWorkModeConfiguration(events, "turn-1")).toEqual({
      workModes: [{ id: "default", name: "默认" }, { id: "plan", name: "规划" }],
      currentWorkMode: "plan",
    });
    expect(events).toEqual(snapshot);
    expect(acpWorkModeConfiguration(events, undefined)).toBeUndefined();
  });

  it("acpStreamedTurnIds 单遍扫描与逐轮 hasACPStreamedMessage 判定一致", () => {
    const events: ChatConversationEvent[] = [
      { ...event(1, "message", { text: "   " }), turnId: "blank-turn" },
      { ...event(2, "thought", { text: "思考" }), turnId: "thought-only" },
      { ...event(3, "message", { text: "有效正文" }), turnId: "streamed-turn" },
      { ...event(4, "message", { text: "第二段" }), turnId: "streamed-turn" },
    ];
    const streamed = acpStreamedTurnIds(events);
    expect([...streamed]).toEqual(["streamed-turn"]);
    for (const id of ["blank-turn", "thought-only", "streamed-turn", "missing"]) {
      expect(streamed.has(id)).toBe(hasACPStreamedMessage(events, id));
    }
    expect(acpStreamedTurnIds(undefined).size).toBe(0);
  });

  it("permission_denied 与 cancelled 以温和 status 回执渲染，其他失败维持 alert", () => {
    const deniedEvents = [event(1, "failed", { errorCode: "permission_denied" })];
    const deniedProjection = projectACPTimeline(deniedEvents)[0]!;
    expect(deniedProjection.failureCode).toBe("permission_denied");
    expect(deniedProjection.failed).toBe("权限请求未获批准。");

    const turn = (failureCode: string): ChatConversationTurn => ({
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "failed", failureCode, revision: 2, nextEventSequence: 2, createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    });

    const view = render(<AgentACPTimeline events={deniedEvents} turns={[turn("permission_denied")]} turnId="turn-1" onPermission={() => undefined} />);
    expect(screen.getByRole("status").textContent).toBe("权限请求未获批准。");
    expect(screen.queryByRole("alert")).toBeNull();

    view.rerender(<AgentACPTimeline events={[event(1, "failed", { errorCode: "timeout" })]} turns={[turn("timeout")]} turnId="turn-1" onPermission={() => undefined} />);
    expect(screen.getByRole("alert").textContent).toBe("本轮执行超时，请重试。");
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("permission_interrupted 时保留可点击的授权按钮且以温和 status 渲染", () => {
    const interruptedEvents = [
      event(1, "permission", {
        permission: {
          id: "perm-1",
          title: "执行构建命令",
          options: [
            { id: "allow-once", name: "允许一次", kind: "allow_once" },
            { id: "reject-once", name: "拒绝", kind: "reject_once" },
          ],
        },
      }),
      event(2, "failed", { errorCode: "permission_interrupted" }),
    ];
    const interruptedTurn: ChatConversationTurn = {
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "failed", failureCode: "permission_interrupted", revision: 2, nextEventSequence: 3,
      createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    };
    const clicked: Array<{ turnId: string; requestId: string; optionId: string }> = [];
    render(
      <AgentACPTimeline
        events={interruptedEvents}
        turns={[interruptedTurn]}
        turnId="turn-1"
        onPermission={(input) => clicked.push(input)}
      />,
    );
    const allowBtn = screen.getByRole("button", { name: "允许一次" }) as HTMLButtonElement;
    expect(allowBtn.disabled).toBe(false);
    expect(screen.getByRole("status").textContent).toContain("休眠或重启");
    expect(screen.queryByRole("alert")).toBeNull();
    allowBtn.click();
    expect(clicked).toEqual([{ turnId: "turn-1", requestId: "perm-1", optionId: "allow-once" }]);
  });

  it("权限请求展示待执行命令、工作目录与原因，且不出现裸 Permission required 或重复命令", () => {
    const runningTurn: ChatConversationTurn = {
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "running", revision: 1, nextEventSequence: 4,
      createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    };
    const command = "git status --short && rg skymythos";
    const events = [
      event(1, "permission", {
        permission: {
          id: "perm-placeholder",
          title: "Permission required",
          kind: "execute",
          input: JSON.stringify({ command, cwd: "/workspace/repo" }),
          reason: "确认仓库状态",
          options: [
            { id: "allow-once", name: "Allow once", kind: "allow_once" },
            { id: "reject-once", name: "Reject", kind: "reject_once" },
          ],
        },
      }),
      event(2, "permission", {
        permission: {
          id: "perm-bash",
          title: `bash: ${command}`,
          kind: "execute",
          toolName: "bash",
          input: JSON.stringify({ command, cwd: "/workspace/other" }),
          options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
        },
      }),
      event(3, "permission", {
        permission: {
          id: "perm-codex",
          title: "Run command",
          kind: "execute",
          toolName: "Run command",
          input: JSON.stringify({ command: "npm test" }),
          options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
        },
      }),
    ];
    render(<AgentACPTimeline events={events} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />);
    expect(screen.queryByText("Permission required")).toBeNull();
    expect(screen.getAllByText("请求执行命令")).toHaveLength(2);
    expect(screen.getByText("请求执行命令 · bash")).toBeTruthy();
    // "Run command" 泛化占位短语不应拼成 "请求执行命令 · Run command"
    expect(screen.queryByText("请求执行命令 · Run command")).toBeNull();
    // 同一条命令只在代码块中出现一次，不会在标题和代码块重复出现
    expect(screen.getAllByText(command)).toHaveLength(2);
    expect(screen.getByText("工作目录：/workspace/repo")).toBeTruthy();
    expect(screen.getByText("确认仓库状态")).toBeTruthy();
    expect(screen.getByText("npm test")).toBeTruthy();
  });

  it("历史权限事件无 input 时通过 toolCallId 回退展示同轮工具参数", () => {
    const runningTurn: ChatConversationTurn = {
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "running", revision: 1, nextEventSequence: 3,
      createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    };
    const events = [
      event(1, "tool", {
        toolId: "call-42",
        title: "bash",
        status: "pending",
        data: { kind: "execute", input: JSON.stringify({ command: "ls -la /tmp", cwd: "/tmp" }) },
      }),
      event(2, "permission", {
        permission: {
          id: "perm-legacy",
          title: "bash",
          kind: "execute",
          toolCallId: "call-42",
          options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
        },
      }),
    ];
    render(<AgentACPTimeline events={events} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />);
    expect(screen.getByText("请求执行命令 · bash")).toBeTruthy();
    expect(screen.getByText("ls -la /tmp")).toBeTruthy();
    expect(screen.getByText("工作目录：/tmp")).toBeTruthy();
  });

  it("Claude/Qwen/Codex/Pi 跨 Runtime 权限卡片去重并本地化次级泛化标题", () => {
    const runningTurn: ChatConversationTurn = {
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "running", revision: 1, nextEventSequence: 5,
      createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    };
    const claudeCmd = "pnpm --dir components/console/web test";
    const qwenCmd = "pytest -q";
    const events = [
      event(1, "permission", {
        permission: {
          id: "perm-claude",
          title: claudeCmd,
          kind: "execute",
          toolName: claudeCmd,
          input: JSON.stringify({ command: claudeCmd, command_description: "运行前端测试" }),
          options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
        },
      }),
      event(2, "permission", {
        permission: {
          id: "perm-qwen",
          title: `${qwenCmd} [in /workspace/pkg] (执行检查)`,
          kind: "execute",
          toolName: "run_shell_command",
          input: JSON.stringify({ command: qwenCmd, directory: "/workspace/pkg", description: "执行检查" }),
          options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
        },
      }),
      event(3, "permission", {
        permission: {
          id: "perm-codex-edit",
          title: "Editing files",
          kind: "edit",
          toolName: "Editing files",
          input: JSON.stringify({ locations: [{ path: "src/index.ts" }] }),
          options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
        },
      }),
      event(4, "permission", {
        permission: {
          id: "perm-pi-grep",
          title: "grep",
          kind: "search",
          toolName: "grep",
          input: JSON.stringify({ pattern: "TODO", path: "src/" }),
          options: [{ id: "allow-once", name: "Allow once", kind: "allow_once" }],
        },
      }),
    ];
    render(<AgentACPTimeline events={events} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />);
    expect(screen.getByText("请求执行命令")).toBeTruthy();
    expect(screen.getAllByText(claudeCmd)).toHaveLength(1);
    expect(screen.getByText("运行前端测试")).toBeTruthy();

    expect(screen.getByText("请求执行命令 · run_shell_command")).toBeTruthy();
    expect(screen.getAllByText(qwenCmd)).toHaveLength(1);
    expect(screen.getByText("工作目录：/workspace/pkg")).toBeTruthy();
    expect(screen.getByText("执行检查")).toBeTruthy();

    expect(screen.getByText("请求修改文件")).toBeTruthy();
    expect(screen.queryByText("请求修改文件 · Editing files")).toBeNull();
    expect(screen.getByText("涉及路径：src/index.ts")).toBeTruthy();

    expect(screen.getByText("请求搜索内容 · grep")).toBeTruthy();
    expect(screen.getByText("涉及路径：src/")).toBeTruthy();
  });

  it("Claude ACP 多行 Shell 权限卡片去重标题、突出警告徽章与主次按钮并在执行摘要显示等待授权", () => {
    const runningTurn: ChatConversationTurn = {
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "running", revision: 1, nextEventSequence: 3,
      createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    };
    const multilineCmd = "F=/workspace/tool-results/out.txt\njq -r '.body.data.count' \"$F\"";
    const events = [
      event(1, "tool", { toolId: "bash-1", title: "Bash", status: "running", data: { kind: "execute", input: JSON.stringify({ command: multilineCmd }) } }),
      event(2, "permission", {
        permission: {
          id: "perm-bash",
          title: multilineCmd,
          kind: "execute",
          toolCallId: "bash-1",
          input: JSON.stringify({ command: multilineCmd }),
          options: [
            { id: "allow", name: "Yes", kind: "allow_once" },
            { id: "deny", name: "No", kind: "reject_once" },
          ],
        },
      }),
    ];
    localStorage.setItem("fusion-chat-detail-mode", "default");
    render(
      <ConsolePreferencesProvider>
        <ChatExecutionWorkspace scopeKey="test-scope">
          <AgentACPReply
            sourceKey="main"
            title="运营查询助手"
            events={events}
            turns={[runningTurn]}
            turnId="turn-1"
            onPermission={() => undefined}
          />
        </ChatExecutionWorkspace>
      </ConsolePreferencesProvider>,
    );

    expect(screen.getByText("请求执行命令 · Bash")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    const card = screen.getByLabelText("Agent 权限请求");
    expect(card.className).toContain("border-warning");
    expect(card.className).toContain("bg-warning-soft");
    expect(screen.getAllByText((_, node) => node?.tagName === "PRE" && node.textContent === multilineCmd)).toHaveLength(1);
    const waitingBadges = screen.getAllByText("等待授权");
    expect(waitingBadges.some((el) => el.getAttribute("data-tone") === "warning")).toBe(true);
    expect(screen.queryByText("执行中")).toBeNull();
    expect(screen.getByRole("button", { name: "允许一次" }).getAttribute("data-variant")).toBe("default");
    expect(screen.getByRole("button", { name: "拒绝" }).getAttribute("data-variant")).toBe("outline");
  });

  it("兼容后端仅含 permission.id 的 permission_resolved 并在工具完成或终态时关闭权限卡", () => {
    const runningTurn: ChatConversationTurn = {
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "running", revision: 1, nextEventSequence: 5,
      createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    };
    const events = [
      event(1, "tool", { toolId: "bash-1", title: "bash", status: "running", data: { kind: "execute" } }),
      event(2, "permission", {
        permission: {
          id: "perm-1",
          title: "Run bash",
          toolCallId: "bash-1",
          options: [{ id: "allow", name: "Allow Once", kind: "allow_once" }],
        },
      }),
      // 真实 agent-runner 落库的 permission_resolved 载荷：仅含 permission.id，不含 title/options 或顶层 requestId。
      event(3, "permission_resolved", { status: "selected", permission: { id: "perm-1" } }),
      event(4, "tool", { toolId: "read-1", title: "read", status: "running", data: { kind: "read" } }),
      event(5, "permission", {
        permission: {
          id: "perm-2",
          title: "Read file",
          toolCallId: "read-1",
          options: [{ id: "allow", name: "Allow Once", kind: "allow_once" }],
        },
      }),
      // 工具已完成时即使未收到 permission_resolved 也应兜底关闭对应权限卡。
      event(6, "tool", { toolId: "read-1", title: "read", status: "completed", data: { kind: "read" } }),
    ];

    render(
      <ConsolePreferencesProvider>
        <AgentACPTimeline events={events} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />
      </ConsolePreferencesProvider>,
    );

    expect(screen.queryByLabelText("Agent 权限请求")).toBeNull();
  });

  it("按 requestId 乐观关闭已提交权限卡并隔离 pending 与错误提示", () => {
    const runningTurn: ChatConversationTurn = {
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "running", revision: 1, nextEventSequence: 3,
      createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    };
    const events = [
      event(1, "permission", {
        permission: {
          id: "perm-a",
          title: "Run bash A",
          options: [{ id: "allow-a", name: "Allow A", kind: "allow_once" }],
        },
      }),
      event(2, "permission", {
        permission: {
          id: "perm-b",
          title: "Run bash B",
          options: [{ id: "allow-b", name: "Allow B", kind: "allow_once" }],
        },
      }),
      event(3, "permission", {
        permission: {
          id: "perm-c",
          title: "Run bash C",
          options: [{ id: "allow-c", name: "Allow C", kind: "allow_once" }],
        },
      }),
    ];

    render(
      <ConsolePreferencesProvider>
        <AgentACPTimeline
          events={events}
          turns={[runningTurn]}
          turnId="turn-1"
          resolvedPermissionIds={new Set(["perm-a"])}
          pendingPermissionId="perm-b"
          permissionError={{ requestId: "perm-c", message: "仅 C 失败" }}
          onPermission={() => undefined}
        />
      </ConsolePreferencesProvider>,
    );

    expect(screen.queryByRole("button", { name: "Allow A" })).toBeNull();
    expect((screen.getByRole("button", { name: "Allow B" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "Allow C" }) as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    expect(screen.getByText("仅 C 失败")).toBeTruthy();
  });

  it("组内存在失败与运行中工具时保留旋转图标，全部工具结束后活跃轮次展示统一思考动画", () => {
    const runningTurn: ChatConversationTurn = {
      id: "turn-1",
      conversationId: "conv-1",
      workspaceId: "ws-1",
      userId: "user-1",
      messageId: "msg-1",
      personalMemorySnapshotId: "",
      personalMemorySnapshotSha256: "",
      requestSha256: "",
      status: "running",
      revision: 1,
      nextEventSequence: 4,
      createdAt: "2026-09-11T00:00:00Z",
      updatedAt: "2026-09-11T00:00:01Z",
    };
    const events: ChatConversationEvent[] = [
      event(1, "tool", { toolId: "t1", title: "bash 1", status: "failed" }),
      event(2, "tool", { toolId: "t2", title: "bash 2", status: "running" }),
    ];
    const { rerender, container } = render(
      <ConsolePreferencesProvider>
        <AgentACPTimeline events={events} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />
      </ConsolePreferencesProvider>,
    );
    const groupTrigger = container.querySelector('[data-slot="agent-tool-group"] button');
    expect(groupTrigger?.querySelector("svg")?.getAttribute("class")).toContain("animate-spin");
    const runningToolsStatus = container.querySelector('[data-slot="agent-thinking-status"]');
    expect(runningToolsStatus?.getAttribute("data-phase")).toBe("runningTools");
    expect(runningToolsStatus?.textContent).toBe("正在执行工具…");
    expect(runningToolsStatus?.querySelector("svg")?.getAttribute("class")).toContain("animate-spin");

    rerender(
      <ConsolePreferencesProvider>
        <AgentACPTimeline
          events={[event(1, "tool", { toolId: "t1", title: "bash 1", status: "completed" }), event(2, "tool", { toolId: "t2", title: "bash 2", status: "failed" })]}
          turns={[runningTurn]}
          turnId="turn-1"
          onPermission={() => undefined}
        />
      </ConsolePreferencesProvider>,
    );
    const thinking = container.querySelector('[data-slot="agent-thinking-status"]');
    expect(thinking?.textContent).toBe("正在思考…");
    expect(thinking?.querySelector("svg")?.getAttribute("class")).toContain("animate-spin");
  });

  it("Turn 运行中且工具已完成、无运行中工具或挂起交互时展示思考中，superseded/待审批/终态时不展示", () => {
    const runningTurn: ChatConversationTurn = {
      id: "turn-1", conversationId: "conv-1", workspaceId: "ws-1", userId: "u-1", messageId: "m-1",
      personalMemorySnapshotId: "snap-1", personalMemorySnapshotSha256: "a".repeat(64), requestSha256: "b".repeat(64),
      status: "running", revision: 1, nextEventSequence: 3,
      createdAt: "2026-09-11T00:00:00Z", updatedAt: "2026-09-11T00:00:01Z",
    };
    const completedTool = event(1, "tool", { toolId: "read-1", title: "read", status: "completed", data: { kind: "read" } });
    const view = render(
      <ConsolePreferencesProvider>
        <AgentACPTimeline events={[completedTool]} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />
      </ConsolePreferencesProvider>,
    );
    expect(screen.getByRole("status").textContent).toBe("正在思考…");

    // superseded 时不展示思考中
    view.rerender(
      <ConsolePreferencesProvider>
        <AgentACPTimeline events={[completedTool]} turns={[runningTurn]} turnId="turn-1" superseded onPermission={() => undefined} />
      </ConsolePreferencesProvider>,
    );
    expect(screen.queryByText("正在思考…")).toBeNull();

    // 有待处理权限卡时不展示思考中
    const permEvent = event(2, "permission", {
      permission: { id: "perm-1", title: "Run bash", options: [{ id: "allow", name: "Allow", kind: "allow_once" }] },
    });
    view.rerender(
      <ConsolePreferencesProvider>
        <AgentACPTimeline events={[completedTool, permEvent]} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />
      </ConsolePreferencesProvider>,
    );
    expect(screen.queryByText("正在思考…")).toBeNull();

    // 有运行中工具时保留底部运行中状态提示（phase="runningTools"）
    const runningTool = event(3, "tool", { toolId: "bash-2", title: "bash", status: "running", data: { kind: "execute" } });
    view.rerender(
      <ConsolePreferencesProvider>
        <AgentACPTimeline events={[completedTool, runningTool]} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />
      </ConsolePreferencesProvider>,
    );
    expect(screen.queryByText("正在思考…")).toBeNull();
    expect(screen.getByText("正在执行工具…")).toBeTruthy();

    // 推理流式进行时 AgentReasoning 头部展示旋转动画，终态时恢复静态图标
    const thoughtEvent = event(4, "thought", { text: "先检查调用链" });
    view.rerender(
      <ConsolePreferencesProvider>
        <AgentACPTimeline events={[thoughtEvent]} turns={[runningTurn]} turnId="turn-1" onPermission={() => undefined} />
      </ConsolePreferencesProvider>,
    );
    const reasoningActive = view.container.querySelector('[data-slot="agent-reasoning"]');
    expect(reasoningActive?.getAttribute("data-running")).toBe("true");
    expect(reasoningActive?.querySelector("svg")?.getAttribute("class")).toContain("animate-spin");

    // 终态时不展示思考中，推理图标也不再旋转
    view.rerender(
      <ConsolePreferencesProvider>
        <AgentACPTimeline events={[thoughtEvent, completedTool]} turns={[{ ...runningTurn, status: "succeeded" }]} turnId="turn-1" onPermission={() => undefined} />
      </ConsolePreferencesProvider>,
    );
    const reasoningDone = view.container.querySelector('[data-slot="agent-reasoning"]');
    expect(reasoningDone?.getAttribute("data-running")).toBeNull();
    expect(reasoningDone?.querySelector("svg")?.getAttribute("class") ?? "").not.toContain("animate-spin");
    expect(screen.queryByText("正在思考…")).toBeNull();
  });
});
