// @vitest-environment jsdom

import type { ReactNode } from "react";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ConsolePreferencesProvider } from "../console-preferences";
import { RunDeliverDestination } from "./run-im-delivery-status";

const renderUi = (ui: ReactNode) => render(<ConsolePreferencesProvider>{ui}</ConsolePreferencesProvider>);

afterEach(() => cleanup());

describe("RunDeliverDestination", () => {
  it("renders all display statuses with semantic labels", () => {
    const cases = [
      { status: "pending" as const, label: "待发" },
      { status: "sent" as const, label: "已发送" },
      { status: "failed" as const, label: "发送失败" },
      { status: "skipped" as const, label: "已跳过" },
    ];
    for (const c of cases) {
      const { unmount } = renderUi(<RunDeliverDestination groupName="group" view={{ status: c.status, attempts: 0 }} />);
      expect(screen.getByRole("status", { name: c.label })).toBeTruthy();
      unmount();
    }
  });

  it("keeps group id and status on one line for sent", () => {
    renderUi(<RunDeliverDestination groupName="oc_b5_verify" view={{ status: "sent", attempts: 1 }} />);
    const row = screen.getByText("去向").parentElement!;
    const line = within(row).getByText("oc_b5_verify").parentElement!;
    expect(line?.textContent).toMatch(/oc_b5_verify.*已发送/);
    expect(screen.queryByText("消息未送达")).toBeNull();
  });

  it("shows readable failure headline and muted technical error below the row", () => {
    const raw = `delivery failed: upstream returned HTTP 503 Service Unavailable after 3 retries; detail=${"x".repeat(80)}`;
    renderUi(<RunDeliverDestination groupName="oc_b5_verify" view={{ status: "failed", lastError: raw }} />);
    const row = screen.getByText("去向").parentElement!;
    const topLine = within(row).getByText("oc_b5_verify").parentElement!;
    expect(topLine?.textContent).toMatch(/oc_b5_verify.*发送失败/);
    expect(screen.getByText("消息未送达，可稍后重试")).toBeTruthy();
    const technical = screen.getByText(/delivery failed: upstream/);
    expect(technical.className).toMatch(/text-muted-foreground/);
    expect(technical.textContent).toMatch(/…$/);
    expect(technical.getAttribute("title")).toBe(raw);
  });

  it("shows retry details while delivery is pending", () => {
    const { rerender } = renderUi(<RunDeliverDestination groupName="group" view={{ status: "pending", lastError: "network unavailable" }} />);
    expect(screen.getByText(/network unavailable/)).toBeTruthy();
    rerender(<ConsolePreferencesProvider><RunDeliverDestination groupName="group" view={{ status: "pending", attempts: 2 }} /></ConsolePreferencesProvider>);
    expect(screen.getByText(/2/)).toBeTruthy();
  });

  it("maps an invalid deliver target to a friendly headline", () => {
    const raw = "deliverTo is not an enabled group binding of the workspace";
    renderUi(<RunDeliverDestination groupName="oc_gone" view={{ status: "failed", lastError: raw }} />);
    expect(screen.getByText("去向已失效，无法投递")).toBeTruthy();
    expect(screen.getByText(raw)).toBeTruthy();
  });
});
