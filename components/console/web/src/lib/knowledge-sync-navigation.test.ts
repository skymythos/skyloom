import { describe, expect, it } from "vitest";
import { knowledgeSyncAuthorizationHref, knowledgeSyncReturn } from "./knowledge-sync-navigation";
import type { KnowledgeSyncCapability } from "./knowledge-sync-api";

describe("knowledge sync authorization navigation", () => {
  const source: KnowledgeSyncCapability = { sourceType: "github_wiki", connectorId: "git-company-github", name: "GitHub", enabled: true, exposed: true, documentSyncEnabled: true, available: true, revision: 2 };
  it("preserves a specific registry identity and task when the connector dialog closes", () => {
    const href = knowledgeSyncAuthorizationHref("ws", source, "task-1", "user-a");
    const params = new URL(href, "https://console.test").searchParams;
    expect(params.get("connector")).toBe("git:company-github");
    params.delete("connector");
    expect(knowledgeSyncReturn("ws", "user-a", params)).toEqual({ connectorId: "git-company-github", taskId: "task-1", to: "/w/ws/knowledge/sync/tasks/task-1/edit" });
  });
  it("rejects a different identity, arbitrary path and mismatched provider", () => {
    const params = new URL(knowledgeSyncAuthorizationHref("ws", source, "new", "user-a"), "https://console.test").searchParams;
    expect(knowledgeSyncReturn("ws", "user-b", params)).toBeUndefined();
    params.set("syncTask", "../../settings");
    expect(knowledgeSyncReturn("ws", "user-a", params)).toBeUndefined();
    params.set("syncTask", "new"); params.set("syncSource", "lark");
    expect(knowledgeSyncReturn("ws", "user-a", params)).toBeUndefined();
  });
});
