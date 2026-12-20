// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { AgentACPTimeline } from "./agent-acp-timeline";
import type { ChatConversationEvent } from "../lib/types";

afterEach(cleanup);
it("工具过程可展开预览，但不解析或展示工具事件里的 UI", () => {
  const event: ChatConversationEvent = { cursor: 1, sequence: 1, turnId: "turn", type: "agent.acp", occurredAt: "", data: { kind: "tool", toolId: "call", title: "工具", status: "completed", data: { content: "原始工具输出", uiArtifact: { schemaVersion: "fusion.ui/1" } } } };
  render(<AgentACPTimeline events={[event, event]} turns={[]} onPermission={() => undefined} />);
  fireEvent.click(screen.getByRole("button", { name: /工具/ }));
  expect(screen.getByText("原始工具输出")).toBeTruthy();
  expect(screen.queryByTestId("generative-ui-artifact")).toBeNull();
  expect(screen.queryByTestId("generative-ui-fallback")).toBeNull();
});
