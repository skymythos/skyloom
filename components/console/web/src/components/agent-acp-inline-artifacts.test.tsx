// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { AgentACPTimeline } from "./agent-acp-timeline";
import type { ChatConversationEvent } from "../lib/types";

afterEach(cleanup);
it("工具事件候选不会进入回复，过程原始输出仍可查看", () => {
  const event: ChatConversationEvent = { cursor: 1, sequence: 1, turnId: "turn", type: "agent.acp", occurredAt: "", data: { kind: "tool", toolId: "call", title: "展示工具", status: "completed", data: { content: "原始输出", uiArtifact: { schemaVersion: "fusion.ui/1" } } } };
  const view = render(<AgentACPTimeline events={[event]} turns={[]} turnId="turn" presentation="reply" onPermission={() => undefined} />);
  expect(screen.queryByTestId("generative-ui-artifact")).toBeNull();
  expect(screen.queryByTestId("generative-ui-fallback")).toBeNull();
  view.rerender(<AgentACPTimeline events={[event]} turns={[]} turnId="turn" presentation="process" onPermission={() => undefined} />);
  expect(screen.getByRole("button", { name: /展示工具/ })).toBeTruthy();
  expect(screen.queryByTestId("generative-ui-artifact")).toBeNull();
});
