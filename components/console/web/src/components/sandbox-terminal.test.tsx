// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { SandboxTerminal } from "./sandbox-terminal";

const terminalWrite = vi.fn((_data: unknown, done?: () => void) => done?.());
const terminalDispose = vi.fn();
const terminalOnData = vi.fn(() => ({ dispose: vi.fn() }));
const terminalFocus = vi.fn();
const terminalReset = vi.fn();
const proposeDimensions = vi.fn(() => ({ cols: 100, rows: 30 }));

vi.mock("@xterm/xterm", () => ({ Terminal: class { cols = 100; rows = 30; resize(cols: number, rows: number) { this.cols = cols; this.rows = rows; } loadAddon = vi.fn(); open = vi.fn(); focus = terminalFocus; onData = terminalOnData; write = terminalWrite; dispose = terminalDispose; reset = terminalReset; } }));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { proposeDimensions = proposeDimensions; } }));

class FakeWebSocket {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 3;
  static instances: FakeWebSocket[] = [];
  readonly sent: string[] = [];
  readyState = FakeWebSocket.CONNECTING;
  onopen: (() => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  onerror: (() => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;

  constructor(readonly url: string, readonly protocols: string | string[]) { FakeWebSocket.instances.push(this); }
  send(value: string) { this.sent.push(value); }
  close() { this.readyState = FakeWebSocket.CLOSED; }
  open() { this.readyState = FakeWebSocket.OPEN; this.onopen?.(); }
  message(value: unknown) { this.onmessage?.({ data: JSON.stringify(value) } as MessageEvent); }
  disconnect(code = 1006, reason = "") { this.readyState = FakeWebSocket.CLOSED; this.onclose?.({ code, reason } as CloseEvent); }
}

describe("SandboxTerminal", () => {
  beforeEach(() => {
    FakeWebSocket.instances = [];
    vi.clearAllMocks();
    proposeDimensions.mockReturnValue({ cols: 100, rows: 30 });
    vi.stubGlobal("WebSocket", FakeWebSocket);
  });
  afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

  it("uses the native subprotocol and exchanges output with sequence acknowledgements", async () => {
    render(<SandboxTerminal ariaLabel="任务终端" directWebSocketURL="https://terminal.example/sandboxes/w/t/terminal/ws" />);
    const socket = FakeWebSocket.instances[0];
    expect(socket.url).toBe("wss://terminal.example/sandboxes/w/t/terminal/ws");
    expect(socket.protocols).toBe("fusion.terminal.v1");
    socket.open();
    expect(terminalFocus).toHaveBeenCalled();
    expect(JSON.parse(socket.sent[0])).toEqual({ type: "hello", version: "1", lastSeq: 0, cols: 100, rows: 30 });
    socket.message({ type: "output", seq: 4, data: btoa("hello") });
    await waitFor(() => expect(terminalWrite).toHaveBeenCalled());
    expect(JSON.parse(socket.sent.at(-1)!)).toEqual({ type: "ack", seq: 4 });
  });

  it("exchanges a launch fragment without rendering it, then opens the returned path", async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ path: "/sandboxes/w/t/terminal/" }) });
    vi.stubGlobal("fetch", fetchMock);
    render(<SandboxTerminal ariaLabel="任务终端" launchURL="https://gateway.example/_auth#token=opaque&app=terminal" />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(fetchMock.mock.calls[0][0].toString()).toBe("https://gateway.example/_session");
    expect(FakeWebSocket.instances[0].url).toBe("wss://gateway.example/sandboxes/w/t/terminal/ws");
    expect(screen.queryByText(/opaque/)).toBeNull();
  });

  it("reports a broker error and disposes the terminal connection", async () => {
    const view = render(<SandboxTerminal ariaLabel="任务终端" directWebSocketURL="/api/terminal/ws" />);
    const socket = FakeWebSocket.instances[0];
    socket.open();
    socket.message({ type: "error", code: "lease_revoked", message: "租约已撤销" });
    expect((await screen.findByRole("alert")).textContent).toContain("请求失败，请稍后重试");
    view.unmount();
    expect(terminalDispose).toHaveBeenCalled();
    expect(socket.readyState).toBe(FakeWebSocket.CLOSED);
  });

  it("reconnects the same broker session and resumes after the last acknowledged sequence", async () => {
    vi.useFakeTimers();
    try {
      render(<SandboxTerminal ariaLabel="任务终端" directWebSocketURL="/api/terminal/ws" />);
      const first = FakeWebSocket.instances[0];
      first.open();
      first.message({ type: "output", seq: 7, data: btoa("before disconnect") });
      act(() => first.disconnect());
      expect(screen.getByText("正在重新连接终端…")).toBeTruthy();
      await vi.advanceTimersByTimeAsync(500);
      const second = FakeWebSocket.instances[1];
      second.open();
      expect(JSON.parse(second.sent[0])).toEqual({ type: "hello", version: "1", lastSeq: 7, cols: 100, rows: 30 });
    } finally {
      vi.useRealTimers();
    }
  });

  it("restarts a transient terminal only on explicit action and clears the old screen", async () => {
    vi.useFakeTimers();
    try {
      render(<SandboxTerminal ariaLabel="Claude Code" directWebSocketURL="/api/claude-code/ws" reconnect={false} />);
      const first = FakeWebSocket.instances[0];
      first.open();
      first.message({ type: "output", seq: 7, data: btoa("interactive prompt") });
      act(() => first.disconnect());
      await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
      expect(FakeWebSocket.instances).toHaveLength(1);
      fireEvent.click(screen.getByRole("button", { name: "重新连接" }));
      expect(terminalReset).toHaveBeenCalledOnce();
      const next = FakeWebSocket.instances[1];
      next.open();
      expect(JSON.parse(next.sent[0]).lastSeq).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("reconnects when the server closes normally without an exit frame", async () => {
    vi.useFakeTimers();
    try {
      render(<SandboxTerminal ariaLabel="任务终端" directWebSocketURL="/api/terminal/ws" />);
      const first = FakeWebSocket.instances[0];
      first.open();
      act(() => first.disconnect(1000, "gateway restarted"));
      expect(screen.getByText("正在重新连接终端…")).toBeTruthy();
      await vi.advanceTimersByTimeAsync(500);
      expect(FakeWebSocket.instances).toHaveLength(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("sends hello before a resize arriving as the reconnect transport opens", async () => {
    vi.useFakeTimers();
    let resize = () => {};
    vi.stubGlobal("ResizeObserver", class { constructor(callback: () => void) { resize = callback; } observe() {} disconnect() {} });
    try {
      render(<SandboxTerminal ariaLabel="任务终端" directWebSocketURL="/api/terminal/ws" />);
      const first = FakeWebSocket.instances[0];
      act(() => first.open());
      act(() => first.disconnect());
      await act(async () => { await vi.advanceTimersByTimeAsync(500); });
      const second = FakeWebSocket.instances[1];
      second.readyState = FakeWebSocket.OPEN;
      act(() => resize());
      act(() => second.open());
      expect(JSON.parse(second.sent[0]).type).toBe("hello");
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps handshake dimensions within the broker contract", () => {
    proposeDimensions.mockReturnValue({ cols: 1500, rows: 1 });
    render(<SandboxTerminal ariaLabel="任务终端" directWebSocketURL="/api/terminal/ws" />);
    const socket = FakeWebSocket.instances[0];
    act(() => socket.open());
    expect(JSON.parse(socket.sent[0])).toMatchObject({ type: "hello", cols: 1000, rows: 2 });
  });

  it("offers recovery without obscuring the previous terminal or resetting its sequence", async () => {
    render(<SandboxTerminal ariaLabel="任务终端" directWebSocketURL="/api/terminal/ws" />);
    const first = FakeWebSocket.instances[0];
    act(() => first.open());
    act(() => first.message({ type: "output", seq: 7, data: btoa("previous output") }));
    act(() => first.disconnect(1008, "invalid terminal hello"));
    expect(screen.getByRole("alert").className).not.toContain("inset-0");
    act(() => screen.getByRole("button", { name: "重新连接" }).click());
    const second = FakeWebSocket.instances[1];
    act(() => second.open());
    expect(JSON.parse(second.sent[0])).toMatchObject({ type: "hello", lastSeq: 7 });
    expect(terminalDispose).not.toHaveBeenCalled();
  });

  it("ends a stalled WebSocket connection with a retry action", async () => {
    vi.useFakeTimers();
    try {
      render(<SandboxTerminal ariaLabel="任务终端" directWebSocketURL="/api/terminal/ws" />);
      await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
      expect(screen.getByRole("alert").textContent).toContain("连接超时");
      expect(screen.getByRole("button", { name: "重新连接" })).toBeTruthy();
      expect(FakeWebSocket.instances[0].readyState).toBe(FakeWebSocket.CLOSED);
    } finally { vi.useRealTimers(); }
  });
});
