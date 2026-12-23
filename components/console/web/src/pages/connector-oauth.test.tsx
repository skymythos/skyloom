// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { ConnectorOAuthProvider, connectorOAuthReturnTo, useConnectorOAuth } from "./connector-oauth";

afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.useRealTimers(); });

function Consumer({ id, begin, returned }: { id: string; begin: () => Promise<{ url: string }>; returned: (id: string) => void }) {
  const oauth = useConnectorOAuth(() => returned(id), id);
  return <><button onClick={() => void oauth.start(begin)}>Authorize</button><span>{oauth.pending ? "pending" : "idle"}</span>{oauth.url && <a href={oauth.url}>Fallback</a>}{oauth.error != null && <span>Failed</span>}</>;
}

it("OAuth 窗口关闭后刷新原目标，切换详情不会改写回调范围", async () => {
  vi.useFakeTimers();
  const popup = { closed: false, focus: vi.fn(), close: vi.fn(), location: { href: "about:blank" } };
  vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
  const begin = vi.fn().mockResolvedValue({ url: "https://oauth.example/authorize" });
  const returned = vi.fn();
  const page = (id: string) => <ConnectorOAuthProvider><Consumer id={id} begin={begin} returned={returned} /></ConnectorOAuthProvider>;
  const view = render(page("a"));
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Authorize" })));
  expect(popup.location.href).toBe("https://oauth.example/authorize");
  view.rerender(page("b"));
  expect(screen.getByText("pending")).toBeTruthy();
  popup.closed = true;
  await act(async () => vi.advanceTimersByTime(500));
  expect(returned).toHaveBeenCalledExactlyOnceWith("a");
  expect(screen.getByText("idle")).toBeTruthy();
});

it("被拦截的窗口提供原目标授权链接，切换后不串显链接", async () => {
  vi.spyOn(window, "open").mockReturnValue(null);
  const begin = vi.fn().mockResolvedValue({ url: "https://oauth.example/a" });
  const returned = vi.fn();
  const page = (id: string) => <ConnectorOAuthProvider><Consumer id={id} begin={begin} returned={returned} /></ConnectorOAuthProvider>;
  const view = render(page("a"));
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Authorize" })));
  expect(screen.getByRole("link", { name: "Fallback" }).getAttribute("href")).toBe("https://oauth.example/a");
  view.rerender(page("b"));
  expect(screen.queryByRole("link")).toBeNull();
  expect(returned).not.toHaveBeenCalled();
});

it("发起失败关闭空窗口并保留针对原连接器的错误", async () => {
  const popup = { closed: false, focus: vi.fn(), close: vi.fn(), location: { href: "about:blank" } };
  vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
  const returned = vi.fn();
  const begin = vi.fn().mockRejectedValue(new Error("upstream unavailable"));
  render(<ConnectorOAuthProvider><Consumer id="a" begin={begin} returned={returned} /></ConnectorOAuthProvider>);
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Authorize" })));
  expect(popup.close).toHaveBeenCalledOnce();
  expect(screen.getByText("Failed")).toBeTruthy();
  expect(returned).not.toHaveBeenCalled();
});

it("回跳地址仅包含工作区与绑定标识，没有凭据", () => {
  const path = connectorOAuthReturnTo("workspace a", "mcp:asset-1", { version: "1.0.0", environment: "staging" });
  const url = new URL(path, "https://console.example");
  expect(url.pathname).toBe("/w/workspace%20a/connectors");
  expect(Object.fromEntries(url.searchParams)).toEqual({ connector: "mcp:asset-1", version: "1.0.0", environment: "staging", authorizationReturn: "1" });
});
