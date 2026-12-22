import { describe, expect, it, vi } from "vitest";
import type { Capability, MarketplaceAsset } from "../lib/types";
import { agentCapabilityOptions, listAgentCapabilityCatalog } from "./agent-capability-data";
import { applyCapabilitiesToDraft, toManagedAgentCapabilities } from "../components/fusion-agents/managed-agent-step-define";
import type { AutopilotManagedAgent } from "../api/generated/models";
import { emptyFusionManagedRole, fusionManagedRoleIssue, readFusionManagedRole } from "./fusion-managed-role";
import { stringifyAgentDefinition } from "../lib/agent-definition-format";
import { listCapabilities, listMarketplaceAssets, listSkillDrafts } from "../lib/http-api";
vi.mock("../lib/http-api", () => ({ listCapabilities: vi.fn(), listMarketplaceAssets: vi.fn(), listSkillDrafts: vi.fn() }));
const digest = "a".repeat(64);
const assetID = "0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e";
function asset(kind: "skill" | "mcp", id = assetID): MarketplaceAsset {
  return { id, kind, name: "issues", displayName: "Issues", scope: "public", status: "active", authorUserId: "owner", latestVersion: "1.0.0", releases: [{ version: "1.0.0", digest, content: kind === "mcp" ? { mcpServers: { issues: { url: "https://mcp.example.com", headers: { Authorization: "Bearer {{artifact.TOKEN}}" } } } } : {} }] } as MarketplaceAsset;
}
function capability(scope: Capability["scope"]): Capability {
  return { id: `${scope}/issues`, kind: "skill", name: "issues", displayName: "Issues", scope, owner: "owner", releases: [{ version: "1.0.0", sha256: digest, manifest: { raw: "", apiVersion: "v1", kind: "skill", name: "issues", owner: "owner", version: "1.0.0" }, manifestSha256: digest, size: 1, publishedAt: "2026-01-01T00:00:00Z" }], tags: { latest: "1.0.0" }, tagRevision: 1 };
}

describe("Agent capability identity", () => {
  it("keeps exact Marketplace identities and personal parameter hints", () => {
    const options = agentCapabilityOptions([], [asset("mcp"), asset("mcp", "1b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e")]);
    expect(options[0].reference?.assetId).toBe(assetID);
    expect(options[0].personalParametersRequired).toBe(true);
    expect(options[0].key).not.toBe(options[1].key);
    const role = { ...emptyFusionManagedRole(), name: "reviewer", description: "Reviews changes", instructions: "Review", capabilityRefs: options.map(option => option.reference!) };
    expect(fusionManagedRoleIssue(stringifyAgentDefinition(role))).toBeUndefined();
    expect(readFusionManagedRole(role)?.capabilityRefs[0].assetId).toBe(assetID);
  });
  it("makes keyless official remote MCP assets selectable without credentials and rejects removed builtin_mcp", () => {
    const remotePreset: MarketplaceAsset = {
      ...asset("mcp"),
      builtin: true,
      releases: [{
        id: "release-platform",
        assetId: assetID,
        version: "1.0.0",
        scope: "public",
        digest,
        notes: "",
        publishedBy: "system",
        publishedAt: "2026-01-01T00:00:00Z",
        content: {
          description: "Context7 docs",
          mcpServers: {
            context7: {
              type: "remote_mcp",
              url: "https://mcp.context7.com/mcp",
              auth: { type: "none" },
              allowedTools: ["query-docs"],
            },
          },
        },
      }],
    };
    const [option] = agentCapabilityOptions([], [remotePreset]);
    expect(option.reference?.assetId).toBe(assetID);
    expect(option.personalParametersRequired).toBe(false);
    expect(option.builtin).toBe(true);
    expect(option.owner).toBe("builtin");

    const removedBuiltin: MarketplaceAsset = {
      ...remotePreset,
      releases: [{
        ...remotePreset.releases[0],
        content: { description: "Removed", mcpServers: { platform: { type: "builtin_mcp", url: "", auth: { type: "none" }, allowedTools: ["search"] } } },
      }],
    };
    expect(agentCapabilityOptions([], [removedBuiltin])[0].unavailableReason).toBe("unsupported");
  });
  it("rejects same-name Skill installation collisions", () => {
    const options = agentCapabilityOptions([], [asset("skill"), asset("skill", "1b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e")]);
    const role = { ...emptyFusionManagedRole(), name: "reviewer", description: "Reviews changes", instructions: "Review", capabilityRefs: options.map(option => option.reference!) };
    expect(fusionManagedRoleIssue(stringifyAgentDefinition(role))).toBeDefined();
  });
  it("disables legacy shadowed sources and draft-only assets without duplicating aliases", () => {
    const draft = { ...asset("mcp"), latestVersion: undefined, releases: [] };
    const alias = { ...asset("skill"), registryCapabilityId: "workspace_private:ws:skill:review" };
    const options = agentCapabilityOptions([capability("public"), capability("workspace_private")], [draft, alias]);
    expect(options).toHaveLength(3);
    expect(options.find(option => option.key === "public/issues")?.unavailableReason).toBe("shadowed");
    expect(options.find(option => option.key === "workspace_private/issues")?.reference?.assetId).toBeUndefined();
    expect(options.find(option => option.kind === "mcp")?.unavailableReason).toBe("draft");
    const wsAlias = { ...asset("skill", "2b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e"), name: "review", scope: "workspace" as const, registryCapabilityId: "workspace_private:ws:skill:review" };
    const wsCap = { ...capability("workspace_private"), id: "workspace_private:ws:skill:review", name: "review" };
    const mapped = agentCapabilityOptions([wsCap], [wsAlias]);
    expect(mapped[0].projectedAssetId).toBe("2b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e");
    expect(mapped[0].reference?.assetId).toBeUndefined();
    const draftAgent = { skills: [], mcpBindings: [] } as unknown as AutopilotManagedAgent;
    const saved = applyCapabilitiesToDraft(draftAgent, [mapped[0].reference!], mapped);
    expect(saved.skills).toEqual(["skill/2b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e@1.0.0"]);
    const roundtrip = toManagedAgentCapabilities({ ...draftAgent, skills: saved.skills }, mapped);
    expect(roundtrip[0].name).toBe("review");
    expect(roundtrip[0].version).toBe("1.0.0");
  });
  it("queries every scope and uses server authorization results", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([]);
    vi.mocked(listSkillDrafts).mockResolvedValue([]);
    vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
    await expect(listAgentCapabilityCatalog("current-ws")).resolves.toEqual([]);
    for (const scope of ["workspace", "public"]) for (const kind of ["skill", "mcp"]) expect(listMarketplaceAssets).toHaveBeenCalledWith({ scope, kind, workspaceId: "current-ws" });
  });
});
