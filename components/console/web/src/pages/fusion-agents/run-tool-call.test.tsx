// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import type { RunToolCall } from "../../lib/fusion-agents/contract";
import { RunToolCallRow } from "./run-tool-call";
afterEach(cleanup);
const call: RunToolCall = { id: "call", nodeId: "node", attemptId: "attempt", attempt: 1, generation: 1, runtimeGeneration: 1, sessionId: "session", toolCallId: "tool", name: "display", kind: "read", status: "completed", sequence: 1, observedAt: "", updatedAt: "" };
function body(text = "持久卡片", truncated = false) {
 return { ...call, output: { truncated, text: JSON.stringify({ output: { schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", spec: { root: [{ component: "Summary", key: "summary", props: { title: "摘要", text } }] } } }) } };
}
function setup(allowed = true, truncated = false) {
 const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 const api = new MockFusionAgentsApi();
 const read = vi.spyOn(api, "getToolCallContent").mockResolvedValue(body("持久卡片", truncated));
 const tree = (current = call) => <QueryClientProvider client={client}><FusionAgentsApiProvider api={api} scope="workspace"><table><tbody><RunToolCallRow runId="run" call={current} nodeName="node" showNode={false} contentAllowed={allowed} focusNode={() => {}} onExpand={() => {}} /></tbody></table></FusionAgentsApiProvider></QueryClientProvider>;
 const view = render(tree());
 const expand = () => fireEvent.click(screen.getByRole("button", { expanded: false }));
 return { client, read, view, tree, expand };
}
it("无正文权限不读取；完整协议展开与重挂载各回放一张卡", async () => {
 const denied = setup(false); denied.expand(); expect(denied.read).not.toHaveBeenCalled(); denied.view.unmount();
 const enabled = setup(); enabled.expand(); await screen.findByTestId("generative-ui-artifact");
 fireEvent.click(screen.getByRole("button", { expanded: true })); enabled.expand(); await screen.findByTestId("generative-ui-artifact"); expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
});
it("truncated 正文拒绝生成卡片", async () => {
 const context = setup(true, true); context.expand(); await waitFor(() => expect(context.read).toHaveBeenCalled());
 await waitFor(() => expect(screen.queryByRole("status")).toBeNull()); expect(screen.queryByTestId("generative-ui-artifact")).toBeNull();
});
it("刷新403保留旧data时移除旧卡片", async () => {
 const context = setup(); context.expand(); await screen.findByTestId("generative-ui-artifact"); context.read.mockRejectedValue(new Error("403"));
 await act(async () => { await context.client.refetchQueries({ queryKey: ["fusion-agents", "workspace", "tool-content"] }); });
 await screen.findByRole("alert"); expect(screen.queryByTestId("generative-ui-artifact")).toBeNull(); expect(screen.queryByText("持久卡片")).toBeNull();
});
it("runtime generation 切换不复用旧正文缓存", async () => {
 const context = setup(); context.expand(); await screen.findByTestId("generative-ui-artifact"); context.read.mockResolvedValue({ ...body("新代次卡片"), runtimeGeneration: 2 });
 context.view.rerender(context.tree({ ...call, runtimeGeneration: 2 })); await screen.findByText("新代次卡片"); expect(screen.queryByText("持久卡片")).toBeNull(); expect(context.read).toHaveBeenCalledTimes(2);
});
