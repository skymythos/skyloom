import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { FlowDefinition, FusionAgentsApi, RunDetail } from "./contract";
import { agentsQuery, agentsReadCache, agentsRoot, applyChange, IDLE_POLL_MS, POLL_MS, type AgentsRoot, type QueryScope } from "./queries";
import { FLOW_KEYS, isRunFinished, RUN_KEYS, RUN_STALE_KEYS } from "./query-keys";

const ROOT: AgentsRoot = ["fusion-agents", "w1"];
const flow = (id: string) => ({ id, name: id }) as FlowDefinition;

function seeded() {
  const client = new QueryClient();
  for (const key of [["flows"], ["flow", "f1"], ["flow", "f2"], ["definition", "f1", "2"], ["runs"], ["environments"]]) client.setQueryData([...ROOT, ...key], key);
  return client;
}

const invalid = (client: QueryClient) => client.getQueryCache().getAll().filter((q) => q.state.isInvalidated).map((q) => q.queryKey.slice(2).join("/")).sort();

afterEach(() => vi.useRealTimers());

describe("applyChange", () => {
  it("invalidates only the keys the write affects", () => {
    const client = seeded();
    applyChange(client, ROOT, { keys: ["runs"] });
    expect(invalid(client)).toEqual(["runs"]);
  });

  it("writes a known flow and keeps it valid", () => {
    const client = seeded();
    applyChange(client, ROOT, { keys: FLOW_KEYS, flow: flow("f1") });
    expect(client.getQueryData([...ROOT, "flow", "f1"])).toEqual(flow("f1"));
    expect(invalid(client)).toEqual(["definition/f1/2", "flow/f2", "flows"]);
  });

  it("removes a deleted flow before the other keys become invalid", () => {
    const client = seeded();
    applyChange(client, ROOT, { keys: FLOW_KEYS, removedFlowId: "f1" });
    expect(client.getQueryCache().find({ queryKey: [...ROOT, "flow", "f1"] })).toBeUndefined();
    expect(invalid(client)).toEqual(["definition/f1/2", "flow/f2", "flows"]);
  });

  it("marks the stale keys without reading them again", () => {
    const client = seeded();
    const refetch = vi.spyOn(client, "invalidateQueries");
    applyChange(client, ROOT, { keys: RUN_KEYS, stale: RUN_STALE_KEYS });
    expect(invalid(client)).toEqual(["flows", "runs"]);
    expect(refetch.mock.calls.map(([filters]) => filters?.refetchType)).toEqual(["active", "none"]);
  });

  it("only marks lazy changes and invalidates everything without a change", async () => {
    const client = seeded();
    const refetch = vi.spyOn(client, "invalidateQueries");
    applyChange(client, ROOT, { keys: ["flows"], lazy: true });
    expect(refetch.mock.calls[0][0]).toMatchObject({ refetchType: "none" });
    applyChange(client, ROOT);
    expect(invalid(client)).toHaveLength(6);
  });
});

describe("agentsReadCache", () => {
  it("uses the same workspace prefix as the page queries and keeps frozen revisions", async () => {
    const client = new QueryClient();
    const cache = agentsReadCache(client, "w1");
    await cache.read(["revision", "f1", "2"], async () => "frozen", Infinity);
    await cache.read(["environments"], async () => [], 30_000);
    expect(agentsRoot("w1")).toEqual(ROOT);
    const revision = client.getQueryCache().find({ queryKey: [...ROOT, "revision", "f1", "2"] });
    expect(revision?.options.gcTime).toBe(Infinity);
    expect(client.getQueryCache().find({ queryKey: [...ROOT, "environments"] })?.options.gcTime).not.toBe(Infinity);
  });

  it("reuses fresh data and reads again after it becomes stale", async () => {
    const client = new QueryClient();
    const cache = agentsReadCache(client, "w1");
    const load = vi.fn(async () => ["d"]);
    await Promise.all([cache.read(["environments"], load, 30_000), cache.read(["environments"], load, 30_000)]);
    await cache.read(["environments"], load, 30_000);
    expect(load).toHaveBeenCalledTimes(1);
    expect(client.getQueryData(["fusion-agents", "w1", "environments"])).toEqual(["d"]);
    await cache.read(["environments"], load, 0);
    expect(load).toHaveBeenCalledTimes(2);
  });
});

describe("polling", () => {
  const scope = (live: boolean): QueryScope => ({ api: {} as FusionAgentsApi, root: ROOT, live });
  const interval = (options: { refetchInterval?: unknown }, data: unknown) => {
    const client = new QueryClient();
    const query = client.getQueryCache().build(client, options as never);
    if (data !== undefined) query.setData(data);
    return (options.refetchInterval as (q: typeof query) => number | false)(query);
  };
  const runAt = (status: RunDetail["status"]) => ({ status }) as RunDetail;

  it("polls fast while something is in progress and slowly on the lists when nothing is", () => {
    expect(interval(agentsQuery.run(scope(true), "r1"), runAt("running"))).toBe(POLL_MS);
    expect(interval(agentsQuery.run(scope(true), "r1"), runAt("failed"))).toBe(false);
    expect(interval(agentsQuery.run(scope(true), "r1"), undefined)).toBe(false);
    expect(interval(agentsQuery.run(scope(false), "r1"), runAt("running"))).toBe(false);
    expect(interval(agentsQuery.runs(scope(true)), [runAt("succeeded"), runAt("waiting")])).toBe(POLL_MS);
    expect(interval(agentsQuery.runs(scope(true)), [runAt("succeeded")])).toBe(IDLE_POLL_MS);
    expect(interval(agentsQuery.runs(scope(true)), undefined)).toBe(IDLE_POLL_MS);
    expect(interval(agentsQuery.runs(scope(false)), [runAt("running")])).toBe(false);
    expect(interval(agentsQuery.waits(scope(true)), [])).toBe(IDLE_POLL_MS);
    expect(interval(agentsQuery.waits(scope(true)), [{ id: "w" }])).toBe(POLL_MS);
    expect(interval(agentsQuery.waits(scope(false)), [])).toBe(false);
  });

  it("polls the waits on a run page only while that run waits or a wait is open", () => {
    expect(interval(agentsQuery.waits(scope(true), true), [])).toBe(POLL_MS);
    expect(interval(agentsQuery.waits(scope(true), false), [])).toBe(false);
    expect(interval(agentsQuery.waits(scope(true), false), [{ id: "w" }])).toBe(POLL_MS);
  });

  it("does not poll in the background", () => {
    const client = new QueryClient();
    const observer = new QueryObserver(client, agentsQuery.runs(scope(true)));
    expect(observer.options.refetchIntervalInBackground).toBe(false);
    expect([isRunFinished("canceled"), isRunFinished("waiting"), isRunFinished(undefined)]).toEqual([true, false, false]);
  });
});
