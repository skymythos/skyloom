// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { listStageFiles } from "./http-api";

const file = { path: "src/main.go", name: "main.go", size: 13, digest: "a".repeat(40), digestAlgorithm: "git-object", mediaType: "text/x-go", text: true };
const response = (data: typeof file[], total = data.length) => ({ ok: true, json: async () => ({ code: "ok", info: "", data, total }) });
afterEach(() => vi.unstubAllGlobals());

describe("WorkNode file list HTTP contract", () => {
  it.each(["code", "artifact"] as const)("adapts the %s array envelope into a file list", async (scope) => {
    const fetch = vi.fn().mockResolvedValue(response([file]));
    vi.stubGlobal("fetch", fetch);
    expect(await listStageFiles("w", "task", "node", scope)).toEqual({ workNodeId: "node", scope, files: [file] });
    const url = new URL(fetch.mock.calls[0][0], "https://console.test");
    expect(url.searchParams.get("workNodeId")).toBe("node");
    expect(url.searchParams.get("scope")).toBe(scope);
  });
  it("loads every page so the file tree is complete", async () => {
    const first = Array.from({ length: 100 }, (_, i) => ({ ...file, path: `file-${i}.go` }));
    const fetch = vi.fn().mockResolvedValueOnce(response(first, 101)).mockResolvedValueOnce(response([file], 101));
    vi.stubGlobal("fetch", fetch);
    expect((await listStageFiles("w", "task", "node", "code")).files).toHaveLength(101);
    const urls = fetch.mock.calls.map(([url]) => new URL(url, "https://console.test"));
    expect(urls.map((url) => url.searchParams.get("page"))).toEqual(["1", "2"]);
    expect(urls.every((url) => url.searchParams.get("size") === "100")).toBe(true);
  });
  it("distinguishes a valid empty result from an incomplete response", async () => {
    const fetch = vi.fn().mockResolvedValueOnce(response([])).mockResolvedValueOnce(response([], 1));
    vi.stubGlobal("fetch", fetch);
    expect((await listStageFiles("w", "task", "node", "artifact")).files).toEqual([]);
    await expect(listStageFiles("w", "task", "node", "code")).rejects.toMatchObject({ code: "response.pagination_incomplete" });
  });
});
