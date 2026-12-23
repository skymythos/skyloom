// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { DevelopmentEnvironment } from "../lib/types";
import { NativeTerminalDrawer } from "./native-terminal-drawer";
vi.mock("./sandbox-terminal", () => ({ SandboxTerminal: ({ directWebSocketURL }: { directWebSocketURL: string }) => <div data-testid="terminal" data-url={directWebSocketURL} /> }));
afterEach(cleanup);
const environment = { id: "env/1", ownerId: "u1", ready: true, generation: 2, managedServices: [{ id: "terminal", health: { state: "healthy" } }] } as DevelopmentEnvironment;
it("仅在本人就绪 Sandbox 打开专用 Claude Code PTY", async () => {
  const { rerender } = render(<NativeTerminalDrawer provider="claude" workspaceId="w1" ownerId="u1" environment={environment} ready onClose={() => {}} />);
  expect((await screen.findByTestId("terminal")).getAttribute("data-url")).toBe("/api/v1/workspaces/w1/development-environments/env%2F1/terminal/claude-code/ws");
  rerender(<NativeTerminalDrawer provider="claude" workspaceId="w1" ownerId="other" environment={environment} ready onClose={() => {}} />);
  expect(screen.queryByTestId("terminal")).toBeNull();
  rerender(<NativeTerminalDrawer provider="claude" workspaceId="w1" ownerId="u1" environment={{ ...environment, managedServices: [] }} ready onClose={() => {}} />);
  expect(screen.queryByTestId("terminal")).toBeNull();
});

it("Codex 使用独立 PTY 且仅允许本人就绪环境", async () => {
  const { rerender } = render(<NativeTerminalDrawer provider="codex" workspaceId="w1" ownerId="u1" environment={environment} ready onClose={() => {}} />);
  expect((await screen.findByTestId("terminal")).getAttribute("data-url")).toBe("/api/v1/workspaces/w1/development-environments/env%2F1/terminal/codex/ws");
  rerender(<NativeTerminalDrawer provider="codex" workspaceId="w1" ownerId="other" environment={environment} ready onClose={() => {}} />);
  expect(screen.queryByTestId("terminal")).toBeNull();
  rerender(<NativeTerminalDrawer provider="codex" workspaceId="w1" ownerId="u1" environment={environment} ready={false} onClose={() => {}} />);
  expect(screen.queryByTestId("terminal")).toBeNull();
});

it("Qwen Code 使用独立 PTY 且仅允许本人就绪环境", async () => {
  const { rerender } = render(<NativeTerminalDrawer provider="qwen" workspaceId="w1" ownerId="u1" environment={environment} ready onClose={() => {}} />);
  expect((await screen.findByTestId("terminal")).getAttribute("data-url")).toBe("/api/v1/workspaces/w1/development-environments/env%2F1/terminal/qwen-code/ws");
  rerender(<NativeTerminalDrawer provider="qwen" workspaceId="w1" ownerId="other" environment={environment} ready onClose={() => {}} />);
  expect(screen.queryByTestId("terminal")).toBeNull();
  rerender(<NativeTerminalDrawer provider="qwen" workspaceId="w1" ownerId="u1" environment={environment} ready={false} onClose={() => {}} />);
  expect(screen.queryByTestId("terminal")).toBeNull();
});

it("Antigravity 使用独立隔离 PTY 且仅允许本人就绪环境", async () => {
  const { rerender } = render(<NativeTerminalDrawer provider="agy" workspaceId="w1" ownerId="u1" environment={environment} ready onClose={() => {}} />);
  expect((await screen.findByTestId("terminal")).getAttribute("data-url")).toBe("/api/v1/workspaces/w1/development-environments/env%2F1/terminal/agy/ws");
  rerender(<NativeTerminalDrawer provider="agy" workspaceId="w1" ownerId="other" environment={environment} ready onClose={() => {}} />);
  expect(screen.queryByTestId("terminal")).toBeNull();
  rerender(<NativeTerminalDrawer provider="agy" workspaceId="w1" ownerId="u1" environment={environment} ready={false} onClose={() => {}} />);
  expect(screen.queryByTestId("terminal")).toBeNull();
});
