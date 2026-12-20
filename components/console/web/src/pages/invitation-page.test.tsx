// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { InvitationPage } from "./invitation-page";
import * as accessAPI from "../lib/workspace-access";

vi.mock("../lib/workspace-access", async () => {
  const actual = await vi.importActual<typeof import("../lib/workspace-access")>("../lib/workspace-access");
  return { ...actual, previewWorkspaceInvitation: vi.fn(), acceptWorkspaceInvitation: vi.fn() };
});

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe("InvitationPage", () => {
  it("accepts an invitation and enters the workspace", async () => {
    vi.mocked(accessAPI.previewWorkspaceInvitation).mockResolvedValue({ workspaceId: "platform-engineering", email: "new@example.com", role: "workspace_member", expiresAt: "2026-08-20T00:00:00Z" });
    vi.mocked(accessAPI.acceptWorkspaceInvitation).mockResolvedValue({ workspaceId: "platform-engineering" });
    const user = userEvent.setup();
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/invite/token-1"]}><Routes><Route path="/invite/:token" element={<InvitationPage />} /><Route path="/w/:workspaceId/tasks" element={<div>Task workspace</div>} /></Routes></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText(/new@example.com/)).toBeTruthy();
    expect(screen.getByText("工作区邀请")).toBeTruthy();
    await user.type(screen.getByLabelText("显示名称"), "New Member");
    await user.type(screen.getByLabelText("密码"), "member password 123");
    await user.click(screen.getByRole("button", { name: "接受邀请并登录" }));
    await waitFor(() => expect(accessAPI.acceptWorkspaceInvitation).toHaveBeenCalledWith("token-1", "New Member", "member password 123"));
    expect(await screen.findByText("Task workspace")).toBeTruthy();
  });
});
