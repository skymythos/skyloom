import { vi } from "vitest";
import type { MarketplaceAsset, ModelProtocol } from "../../types";
import { HUB_ASSET } from "./hub-fixture";

export function marketplace(options: { owned?: boolean; failSave?: boolean; asset?: MarketplaceAsset; modelProtocols?: ModelProtocol[] } = {}) {
  let failSave = options.failSave;
  let asset: MarketplaceAsset = options.asset ?? { ...structuredClone(HUB_ASSET), authorUserId: options.owned === false ? "other" : "u1", draft: { content: { ...(HUB_ASSET.releases[0].content as object), version: "1.0.1" }, revision: 1, updatedBy: "u1", updatedAt: HUB_ASSET.updatedAt } };
  const writes: { path: string; body: Record<string, unknown>; key: string | null }[] = [];
  const sourceWorkspaceId = asset.authorUserId === "u1" ? "w1" : "foreign-workspace";
  asset = { ...asset, maintenanceWorkspaceId: asset.maintenanceWorkspaceId || sourceWorkspaceId, originWorkspaceId: asset.originWorkspaceId || sourceWorkspaceId };
  vi.stubGlobal("fetch", vi.fn(async (input: string, init: RequestInit = {}) => {
    const url = new URL(input, "http://console.test");
    const path = url.pathname;
    const body = init.body ? JSON.parse(String(init.body)) : {};
    if (init.method === "POST") writes.push({ path, body, key: new Headers(init.headers).get("Idempotency-Key") });
    let data: unknown = [];
    if (path.endsWith("/auth/me")) data = { userId: "u1", workspaceMemberships: [{ workspaceId: "w1", role: "workspace_member" }] };
    if (path.endsWith("/asset-get")) data = asset;
    if (path.endsWith("/asset-list") && url.searchParams.get("scope") === asset.scope && url.searchParams.get("kind") === "agent") data = [asset];
    if (path.endsWith("/asset-list") && url.searchParams.get("scope") === "workspace" && ["skill", "mcp"].includes(url.searchParams.get("kind") ?? "")) {
      const kind = url.searchParams.get("kind") as "skill" | "mcp";
      data = [{ ...HUB_ASSET, id: kind === "skill" ? "11111111-1111-4111-8111-111111111111" : "22222222-2222-4222-8222-222222222222", kind, name: kind + "-tool", displayName: kind + " helper", releases: [{ ...HUB_ASSET.releases[0], content: kind === "skill" ? { description: "Review skill" } : { mcpServers: { remote: { type: "http", url: "https://mcp.example.test" } } } }] }];
    }
    if (path.endsWith("/agent-role-tag-list")) {
      data = {
        items: [
          { id: "architect", label: "架构师", builtin: true, customized: false, sortOrder: 10, revision: 1, updatedBy: "system", createdAt: HUB_ASSET.createdAt, updatedAt: HUB_ASSET.updatedAt },
          { id: "developer", label: "开发工程师", builtin: true, customized: false, sortOrder: 20, revision: 1, updatedBy: "system", createdAt: HUB_ASSET.createdAt, updatedAt: HUB_ASSET.updatedAt },
          { id: "reviewer", label: "代码审查员", builtin: true, customized: false, sortOrder: 30, revision: 1, updatedBy: "system", createdAt: HUB_ASSET.createdAt, updatedAt: HUB_ASSET.updatedAt },
          { id: "tester", label: "测试工程师", builtin: true, customized: false, sortOrder: 40, revision: 1, updatedBy: "system", createdAt: HUB_ASSET.createdAt, updatedAt: HUB_ASSET.updatedAt },
        ],
      };
    }
    if (path.endsWith("/agent-runtime/catalog")) data = ["claude", "codex", "pi", "deepseek"].map(runtimeId => ({ runtimeId, displayName: runtimeId, modelProtocols: runtimeId === "codex" ? ["openai-responses"] : runtimeId === "claude" ? ["anthropic-messages"] : ["anthropic-messages", "openai-responses", "openai-chat-completions"], requiresTokenCapacities: ["pi", "deepseek"].includes(runtimeId) }));
    if (path.endsWith("/model/list-available")) data = [{ gatewayId: "gw", logicalName: "model-1", modelId: "model-1", protocol: "anthropic-messages", supportedProtocols: options.modelProtocols ?? ["anthropic-messages", "openai-responses"], contextWindowTokens: 100000, maxOutputTokens: 10000 }];
    if (path.endsWith("/model-list-available")) data = { models: [{ modelRef: { gatewayId: "gw", model: "model-1" }, displayName: "Model One" }], defaultModelRef: { gatewayId: "gw", model: "model-1" } };
    if (path.endsWith("/asset-save-draft") && failSave) { failSave = false; return new Response(JSON.stringify({ code: "conflict", message: "revision_conflict" }), { status: 409 }); }
    if (path.endsWith("/asset-create")) data = asset = { ...asset, id: "new-agent", name: body.name, displayName: body.displayName, authorUserId: "u1", maintenanceWorkspaceId: body.workspaceId || "w1", originWorkspaceId: body.workspaceId || "w1", scope: body.scope, revision: 1, releases: [], draft: { content: body.content, revision: 1, updatedBy: "u1", updatedAt: HUB_ASSET.updatedAt } };
    if (path.endsWith("/asset-save-draft")) {
      const revision = asset.revision + 1;
      const version = `0.0.0-save.${revision}`;
      const snapshot = { ...HUB_ASSET.releases[0], assetId: asset.id, scope: body.targetScope ?? asset.scope, id: "configured-release", version, digest: "b".repeat(64), content: body.content };
      data = asset = { ...asset, scope: body.targetScope ?? asset.scope, revision, latestVersion: version, releases: [...asset.releases, snapshot], draft: { content: body.content, revision, updatedBy: "u1", updatedAt: HUB_ASSET.updatedAt } };
    }
    return new Response(JSON.stringify({ code: "ok", data, ...(Array.isArray(data) ? { total: data.length } : {}) }));
  }));
  return { writes };
}

