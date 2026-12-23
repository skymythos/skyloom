import { describe, expect, it } from "vitest";
import {
  canDeleteByOwnership,
  hasPlatformPermission,
  hasWorkspacePermission,
  resolvePlatformPermissionSet,
  resolveWorkspacePermissionSet,
} from "./permissions";
import type { AuthIdentity } from "./types";

describe("RBAC permissions resolver", () => {
  it("uses server-supplied permission arrays verbatim including empty arrays", () => {
    const custom: AuthIdentity = {
      userId: "u-custom",
      displayName: "Custom",
      isAdmin: false,
      platformRole: "member",
      platformPermissions: [],
      globalWorkspacePermissions: [],
      workspaceMemberships: [
        {
          workspaceId: "ws-1",
          role: "workspace_member",
          permissions: ["knowledge.sync:read", "workspace.billing_cost:read"],
        },
      ],
    };

    expect(resolvePlatformPermissionSet(custom).size).toBe(0);
    expect(hasWorkspacePermission(custom, "ws-1", "knowledge.sync:read")).toBe(true);
    expect(hasWorkspacePermission(custom, "ws-1", "workspace.billing_cost:read")).toBe(true);
    expect(hasWorkspacePermission(custom, "ws-1", "agent.employee:write")).toBe(false);
  });

  it("falls back to static role mapping when permission arrays are omitted in legacy fixtures", () => {
    const viewer: AuthIdentity = {
      userId: "u-viewer",
      displayName: "Viewer",
      isAdmin: false,
      platformRole: "member",
      workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_viewer" }],
    };
    expect(hasWorkspacePermission(viewer, "ws-1", "agent.employee:read")).toBe(true);
    expect(hasWorkspacePermission(viewer, "ws-1", "agent.employee:write")).toBe(false);
    expect(hasPlatformPermission(viewer, "platform.roles:read")).toBe(false);
  });

  it("enforces own vs any deletion reasons and blocks suspended users", () => {
    const member: AuthIdentity = {
      userId: "u-1",
      displayName: "Member",
      isAdmin: false,
      platformRole: "member",
      workspaceMemberships: [{ workspaceId: "ws-1", role: "workspace_member" }],
    };
    expect(canDeleteByOwnership(member, "ws-1", "agent.employee:delete_any", "agent.employee:delete_own", "u-1").allowed).toBe(true);
    expect(canDeleteByOwnership(member, "ws-1", "agent.employee:delete_any", "agent.employee:delete_own", "u-2")).toEqual({
      allowed: false,
      reasonKey: "rbac.denied.deleteOwnOnly",
    });

    const suspended: AuthIdentity = { ...member, status: "suspended" };
    expect(resolveWorkspacePermissionSet(suspended, "ws-1").size).toBe(0);
  });
});
