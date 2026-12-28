import { newStep } from "./flow-rules";
import { afterEach, describe, expect, it, vi } from "vitest";
import { HUB_AGENT, HUB_ASSET } from "./test/hub-fixture";
import { agentStepFields, hubReleases, getHubAgent, listHubAgents } from "./hub-agents";
import { toDefinition, fromDefinition } from "./kernel-mapping";
import { SEED_FLOWS } from "./test/mock-seed";
import { HttpFusionAgentsApi } from "./http-api";

afterEach(() => vi.unstubAllGlobals());

describe("Hub releases", () => {
  it("pins the actual asset, release, version and digest and rejects drafts and old execution defaults", () => {
    expect(HUB_AGENT.agentRef).toEqual({ assetId: "hub-agent", releaseId: "hub-release", version: "1.0.0", digest: "a".repeat(64) });
    expect(hubReleases({ ...HUB_ASSET, status: "unpublished" })).toEqual([]);
    expect(hubReleases({ ...HUB_ASSET, releases: [] })).toEqual([]);
    expect(hubReleases({ ...HUB_ASSET, releases: [{ ...HUB_ASSET.releases[0], digest: "bad" }] })).toEqual([]);
    const content = { ...(HUB_ASSET.releases[0].content as object), defaultModel: undefined };
    expect(hubReleases({ ...HUB_ASSET, releases: [{ ...HUB_ASSET.releases[0], content }] })).toEqual([]);
  });
  it("reads the current saved employee configuration by stable identity", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ code: "ok", data: HUB_ASSET }))));
    expect(await getHubAgent(HUB_AGENT.agentRef)).toEqual(HUB_AGENT);
    expect(await getHubAgent({ ...HUB_AGENT.agentRef, digest: "b".repeat(64) })).toEqual(HUB_AGENT);
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ code: "ok", data: [HUB_ASSET], total: 1 }))));
    expect(await listHubAgents("w1", "public")).toEqual([HUB_AGENT]);
  });
  it("offers and previews the latest saved employee even with an older node reference", async () => {
    const newer = { ...HUB_ASSET.releases[0], id: "newest", version: "0.0.0-save.2", digest: "b".repeat(64) };
    const asset = { ...HUB_ASSET, latestVersion: newer.version, releases: [newer, ...HUB_ASSET.releases] };
    expect(hubReleases(asset)).toHaveLength(1);
    expect(hubReleases(asset)[0].agentRef.releaseId).toBe("newest");
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ code: "ok", data: asset }))));
    expect((await getHubAgent(HUB_AGENT.agentRef))?.agentRef.releaseId).toBe("newest");
  });
  it("saves only authored node fields and round-trips notification references", () => {
    const source = { ...SEED_FLOWS[1], notifications: [{ connectionId: "shared", events: ["failed" as const], export: { summary: "conclusion" } }] };
    const definition = toDefinition(source);
    expect(Object.keys(definition.workGraph.workNodes[0]).sort()).toEqual(["agentRef", "environment", "id", "inputs", "name", "outputs", "retries", "task", "timeout"]);
    expect(definition.workGraph.workNodes[0].task).toContain("{{{input.text}}}");
    expect(fromDefinition(definition).notifications).toEqual(source.notifications);
    expect(JSON.stringify(definition)).not.toMatch(/employee|rolePrompt|modelMode|capabilities|publishedRevision/);
  });
  it("serializes assignment behind saves and sends the same idempotency key on retry", async () => {
    const flow = { ...SEED_FLOWS[1], workspaceId: "w1" };
    let revision = flow.draftRevision;
    const calls: { path: string; body: Record<string, unknown>; key: string | null }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ path: url, body: JSON.parse(String(init.body)), key: new Headers(init.headers).get("Idempotency-Key") });
      return new Response(JSON.stringify({ code: "ok", data: { ...toDefinition(flow), revision: ++revision } }));
    }));
    const api = new HttpFusionAgentsApi("w1");
    const saving = api.saveFlow(flow);
    const managedAgentRef = { agentId: "ma-engineer", version: 2 };
    const assigning = api.assignAgent(flow.id, flow.steps[0].id, managedAgentRef, revision + 1, "same-attempt");
    await Promise.all([saving, assigning]);
    expect(calls.map(call => call.path.split("?")[0])).toEqual(["/api/v1/cowork/definition-save", "/api/v1/cowork/node-assign"]);
    expect(calls[1].body).toMatchObject({ workspaceId: "w1", managedAgentRef, expectedRevision: flow.draftRevision + 1 });
    expect(calls[1].key).toBe("same-attempt");
    expect(calls[1].body).not.toHaveProperty("idempotencyKey");
  });
});

it("keeps task node names distinct from the same hired Hub Agent", () => {
  const first = newStep("first", "分诊", agentStepFields(HUB_AGENT));
  const second = newStep("second", "修复", agentStepFields(HUB_AGENT));
  expect([first.name, second.name]).toEqual(["分诊", "修复"]);
  expect(first.agentName).toBe(HUB_AGENT.name);
  expect(first.task).toBe("");
  expect(first).not.toHaveProperty("instructions");
});
