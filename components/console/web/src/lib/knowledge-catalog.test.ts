import { describe, expect, it } from "vitest";
import { knowledgeCatalogParams, readKnowledgeCatalog, selectKnowledgeCatalog } from "./knowledge-catalog";
import type { ManagedKnowledgeBase, WorkspaceResourceState } from "./types";

const base: ManagedKnowledgeBase = { id: "owned", name: "运行手册", organizationId: "org", ownerWorkspaceId: "ws", scope: "workspace", status: "active", revision: 1, createdBy: "user", createdAt: "2026-11-01", updatedAt: "2026-11-02" };
const personal: ManagedKnowledgeBase = { ...base, id: "self", name: "个人运行手册", scope: "self", ownerSubjectId: "user" };
const shared: ManagedKnowledgeBase = { ...base, id: "shared", ownerWorkspaceId: "other" };
const publicBase: ManagedKnowledgeBase = { ...shared, id: "public", scope: "public" };
const state = (resourceId: string, lastOpenedAt: string): WorkspaceResourceState => ({ userId: "user", workspaceId: "ws", kind: "knowledge", resourceId, favorite: true, installed: false, revision: 1, updatedAt: lastOpenedAt, lastOpenedAt });
const states = new Map([[base.id, state(base.id, "2026-11-01")], [personal.id, state(personal.id, "2026-11-03")]]);
const select = (query: string) => selectKnowledgeCatalog(readKnowledgeCatalog(new URLSearchParams(query)), [base, personal], [base, shared, publicBase], "ws", "user", states).map((item) => item.id);

describe("knowledge catalog location", () => {
  it.each([
    ["view=mine", "category=personal"], ["view=shared", "view=workspace&group=shared"],
    ["view=recent", "activity=recent"], ["view=fav", "activity=favorites"],
    ["view=favorites", "activity=favorites"], ["view=unknown&category=bad&activity=bad&group=shared", ""],
  ])("normalizes %s to %s without losing unrelated parameters", (query, expected) => {
    const params = new URLSearchParams(`${query}&keep=1`);
    const normalized = knowledgeCatalogParams(params, readKnowledgeCatalog(params));
    expect(normalized.get("keep")).toBe("1");
    normalized.delete("keep");
    expect(normalized.toString()).toBe(expected);
  });

  it("preserves a complete applied snapshot", () => {
    const params = new URLSearchParams("view=workspace&group=shared&category=team&activity=favorites&q=运行");
    expect(readKnowledgeCatalog(knowledgeCatalogParams(params, readKnowledgeCatalog(params)))).toEqual({ view: "workspace", group: "shared", category: "all", activity: "favorites", query: "运行" });
  });
});

describe("knowledge catalog selection", () => {
  it.each([
    ["", ["owned", "shared", "public", "self"]], ["view=workspace", ["owned"]],
    ["view=workspace&group=shared", ["shared"]], ["view=public", ["public"]],
    ["category=personal&q=运行&activity=favorites", ["self"]],
    ["category=team&activity=favorites", ["owned"]], ["activity=recent", ["self", "owned"]],
    ["q=missing", []], ["category=personal&view=workspace", ["owned"]],
  ])("filters %s without duplicate rows or category leaks", (query, expected) => {
    expect(select(query)).toEqual(expected);
  });

  it("excludes foreign personal bases and private bases until identity is available", () => {
    const foreign = [{ ...personal, id: "foreign-workspace", ownerWorkspaceId: "other" }, { ...personal, id: "foreign-owner", ownerSubjectId: "other" }];
    const location = readKnowledgeCatalog(new URLSearchParams());
    expect(selectKnowledgeCatalog(location, [personal], foreign, "ws", "user", states).map((item) => item.id)).toEqual(["self"]);
    expect(selectKnowledgeCatalog(location, [personal], foreign, "ws", undefined, states)).toEqual([]);
  });
});
