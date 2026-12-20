import { afterEach, describe, expect, it, vi } from "vitest";
import { getMarketplaceAsset } from "../http-api";
import { listArtifactEnvironmentTemplateReleases } from "../environment-config-api";
import type { MarketplaceAsset } from "../types";
import { HUB_ASSET } from "./test/hub-fixture";
import { resolveCapabilities } from "./http-marketplace";

vi.mock("../http-api", () => ({ getMarketplaceAsset: vi.fn() }));
vi.mock("../environment-config-api", () => ({ listArtifactEnvironmentTemplateReleases: vi.fn() }));
afterEach(() => vi.resetAllMocks());

const ref = "mcp/22222222-2222-4222-8222-222222222222@1.0.0";
function asset(kind = "mcp", patch: Partial<MarketplaceAsset> = {}) {
  vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...HUB_ASSET, kind: kind as "mcp", id: "22222222-2222-4222-8222-222222222222", displayName: "GitHub MCP", ...patch });
}

describe("resolveCapabilities", () => {
  it("reads only the selected release and its published requirements", async () => {
    asset();
    vi.mocked(listArtifactEnvironmentTemplateReleases).mockResolvedValue([
      { version: "1.0.1", platformKeys: ["NEW_TOKEN"], ownKeys: [] },
      { version: "1.0.0", platformKeys: ["GITHUB_TOKEN"], ownKeys: ["URL"] },
    ] as never);
    expect(await resolveCapabilities("ws", [ref, ref])).toEqual([{ id: ref, ref, kind: "mcp", version: "1.0.0", name: "GitHub MCP", workspaceId: "ws", template: { platformKeys: ["GITHUB_TOKEN"], ownKeys: ["URL"] } }]);
    expect(getMarketplaceAsset).toHaveBeenCalledTimes(1);
    expect(listArtifactEnvironmentTemplateReleases).toHaveBeenCalledWith({ artifactKind: "mcp", artifactId: "22222222-2222-4222-8222-222222222222", artifactVersion: "1.0.0", workspaceId: "ws" });
  });

  it("treats null key arrays from published templates as empty lists", async () => {
    asset();
    vi.mocked(listArtifactEnvironmentTemplateReleases).mockResolvedValue([{ version: "1.0.0", platformKeys: null, ownKeys: null }] as never);
    expect((await resolveCapabilities("ws", [ref]))[0].template).toEqual({ platformKeys: [], ownKeys: [] });
  });

  it("resolves saved snapshots and flags plaintext MCP credentials in the consumer workspace", async () => {
    const version = "0.0.0-saved.abc";
    const savedRef = ref.replace("1.0.0", version);
    asset("mcp", { scope: "public", maintenanceWorkspaceId: "source", latestVersion: version, releases: [{ ...HUB_ASSET.releases[0], version, content: { mcpServers: { remote: { url: "http://mcp.example.test", headers: { Authorization: "Bearer secret" } } } } }] });
    vi.mocked(listArtifactEnvironmentTemplateReleases).mockResolvedValue([{ version, platformKeys: [], ownKeys: ["URL"] }] as never);
    expect((await resolveCapabilities("consumer", [savedRef]))[0]).toMatchObject({ ref: savedRef, version, workspaceId: "consumer", plaintextCredential: true, template: { ownKeys: ["URL"] } });
    expect(listArtifactEnvironmentTemplateReleases).toHaveBeenCalledWith({ artifactKind: "mcp", artifactId: "22222222-2222-4222-8222-222222222222", artifactVersion: version, workspaceId: "consumer" });
  });

  it("does not request a template for CLI packages or unused capabilities", async () => {
    asset("cli");
    await resolveCapabilities("ws", [ref.replace("mcp/", "cli/")]);
    expect(listArtifactEnvironmentTemplateReleases).not.toHaveBeenCalled();
    expect(await resolveCapabilities("ws", [])).toEqual([]);
  });

  it("rejects deleted resources and mismatched capability kinds", async () => {
    asset("mcp", { status: "unpublished" });
    await expect(resolveCapabilities("ws", [ref])).rejects.toThrow("unavailable");
    asset("skill");
    await expect(resolveCapabilities("ws", [ref])).rejects.toThrow("unavailable");
    expect(listArtifactEnvironmentTemplateReleases).not.toHaveBeenCalled();
  });

  it("propagates lookup and template failures instead of reporting ready", async () => {
    await expect(resolveCapabilities("ws", ["bad"])).rejects.toThrow("Invalid capability");
    asset();
    await expect(resolveCapabilities("ws", [ref.replace("1.0.0", "9.0.0")])).rejects.toThrow("unavailable");
    vi.mocked(listArtifactEnvironmentTemplateReleases).mockRejectedValue(new Error("offline"));
    await expect(resolveCapabilities("ws", [ref])).rejects.toThrow("offline");
    vi.mocked(getMarketplaceAsset).mockRejectedValue(new Error("forbidden"));
    await expect(resolveCapabilities("ws", [ref])).rejects.toThrow("forbidden");
  });
});
