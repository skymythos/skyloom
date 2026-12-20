// @vitest-environment jsdom

import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { createQueryClient, type Notifier } from "../query-feedback";
import { FusionAgentsApiProvider, useSaveFlow, useTransitionFlow } from "./api-context";
import type { FlowDefinition, FusionAgentsApi } from "./contract";
import { useSaveDefinition, useResolveWait } from "./mutations";
import { MockFusionAgentsApi } from "./test/mock-api";

const KEY = ["fusion-agents", "w1", "flow", "weekly"];

function setup(api = new MockFusionAgentsApi({ stepMs: 0 })) {
  const notify: Notifier = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify, translate: () => (key) => key });
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}><FusionAgentsApiProvider api={api} scope="w1">{children}</FusionAgentsApiProvider></QueryClientProvider>;
  return { api, client, notify, wrapper };
}

async function seed(client: QueryClient, api: MockFusionAgentsApi) {
  const flow = await api.getFlow("weekly");
  client.setQueryData(KEY, flow);
  return flow;
}

describe("useTransitionFlow", () => {
  it("uses a fresh cached flow and skips a stale one", async () => {
    const { api, client, wrapper } = setup();
    const flow = await seed(client, api);
    const spy = vi.fn<FusionAgentsApi["transitionFlow"]>(async () => null);
    (api as FusionAgentsApi).transitionFlow = spy;
    const { result } = renderHook(() => useTransitionFlow(), { wrapper });
    await result.current("weekly", "pause");
    expect(spy.mock.calls[0][2]).toEqual(flow);
    await client.invalidateQueries({ queryKey: KEY, refetchType: "none" });
    await result.current("weekly", "pause");
    expect(spy.mock.calls[1][2]).toBeUndefined();
    const given = { ...flow, name: "given" };
    await result.current("weekly", "pause", given);
    expect(spy.mock.calls[2][2]).toBe(given);
  });
});

describe("useSaveFlow", () => {
  it("writes the draft first and restores the cache when the save fails", async () => {
    const { api, client, wrapper } = setup();
    const flow = await seed(client, api);
    api.saveFlow = async () => { throw new Error("down"); };
    const { result } = renderHook(() => useSaveFlow(), { wrapper });
    await act(async () => { await result.current.mutateAsync({ flow: { ...flow, name: "改名" }, draftOnly: true }).catch(() => undefined); });
    expect((client.getQueryData(KEY) as FlowDefinition).name).toBe(flow.name);
    await waitFor(() => expect(result.current.isError).toBe(true));
  });

  it("keeps a newer cache value that another write stored during a failed save", async () => {
    const { api, client, wrapper } = setup();
    const flow = await seed(client, api);
    let fail!: () => void;
    api.saveFlow = () => new Promise((_resolve, reject) => { fail = () => reject(new Error("down")); });
    const { result } = renderHook(() => useSaveFlow(), { wrapper });
    let saving!: Promise<unknown>;
    act(() => { saving = result.current.mutateAsync({ flow: { ...flow, name: "改名" }, draftOnly: true }).catch(() => undefined); });
    await waitFor(() => expect((client.getQueryData(KEY) as FlowDefinition).name).toBe("改名"));
    client.setQueryData(KEY, { ...flow, name: "改名", state: "paused" });
    await act(async () => { fail(); await saving; });
    expect(client.getQueryData(KEY)).toMatchObject({ name: "改名", state: "paused" });
  });
});

describe("mutation feedback", () => {
  it("prefixes a save failure before publishing and keeps it inline", async () => {
    const { wrapper, notify } = setup();
    const save = vi.fn(async () => { throw Object.assign(new Error("x"), { status: 409, code: "cowork.conflict" }); });
    const { result } = renderHook(() => useSaveDefinition(save), { wrapper });
    const error = await act(async () => result.current.mutateAsync({ id: "weekly" } as FlowDefinition).catch((e: unknown) => e));
    expect(error).toMatchObject({ status: 409, code: "cowork.conflict" });
    expect(save).toHaveBeenCalledOnce();
    expect(notify.error).not.toHaveBeenCalled();
  });

  it("names the decision in the success message", async () => {
    const { api, wrapper, notify } = setup();
    api.resolveWait = vi.fn(async () => undefined);
    const { result } = renderHook(() => useResolveWait(), { wrapper });
    await act(async () => { await result.current.mutateAsync({ id: "w", decision: { kind: "reject" } }); });
    await waitFor(() => expect(notify.success).toHaveBeenCalledWith("已拒绝"));
  });
});
