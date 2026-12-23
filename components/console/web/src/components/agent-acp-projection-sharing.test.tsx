// @vitest-environment jsdom
import { useMemo } from "react";
import { afterEach, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { AgentACPReply } from "./agent-execution-detail";
import { projectACPTimeline, type ACPQuestionAnchor } from "./agent-acp-timeline";
import { ChatExecutionWorkspace } from "./chat-execution-details";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import { useI18n } from "./use-i18n";
import type { ChatConversationEvent, ChatConversationTurn } from "../lib/types";

afterEach(() => { cleanup(); window.localStorage.clear(); });

function measuredEvents() {
  let reads = 0;
  const events = Array.from({ length: 20 }, (_, index) => ({
    cursor: index + 1, sequence: index + 1, turnId: `turn-${index}`, type: "agent.acp", occurredAt: "2026-01-01T00:00:00Z",
    data: { get kind() { reads++; return "failed"; }, errorCode: "timeout" },
  })) as ChatConversationEvent[];
  return { events, reads: () => reads, reset: () => { reads = 0; } };
}
const turns = Array.from({ length: 20 }, (_, index) => ({ id: `turn-${index}`, status: "failed" })) as ChatConversationTurn[];

function Shared({ events, questions }: { events: ChatConversationEvent[]; questions: ACPQuestionAnchor[] }) {
  const { t } = useI18n();
  const { setLanguage } = useConsolePreferences();
  const projectionByTurn = useMemo(() => new Map(projectACPTimeline(events, questions, t).map(item => [item.turnId, item])), [events, questions, t]);
  return <ChatExecutionWorkspace scopeKey="shared">
    <button onClick={() => setLanguage("en")}>English</button>
    {turns.map(turn => <AgentACPReply key={turn.id} title={turn.id} sourceKey="shared" events={events} turns={turns} turnId={turn.id} projectionByTurn={projectionByTurn} questions={questions} renderQuestion={id => <button>{id}</button>} onPermission={() => {}} />)}
  </ChatExecutionWorkspace>;
}

it("20个真实过程行与详情复用一次投影，问题和语言变化仍重新投影一次", async () => {
  const input = measuredEvents();
  projectACPTimeline(input.events);
  const once = input.reads(); input.reset();
  const renderShared = (questions: ACPQuestionAnchor[]) => <ConsolePreferencesProvider><Shared events={input.events} questions={questions} /></ConsolePreferencesProvider>;
  const view = render(renderShared([]));
  expect(input.reads()).toBe(once);
  expect(screen.getAllByRole("alert")).toHaveLength(20);
  input.reset();
  view.rerender(renderShared([{ id: "new-question", turnId: "turn-0", createdAt: "2026-01-01T00:00:00Z" }]));
  expect(screen.getByText("new-question")).toBeTruthy();
  expect(input.reads()).toBe(once);
  input.reset();
  fireEvent.click(screen.getByRole("button", { name: "English" }));
  await screen.findAllByText("This turn timed out. Try again.");
  expect(input.reads()).toBe(once);
});

it("独立Reply只投影一次，空的权威共享投影不回退读取历史", () => {
  const input = measuredEvents();
  projectACPTimeline(input.events);
  const once = input.reads(); input.reset();
  const view = render(<AgentACPReply title="standalone" sourceKey="standalone" events={input.events} turns={turns} turnId="turn-0" onPermission={() => {}} />);
  expect(input.reads()).toBe(once);
  input.reset();
  view.rerender(<AgentACPReply title="standalone" sourceKey="standalone" events={input.events} turns={turns} turnId="turn-0" projectionByTurn={new Map()} onPermission={() => {}} />);
  expect(input.reads()).toBe(0);
  expect(screen.queryByRole("alert")).toBeNull();
});
