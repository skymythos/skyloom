import { describe, expect, it } from "vitest";
import { canDeleteWorkspaceResource, canDeleteCapability, canManageAutomationEnvironment, canMaintainCapability, canManageWorkspaceResource, canMaintainWorkspaceResource, isPlatformAdmin } from "./access";
import { canDeleteAgentAsset, canMaintainAgentAsset } from "../pages/agent-asset-permissions";
import { canDeleteMCPAsset, canMaintainMCPAsset } from "../pages/mcp-asset-actions";
import { canManageWorkspaceSettings } from "./workspace-settings-api";
import type { AuthIdentity, MarketplaceAsset } from "./types";

const identity = (overrides: Partial<AuthIdentity> = {}): AuthIdentity => ({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "source", role: "workspace_member" }], ...overrides });
const asset = (overrides: Partial<MarketplaceAsset> = {}): MarketplaceAsset => ({ id: "asset", kind: "agent", name: "shared", displayName: "Shared", scope: "public", status: "active", authorUserId: "someone-else", maintainerUserIds: [], maintenanceWorkspaceId: "source", releases: [], revision: 1, tagRevision: 0, createdAt: "", updatedAt: "", ...overrides });

describe("Workspace resource authorization", () => {
  it.each([
    ["workspace_admin", true, true, true],
    ["workspace_member", false, true, true],
    ["workspace_viewer", false, false, false],
  ] as const)("%s can edit workspace resources while deletion stays author-scoped", (role, others, own, creation) => {
    const actor = identity({ workspaceMemberships: [{ workspaceId: "source", role }] });
    expect(canManageWorkspaceResource(actor, "source")).toBe(creation);
    expect(canMaintainWorkspaceResource(actor, "source", "someone-else")).toBe(creation);
    expect(canMaintainWorkspaceResource(actor, "source", actor.userId)).toBe(own);
    expect(canMaintainCapability(actor, { workspaceId: "source", ownerUserId: "someone-else" })).toBe(creation);
    expect(canMaintainCapability(actor, { workspaceId: "source", ownerUserId: actor.userId })).toBe(own);
    expect(canMaintainAgentAsset(actor, asset())).toBe(creation);
    expect(canMaintainAgentAsset(actor, asset({ authorUserId: actor.userId }))).toBe(own);
    expect(canMaintainMCPAsset({ ...asset(), kind: "mcp" }, actor)).toBe(creation);
    expect(canMaintainMCPAsset({ ...asset({ kind: "mcp", authorUserId: actor.userId }) }, actor)).toBe(own);
    expect(canDeleteWorkspaceResource(actor, "source", "someone-else")).toBe(others);
    expect(canDeleteWorkspaceResource(actor, "source", actor.userId)).toBe(own);
    expect(canDeleteCapability(actor, { workspaceId: "source", ownerUserId: "someone-else" })).toBe(others);
    expect(canDeleteAgentAsset(actor, asset())).toBe(others);
    expect(canDeleteMCPAsset({ ...asset(), kind: "mcp" }, actor)).toBe(others);
    expect(canManageAutomationEnvironment(actor, "source")).toBe(creation);
    expect(canManageAutomationEnvironment(actor, "other", { scope: "workspace", workspaceId: "source" })).toBe(creation);
    expect(canManageAutomationEnvironment(actor, "source", { scope: "platform" })).toBe(false);
    expect(canManageWorkspaceSettings(actor, "source")).toBe(role === "workspace_admin");
  });

  it("platform admins maintain any resource while operations keep the existing boundary", () => {
    const current = identity({ workspaceMemberships: [{ workspaceId: "other", role: "workspace_admin" }] });
    const admin = identity({ ...current, platformRole: "admin", isAdmin: true, isSystemAdmin: true });
    const operations = identity({ ...current, platformRole: "operations", isAdmin: true, isSystemAdmin: true });
    expect(isPlatformAdmin(admin)).toBe(true);
    expect(canManageWorkspaceResource(admin, "source")).toBe(true);
    expect(canMaintainWorkspaceResource(admin, "source", "someone-else")).toBe(true);
    expect(canDeleteWorkspaceResource(admin, "source", undefined)).toBe(true);
    expect(canDeleteWorkspaceResource(operations, "source", "someone-else")).toBe(false);
    expect(canMaintainCapability(admin, { workspaceId: "source", ownerUserId: "someone-else" })).toBe(true);
    expect(canMaintainAgentAsset(admin, asset())).toBe(true);
    expect(canMaintainMCPAsset({ ...asset(), kind: "mcp" }, admin)).toBe(true);
    expect(isPlatformAdmin(operations)).toBe(false);
    expect(canMaintainCapability(operations, { workspaceId: "source", ownerUserId: "someone-else" })).toBe(false);
  });

  it("public visibility and authorship do not grant cross-workspace maintenance to a plain member", () => {
    const current = identity({ userId: "someone-else", workspaceMemberships: [{ workspaceId: "other", role: "workspace_admin" }] });
    expect(canMaintainWorkspaceResource(current, "source", "someone-else")).toBe(false);
    expect(canDeleteWorkspaceResource(current, "source", "someone-else")).toBe(false);
    expect(canMaintainCapability(current, { workspaceId: "source", ownerUserId: current.userId })).toBe(false);
    expect(canMaintainAgentAsset(current, asset())).toBe(false);
    expect(canMaintainMCPAsset({ ...asset(), kind: "mcp" }, current)).toBe(false);
  });

  it.each(["admin", "operations", "member"] as const)("platform environment maintenance follows platform role %s", platformRole => {
    const current = identity({ platformRole, isAdmin: true, workspaceMemberships: [] });
    expect(canManageAutomationEnvironment(current, "source", { scope: "platform" })).toBe(platformRole !== "member");
    // 工作区环境仍需工作区成员身份，平台角色不旁路。
    expect(canManageAutomationEnvironment(current, "source", { scope: "workspace", workspaceId: "source" })).toBe(false);
    expect(canManageAutomationEnvironment(current, "source")).toBe(false);
  });

  it("does not turn missing identity, workspace or author into member access", () => {
    const current = identity();
    expect(canManageWorkspaceResource(undefined, "source")).toBe(false);
    expect(canManageWorkspaceResource(current, undefined)).toBe(false);
    expect(canMaintainWorkspaceResource(current, "source", undefined)).toBe(true);
    expect(canDeleteWorkspaceResource(current, "source", undefined)).toBe(false);
    expect(canDeleteWorkspaceResource(undefined, "source", "member")).toBe(false);
    expect(canDeleteWorkspaceResource(current, undefined, "member")).toBe(false);
    expect(canMaintainCapability(undefined, {})).toBe(false);
    expect(canMaintainCapability(current, {})).toBe(false);
    expect(canMaintainCapability({ ...current, platformRole: "admin" }, {})).toBe(true);
    expect(canMaintainCapability({ ...current, platformRole: "operations", isAdmin: true }, {})).toBe(false);
  });

  it.each(["agent", "mcp"] as const)("keeps builtin and inactive %s assets immutable", kind => {
    const primary = identity();
    const maintain = (value: MarketplaceAsset) => kind === "agent" ? canMaintainAgentAsset(primary, value) : canMaintainMCPAsset(value, primary);
    const own = { ...asset({ kind, authorUserId: primary.userId }) };
    expect(maintain({ ...own, builtin: true })).toBe(false);
    expect(maintain({ ...own, status: "unpublished" })).toBe(false);
    expect(maintain({ ...own, maintenanceWorkspaceId: undefined, originWorkspaceId: "source" })).toBe(true);
  });
});
