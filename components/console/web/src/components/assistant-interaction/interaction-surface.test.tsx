// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { InteractionSurface } from "./interaction-surface";
import type { InteractionItem, InteractionReceipt } from "../../api/interaction";
import { ApiClientError } from "../../api/errors";

vi.mock("../../api/interaction", () => ({
  listInteractionItems: vi.fn(), getInteractionItem: vi.fn(), submitInteractionAction: vi.fn(),
  getInteractionOperation: vi.fn(), lookupInteractionOperation: vi.fn(),
}));
const api = await import("../../api/interaction");
const item: InteractionItem = {
  itemId: "item-1", workspaceId: "workspace-a", sourceKind: "task_completion_approval",
  sourceRef: { resourceId: "task-1", requestId: "approval-1", workNodeId: "review", executionGeneration: 2, artifactDigest: "sha256:abc" },
  requestVersion: "v2", viewRevision: "revision-1", title: "审核方案", state: "pending", requestedAt: "2026-09-29T00:00:00Z",
  observedAt: "2026-09-29T00:00:00Z", freshness: "fresh",
  actions: [{ actionId: "approve", label: "批准", requiresReason: false }, { actionId: "request_changes", label: "要求修改", requiresReason: true }],
  evidence: { name: "方案", path: "artifacts/plan.md", digest: "sha256:abc" },
};
const accepted: InteractionReceipt = { operationId: "op-1", itemId: "item-1", requestVersion: "v2", actionId: "approve", state: "accepted", acceptedAt: "2026-09-29T00:00:01Z", nextPollAfterMs: 2000 };
function mount(target: { kind: "item"; id: string } | null = { kind: "item", id: "item-1" }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  function Harness() {
    const [selectedId, setSelectedId] = useState("");
    const [drafts, setDrafts] = useState<Record<string, string>>({});
    return <InteractionSurface workspaceId="workspace-a" userId="user-a" visible target={target} selectedId={selectedId} onSelectedIdChange={setSelectedId} drafts={drafts} onDraftsChange={setDrafts} onClose={() => undefined} />;
  }
  function LocationProbe() { const location = useLocation(); return <output data-testid="location">{location.pathname}{location.search}</output>; }
  return render(<QueryClientProvider client={client}><MemoryRouter><Harness /><LocationProbe /></MemoryRouter></QueryClientProvider>);
}
beforeEach(() => {
  sessionStorage.clear();
  vi.mocked(api.getInteractionItem).mockResolvedValue(item);
  vi.mocked(api.listInteractionItems).mockResolvedValue({ items: [item], count: null, knownCount: 1, coverage: "partial", asOf: "2026-09-29T00:00:00Z" });
  vi.mocked(api.getInteractionOperation).mockResolvedValue(accepted);
  vi.mocked(api.lookupInteractionOperation).mockResolvedValue(null);
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.clearAllMocks(); });

describe("助手结构化事项", () => {
  it("无法访问会话存储时提交仍完成清理，响应丢失后沿原 key 手动重试", async () => {
    vi.spyOn(window, "sessionStorage", "get").mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    vi.mocked(api.submitInteractionAction).mockRejectedValue(new Error("network interrupted"));
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "批准" }));
    expect(await screen.findByText("提交结果暂不确定；可用原操作键继续核对或手动重试。")).toBeTruthy();
    await waitFor(() => expect(screen.getByRole("button", { name: "批准" }).hasAttribute("disabled")).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "批准" }));
    await waitFor(() => expect(api.submitInteractionAction).toHaveBeenCalledTimes(2));
    const calls = vi.mocked(api.submitInteractionAction).mock.calls;
    expect(calls[0][1]).toBe(calls[1][1]);
  });

  it("写入配额和删除权限失败时仍接受真实回执", async () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("Full", "QuotaExceededError"); });
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => { throw new DOMException("Denied", "SecurityError"); });
    vi.mocked(api.submitInteractionAction).mockResolvedValue({ ...accepted, state: "confirmed", domainOutcome: { decision: "approve" } });
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "批准" }));
    expect(await screen.findByText("审核已通过，等待任务继续")).toBeTruthy();
    expect(api.submitInteractionAction).toHaveBeenCalledTimes(1);
  });

  it.each([null, [], { workspaceId: "workspace-a", itemId: { broken: true }, requestVersion: "v2", actionId: "approve", key: "old-key" }])("历史意图不符合类型合同时不把对象传入请求：%j", async value => {
    sessionStorage.setItem("fusion-interaction-intent:user-a:workspace-a", JSON.stringify(value));
    mount();
    expect(await screen.findByRole("button", { name: "批准" })).toBeTruthy();
    expect(api.lookupInteractionOperation).not.toHaveBeenCalled();
  });
  it("来源过期时保留证据和原 Task 入口，但禁用全部动作", async () => {
    vi.mocked(api.getInteractionItem).mockResolvedValue({ ...item, freshness: "stale" });
    mount();
    expect(await screen.findByText("来源信息已过期，操作已停用。")).toBeTruthy();
    expect(screen.getByRole("button", { name: "批准" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "查看完整证据" })).toBeTruthy();
  });

  it("跨渠道已处理事项显示真实决定而不再暴露动作", async () => {
    vi.mocked(api.getInteractionItem).mockResolvedValue({ ...item, state: "resolved", actions: [], domainOutcome: { decision: "request_changes", approvalId: "approval-1" } });
    mount();
    expect(await screen.findByText("已要求修改")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "批准" })).toBeNull();
  });

  it("完整证据回到原 Task 的冻结产物浏览器并保留来源版本", async () => {
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "查看完整证据" }));
    const url = new URL(screen.getByTestId("location").textContent!, "https://example.test");
    expect(url.pathname).toBe("/w/workspace-a/tasks/task-1");
    expect(url.searchParams.get("stage")).toBe("review");
    expect(url.searchParams.get("interactionItem")).toBe("item-1");
    expect(url.searchParams.get("interactionVersion")).toBe("v2");
    expect(url.searchParams.get("interactionEvidence")).toBe("artifacts/plan.md");
  });

  it("原因对话框先校验输入，同一提交期间只发送一次并保留操作键", async () => {
    let resolve!: (value: InteractionReceipt) => void;
    vi.mocked(api.submitInteractionAction).mockImplementation(() => new Promise<InteractionReceipt>(done => { resolve = done; }));
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "要求修改" }));
    expect(screen.getByRole("dialog", { name: /要求修改/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: "确认提交" }).hasAttribute("disabled")).toBe(true);
    fireEvent.change(screen.getByRole("textbox", { name: "处理原因" }), { target: { value: "补充回滚步骤" } });
    fireEvent.click(screen.getByRole("button", { name: "确认提交" }));
    fireEvent.click(screen.getByRole("button", { name: "提交中…" }));
    expect(api.submitInteractionAction).toHaveBeenCalledTimes(1);
    expect(api.submitInteractionAction).toHaveBeenCalledWith(expect.objectContaining({
      itemId: "item-1", expectedRequestVersion: "v2", actionId: "request_changes", inputs: { reason: "补充回滚步骤" },
    }), expect.any(String));
    const saved = JSON.parse(sessionStorage.getItem("fusion-interaction-intent:user-a:workspace-a")!);
    expect(saved).toMatchObject({ itemId: "item-1", requestVersion: "v2", actionId: "request_changes", key: expect.any(String) });
    resolve({ ...accepted, actionId: "request_changes" });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: /要求修改/ })).toBeNull());
  });

  it("刷新后只用原 key 核对；lookup 尚无记录时不生成新 key 或自动重提", async () => {
    sessionStorage.setItem("fusion-interaction-intent:user-a:workspace-a", JSON.stringify({ workspaceId: "workspace-a", itemId: "item-1", requestVersion: "v2", actionId: "approve", key: "original-key" }));
    mount();
    expect(await screen.findByText("尚未观察到受理；保留原操作键继续核对。")).toBeTruthy();
    expect(api.lookupInteractionOperation).toHaveBeenCalledWith("workspace-a", "original-key", expect.anything());
    expect(api.submitInteractionAction).not.toHaveBeenCalled();
    expect(JSON.parse(sessionStorage.getItem("fusion-interaction-intent:user-a:workspace-a")!).key).toBe("original-key");
  });

  it("提交响应丢失后手动重试沿用同一个 key", async () => {
    vi.mocked(api.submitInteractionAction).mockRejectedValue(new Error("network interrupted"));
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "批准" }));
    expect(await screen.findByText("提交结果暂不确定；可用原操作键继续核对或手动重试。")).toBeTruthy();
    await waitFor(() => expect(screen.getByRole("button", { name: "批准" }).hasAttribute("disabled")).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "批准" }));
    await waitFor(() => expect(api.submitInteractionAction).toHaveBeenCalledTimes(2));
    expect(vi.mocked(api.submitInteractionAction).mock.calls[0][1]).toBe(vi.mocked(api.submitInteractionAction).mock.calls[1][1]);
  });

  it("确认回执按来源决定显示超时，不把原 approve 意图当成真实批准", async () => {
    sessionStorage.setItem("fusion-interaction-intent:user-a:workspace-a", JSON.stringify({ workspaceId: "workspace-a", itemId: "item-1", requestVersion: "v2", actionId: "approve", key: "original-key", operationId: "op-timeout" }));
    vi.mocked(api.getInteractionOperation).mockResolvedValue({ ...accepted, operationId: "op-timeout", state: "confirmed", domainOutcome: { decision: "timeout" } });
    mount();
    expect(await screen.findByText("审批已超时")).toBeTruthy();
    expect(screen.queryByText("审核已通过，等待任务继续")).toBeNull();
  });

  it("首次提交被版本冲突明确拒绝后刷新到新版本，可用新 key 重新确认", async () => {
    const newVersion = { ...item, requestVersion: "v3", viewRevision: "revision-3" };
    vi.mocked(api.getInteractionItem).mockResolvedValueOnce(item).mockResolvedValue(newVersion);
    vi.mocked(api.submitInteractionAction).mockRejectedValueOnce(new ApiClientError(409, "interaction.version_conflict", "", null)).mockResolvedValueOnce({ ...accepted, requestVersion: "v3" });
    mount();
    fireEvent.click(await screen.findByRole("button", { name: "批准" }));
    expect(await screen.findByText("请求版本已变化，请刷新事项后重新确认。")).toBeTruthy();
    await waitFor(() => expect(screen.getByText("v3")).toBeTruthy());
    await waitFor(() => expect(screen.getByRole("button", { name: "批准" }).hasAttribute("disabled")).toBe(false));
    expect(sessionStorage.getItem("fusion-interaction-intent:user-a:workspace-a")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "批准" }));
    await waitFor(() => expect(api.submitInteractionAction).toHaveBeenCalledTimes(2));
    const calls = vi.mocked(api.submitInteractionAction).mock.calls;
    expect(calls[0][0].expectedRequestVersion).toBe("v2");
    expect(calls[1][0].expectedRequestVersion).toBe("v3");
    expect(calls[0][1]).not.toBe(calls[1][1]);
  });

  it("旧事项回执不阻止新事项结果不明时沿原 key 手动重试", async () => {
    const otherItem = { ...item, itemId: "item-2", requestVersion: "v4", title: "审核第二项" };
    sessionStorage.setItem("fusion-interaction-intent:user-a:workspace-a", JSON.stringify({ workspaceId: "workspace-a", itemId: "item-1", requestVersion: "v2", actionId: "approve", key: "first-key", operationId: "op-1" }));
    vi.mocked(api.getInteractionOperation).mockResolvedValue({ ...accepted, state: "confirmed", domainOutcome: { decision: "approve" } });
    vi.mocked(api.listInteractionItems).mockResolvedValue({ items: [otherItem], count: 1, knownCount: 1, coverage: "complete", asOf: "2026-09-29T00:00:00Z" });
    vi.mocked(api.getInteractionItem).mockResolvedValue(otherItem);
    vi.mocked(api.submitInteractionAction).mockRejectedValue(new Error("network interrupted"));
    mount(null);
    await waitFor(() => expect(sessionStorage.getItem("fusion-interaction-intent:user-a:workspace-a")).toBeNull());
    fireEvent.click(await screen.findByRole("button", { name: /审核第二项/ }));
    fireEvent.click(await screen.findByRole("button", { name: "批准" }));
    expect(await screen.findByText("提交结果暂不确定；可用原操作键继续核对或手动重试。")).toBeTruthy();
    await waitFor(() => expect(screen.getByRole("button", { name: "批准" }).hasAttribute("disabled")).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "批准" }));
    await waitFor(() => expect(api.submitInteractionAction).toHaveBeenCalledTimes(2));
    const calls = vi.mocked(api.submitInteractionAction).mock.calls;
    expect(calls[0][1]).toBe(calls[1][1]);
    expect(calls[0][0]).toMatchObject({ itemId: "item-2", expectedRequestVersion: "v4" });
  });
});

it("到期后即使暂未轮询也不能发起验收", async () => {
  vi.mocked(api.getInteractionItem).mockResolvedValue({ ...item, expiresAt: new Date(Date.now() + 250).toISOString() });
  mount();
  const button = await screen.findByRole("button", { name: "批准" });
  await waitFor(() => expect(button.hasAttribute("disabled")).toBe(true));
  fireEvent.click(button);
  expect(api.submitInteractionAction).not.toHaveBeenCalled();
});
