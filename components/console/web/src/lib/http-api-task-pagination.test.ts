// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { listTasks } from "./http-api";
afterEach(() => vi.unstubAllGlobals());

it("任务读取全部分页，保留超过一百条的数据", async () => {
  const items = Array.from({ length: 101 }, (_, n) => ({ taskId: `task-${n}`, worknodes: [] }));
  const fetch = vi.fn(async (input: string) => {
    const url = new URL(input, "http://console.test");
    const size = Number(url.searchParams.get("size")), page = Number(url.searchParams.get("page"));
    expect(url.searchParams.get("workspaceId")).toBe("workspace");
    return { ok: true, json: async () => ({ code: "ok", total: items.length, data: items.slice((page - 1) * size, page * size) }) };
  });
  vi.stubGlobal("fetch", fetch);
  const result = await listTasks("workspace");
  expect(result.map(task => task.taskId)).toEqual(items.map(task => task.taskId));
  expect(fetch).toHaveBeenCalledTimes(2);
});
