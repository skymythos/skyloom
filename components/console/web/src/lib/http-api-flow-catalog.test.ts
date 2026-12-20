// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { listFlowDefinitions } from "./http-api";

const success = (data: unknown[], total: number) => ({ ok: true, json: async () => ({ code: "ok", info: "", data, total }) });
afterEach(() => vi.unstubAllGlobals());

it("loads every Flow page so details and reverse references include resources beyond the first page", async () => {
  const flows = Array.from({ length: 101 }, (_, index) => ({ name: `flow-${index}`, releases: [], tags: {}, tagRevision: 0 }));
  const fetchMock = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    expect(url.pathname).toBe("/api/v1/flow/list");
    expect(url.searchParams.get("workspaceId")).toBe("workspace");
    expect(url.searchParams.get("size")).toBe("100");
    const page = Number(url.searchParams.get("page"));
    return success(flows.slice((page - 1) * 100, page * 100), flows.length);
  });
  vi.stubGlobal("fetch", fetchMock);
  await expect(listFlowDefinitions("workspace")).resolves.toEqual(flows);
  expect(fetchMock).toHaveBeenCalledTimes(2);
});

it("rejects incomplete Flow catalogs instead of reporting missing references", async () => {
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    const page = Number(new URL(input, "http://console.test").searchParams.get("page"));
    return page === 1 ? success(Array.from({ length: 100 }, (_, index) => ({ name: `flow-${index}` })), 101)
      : { ok: false, status: 503, json: async () => ({ code: "unavailable", info: "Unavailable", data: null }) };
  }));
  await expect(listFlowDefinitions("workspace")).rejects.toMatchObject({ status: 503 });
});
