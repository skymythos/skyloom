// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { useCallback, useMemo, useRef, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MessageContentRenderer } from "./assistant-ui/message-content-renderer";
import { AgentACPTimeline, createACPTimelineProjector } from "./agent-acp-timeline";
import { WorkspaceChatDraftComposer } from "./workspace-chat-draft-composer";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

const markdownRenderSpy = vi.fn();
const textareaRenderSpy = vi.fn();

vi.mock("./chat-markdown", () => ({
  ChatMarkdown: ({ content, streaming }: { content: string; streaming?: boolean }) => {
    markdownRenderSpy(content, Boolean(streaming));
    return <p data-streaming={streaming ? "true" : "false"}>{content}</p>;
  },
}));

vi.mock("./ui/textarea", async () => {
  const actual = await vi.importActual<typeof import("./ui/textarea")>("./ui/textarea");
  return {
    Textarea: (props: React.ComponentProps<typeof actual.Textarea>) => {
      textareaRenderSpy();
      return <actual.Textarea {...props} />;
    },
  };
});

afterEach(() => {
  cleanup();
  markdownRenderSpy.mockClear();
  textareaRenderSpy.mockClear();
});

const acpEvent = (cursor: number, turnId: string, kind: string, text?: string): ChatConversationEvent => ({
  cursor,
  sequence: cursor,
  turnId,
  type: "agent.acp",
  occurredAt: "2026-11-22T00:00:00Z",
  data: { kind, ...(text !== undefined ? { text } : {}) },
});

describe("流式更新渲染隔离", () => {
  it("连续 10 次流式 delta 只重渲染活跃消息的 MessageContentRenderer，历史消息保持 1 次", async () => {
    const historyRenderSpy = vi.fn();
    const activeRenderSpy = vi.fn();

    function StreamFixture({ activeText }: { activeText: string }) {
      const renderText = useCallback((text: string) => {
        if (text === "历史已完成回复") historyRenderSpy();
        else activeRenderSpy(text);
        return <p>{text}</p>;
      }, []);
      const messages = [
        { id: "m-history", text: "历史已完成回复", revision: 1 },
        { id: "m-active", text: activeText, revision: activeText.length },
      ];
      return <>
        {messages.map((item) => (
          <MessageContentRenderer
            key={item.id}
            text={item.text}
            contentRevision={item.revision}
            source={{ workspaceId: "ws", conversationId: "c1", scopeKey: "scope", messageId: item.id }}
            renderText={renderText}
          />
        ))}
      </>;
    }

    const view = render(<StreamFixture activeText="初始流式片段" />);
    expect(historyRenderSpy).toHaveBeenCalledTimes(1);
    expect(activeRenderSpy).toHaveBeenCalledTimes(1);

    for (let step = 1; step <= 10; step++) {
      view.rerender(<StreamFixture activeText={`初始流式片段+${step}`} />);
    }

    expect(historyRenderSpy).toHaveBeenCalledTimes(1);
    expect(activeRenderSpy).toHaveBeenCalledTimes(11);
    expect(screen.getByText("初始流式片段+10")).toBeTruthy();
  });

  it("连续 10 次流式 ACP 帧只重渲染活跃 Turn，历史完成 Turn 的 AgentACPTimeline 保持 1 次", async () => {
    const baseEvents: ChatConversationEvent[] = [
      acpEvent(1, "turn-done", "message", "历史完成轮次回复"),
      acpEvent(2, "turn-done", "completed"),
      acpEvent(3, "turn-active", "message", "活跃输出-0"),
    ];
    const baseTurns: ChatConversationTurn[] = [
      { id: "turn-done", workspaceId: "ws", conversationId: "c1", messageId: "m1", status: "succeeded", revision: 2, createdAt: "2026-11-22T00:00:00Z" } as ChatConversationTurn,
      { id: "turn-active", workspaceId: "ws", conversationId: "c1", messageId: "m2", status: "running", revision: 1, createdAt: "2026-11-22T00:00:01Z" } as ChatConversationTurn,
    ];

    function TimelineFixture({ events, turns }: { events: ChatConversationEvent[]; turns: ChatConversationTurn[] }) {
      const projector = useMemo(() => createACPTimelineProjector({ immutableEvents: true }), []);
      const projectionByTurn = useMemo(
        () => new Map(projector(events, []).map((projection) => [projection.turnId, projection])),
        [projector, events],
      );
      // 刻意模拟 WorkspaceChatContent 每帧新建 turns 对象切片与内联 onPermission 回调。
      const clonedTurns = turns.map((turn) => ({ ...turn }));
      return <>
        {clonedTurns.map((turn) => (
          <AgentACPTimeline
            key={turn.id}
            turnId={turn.id}
            turns={clonedTurns}
            events={events}
            projectionByTurn={projectionByTurn}
            presentation="reply"
            onPermission={() => {}}
          />
        ))}
      </>;
    }

    const view = render(<TimelineFixture events={baseEvents} turns={baseTurns} />);
    await waitFor(() => {
      expect(screen.getByText("历史完成轮次回复")).toBeTruthy();
      expect(screen.getByText("活跃输出-0")).toBeTruthy();
    });
    const historyCallsAtMount = markdownRenderSpy.mock.calls.filter(([text]) => text === "历史完成轮次回复").length;
    expect(historyCallsAtMount).toBe(1);
    expect(screen.getByText("活跃输出-0").getAttribute("data-streaming")).toBe("true");
    expect(screen.getByText("历史完成轮次回复").getAttribute("data-streaming")).toBe("false");

    let currentEvents = baseEvents;
    for (let step = 1; step <= 10; step++) {
      currentEvents = [...currentEvents, acpEvent(3 + step, "turn-active", "message", `+${step}`)];
      view.rerender(<TimelineFixture events={currentEvents} turns={baseTurns} />);
    }

    const historyCallsAfter = markdownRenderSpy.mock.calls.filter(([text]) => text === "历史完成轮次回复").length;
    const activeCallsAfter = markdownRenderSpy.mock.calls.filter(([text]) => typeof text === "string" && text.startsWith("活跃输出-0")).length;
    expect(historyCallsAfter).toBe(1);
    expect(activeCallsAfter).toBe(11);
  });

  it("流式刷新带动外层 Composer 重渲染 10 次时，稳定 props 下的 ChatPromptInput 不重复渲染", () => {
    const emptyList: never[] = [];
    function ComposerHost({ tick }: { tick: number }) {
      const inputRef = useRef<HTMLTextAreaElement>(null);
      const onInputChange = useCallback(() => {}, []);
      const onSendText = useCallback(() => {}, []);
      const onStop = useCallback(() => {}, []);
      const onSubmit = useCallback(() => {}, []);
      const onAddSkill = useCallback(() => {}, []);
      const prediction = useMemo(() => ({
        scope: "ws/c1",
        workspaceId: "ws",
        conversationId: "c1",
        enabled: false,
      }), []);
      const sendRule = useMemo(() => ({
        baseCanSend: true,
        modelOrRuntimeBlocked: false,
        allowSideCommand: true,
      }), []);
      const sendControlsProps = useMemo(() => ({
        running: true,
        sending: false,
        stopping: false,
        sendLabel: "发送",
        stopLabel: "停止",
        stopTitle: "停止执行",
        onStop,
      }), [onStop]);
      const promptProps = useMemo(() => ({
        catalogSelection: false,
        onSubmit,
        skills: emptyList,
        skillsDisabled: false,
        loading: false,
        failed: false,
        skillReferences: emptyList,
        onAddSkill,
        ariaLabel: "输入框",
        inputRef,
        placeholder: "输入内容",
        canClean: false,
        disabled: false,
      }), [onSubmit, onAddSkill]);
      return (
        <WorkspaceChatDraftComposer
          draftKey="ws:cloud::c1:agent_session"
          externalInput=""
          onInputChange={onInputChange}
          assistantScope="scope"
          composerDisabled={false}
          submittingMessage={false}
          onSendText={onSendText}
          defaultShortcuts="Enter 发送"
          prediction={prediction}
          sendRule={sendRule}
          promptProps={promptProps}
          sendControlsProps={sendControlsProps}
          afterToolbar={<span data-testid="stream-tick">{tick}</span>}
        />
      );
    }

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={client}><ComposerHost tick={0} /></QueryClientProvider>);
    expect(textareaRenderSpy).toHaveBeenCalled();
    textareaRenderSpy.mockClear();

    for (let tick = 1; tick <= 10; tick++) {
      view.rerender(<QueryClientProvider client={client}><ComposerHost tick={tick} /></QueryClientProvider>);
    }

    expect(screen.getByTestId("stream-tick").textContent).toBe("10");
    expect(textareaRenderSpy).not.toHaveBeenCalled();
  });
});
