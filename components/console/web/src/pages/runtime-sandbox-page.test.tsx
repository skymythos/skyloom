// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import * as rpc from "../lib/http-api";
import { RuntimeSandboxPage } from "./runtime-sandbox-page";

vi.mock("../lib/http-api", () => ({ createSandboxAccess: vi.fn() }));
vi.mock("../components/sandbox-terminal", () => ({ SandboxTerminal: ({ ariaLabel, launchURL }: { ariaLabel: string; launchURL?: string }) => <div aria-label={ariaLabel} data-launch-url={launchURL} /> }));

describe("RuntimeSandboxPage", () => {
  beforeEach(() => vi.mocked(rpc.createSandboxAccess).mockResolvedValue({ url: "https://sandbox.example/_auth#token=opaque&app=terminal", expiresAt: "2026-08-14T12:00:00Z" }));

  it("passes only the generic Runtime terminal launch URL to the native terminal without rendering its token", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-1/runtimes/task-1/terminal"]}><Routes><Route path="/w/:workspaceId/runtimes/:taskId/terminal" element={<RuntimeSandboxPage />} /></Routes></MemoryRouter></QueryClientProvider>);
    const terminal = await screen.findByLabelText("终端 task-1");
    expect(terminal.getAttribute("data-launch-url")).toBe("https://sandbox.example/_auth#token=opaque&app=terminal");
    expect(screen.queryByText(/opaque/)).toBeNull();
    expect(rpc.createSandboxAccess).toHaveBeenCalledWith("workspace-1", "task-1", "terminal");
  });
});
