// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it } from "vitest";
import { AUTH_ME_QUERY_KEY } from "../lib/auth-api";
import type { AuthIdentity } from "../lib/types";
import { ActionGuard, RequirePermission } from "./permission-guard";
import { Button } from "./ui/button";

function renderWithIdentity(identity: AuthIdentity, node: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(AUTH_ME_QUERY_KEY, identity);
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>{node}</MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("Permission guards", () => {
  afterEach(cleanup);

  it("hides module create buttons when permission is missing", () => {
    const viewer: AuthIdentity = {
      userId: "u-v",
      displayName: "Viewer",
      isAdmin: false,
      platformRole: "member",
      workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_viewer" }],
    };
    renderWithIdentity(
      viewer,
      <ActionGuard mode="hide" permission="agent.employee:write" workspaceId="ws-1">
        <Button>New employee</Button>
      </ActionGuard>,
    );
    expect(screen.queryByRole("button", { name: "New employee" })).toBeNull();
  });

  it("disables row actions with an accessible focusable host when restricted", () => {
    const member: AuthIdentity = {
      userId: "u-m",
      displayName: "Member",
      isAdmin: false,
      platformRole: "member",
      workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_member" }],
    };
    renderWithIdentity(
      member,
      <ActionGuard mode="disable" allowed={false} reason="Only owner can delete" workspaceId="ws-1">
        <Button onClick={() => { throw new Error("must not fire"); }}>Delete</Button>
      </ActionGuard>,
    );
    const button = screen.getByRole("button", { name: "Delete" });
    expect(button.hasAttribute("disabled")).toBe(true);
    const host = button.closest("[aria-disabled='true']");
    expect(host?.getAttribute("tabindex")).toBe("0");
    expect(host?.getAttribute("aria-label")).toBe("Only owner can delete");
  });

  it("renders 403 denied state for RequirePermission", () => {
    const viewer: AuthIdentity = {
      userId: "u-v",
      displayName: "Viewer",
      isAdmin: false,
      platformRole: "member",
      workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_viewer" }],
    };
    renderWithIdentity(
      viewer,
      <RequirePermission permission="platform.roles:read" scope="platform">
        <div>Secret panel</div>
      </RequirePermission>,
    );
    expect(screen.queryByText("Secret panel")).toBeNull();
    expect(screen.getByText("无访问权限")).toBeTruthy();
  });
});
