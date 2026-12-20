// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider, focusManager, onlineManager } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { readNativeConfiguration } from "../lib/http-api";
import type { ChatConfiguration, NativeConfiguration } from "../lib/composer-types";
import { NativeModelPicker, useNativeThinking } from "./native-model-picker";
import { useChatModelChoice } from "./chat-model-picker";
import { useChatConfiguration } from "./use-chat-configuration";
import { useState } from "react";
import type { ChatConversationTurn } from "../lib/types";

vi.mock("../lib/http-api", () => ({ readNativeConfiguration: vi.fn(), listChatModels: vi.fn() }));
beforeEach(() => localStorage.clear());
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.mocked(readNativeConfiguration).mockReset(); });
const model = { gatewayId: "gateway", model: "a" };
const otherModel = { gatewayId: "gateway", model: "b" };
const native: NativeConfiguration = {
  workModes: [{ id: "default", name: "Default" }], currentWorkMode: "default",
  thinking: { configId: "effort", name: "Thinking", defaultValue: "low", currentValue: "low", options: [{ value: "low", name: "Low" }, { value: "high", name: "High" }] },
};
const catalog = { models: [{ modelRef: model, displayName: "Model A" }, { modelRef: otherModel, displayName: "Model B" }], defaultModelRef: model };
function snapshot(value = native): ChatConfiguration {
  return {
    availableModels: catalog,
    runtimes: ["pi", "codex"].map(runtimeId => ({ runtimeId, displayName: runtimeId, requiresTokenCapacities: true, adapterPackage: "acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: runtimeId, agentVersion: "1", modelProtocols: ["openai-responses"] })),
    runtimeConfigurations: ["pi", "codex"].map(runtimeId => ({ runtimeId, availableModels: catalog, configurations: catalog.models.map(item => ({ modelRef: item.modelRef, configuration: value })) })),
  };
}
function Picker({ conversationId = "first", previous, turns, purpose }: { conversationId?: string; previous?: { configId: string; value: string }; turns?: ChatConversationTurn[]; purpose?: "personal_skybot" }) {
  const [runtimeId, setRuntime] = useState("pi");
  const choice = useChatModelChoice("w", conversationId, "agent_session", runtimeId, turns, true, undefined, "", undefined, purpose);
  const thinking = useNativeThinking({ workspaceId: "w", conversationId, runtimeId, model: choice.model, purpose, previous, enabled: true });
  return <><button onClick={() => setRuntime(runtimeId === "pi" ? "codex" : "pi")}>切换 CLI</button><output>{thinking.selected?.value}</output><NativeModelPicker catalog={choice.catalog.data} model={choice.model} thinking={thinking} loading={choice.catalog.isPending} failed={choice.catalog.isError} onChange={choice.onChange} onRetry={() => void choice.catalog.refetch()} /></>;
}

it("只有 SkyBot 快照展示官方模型，并且需要显式选择", async () => {
  const official = { gatewayId: "personal-deepseek", model: "deepseek-v4-flash" };
  vi.mocked(readNativeConfiguration).mockImplementation(async input => {
    const value = snapshot();
    if (input.purpose !== "personal_skybot") return value;
    const item = { modelRef: official, displayName: "DeepSeek" };
    value.runtimeConfigurations = value.runtimeConfigurations?.map(runtime => runtime.runtimeId === "pi" ? {
      ...runtime, availableModels: { models: [...catalog.models, item], defaultModelRef: model },
      configurations: [...runtime.configurations, { modelRef: official, configuration: native }],
    } : runtime);
    return value;
  });
  const user = userEvent.setup(), view = setup();
  const mounted = render(view.wrap(<Picker purpose="personal_skybot" />));
  await screen.findByText("Model A · Low");
  await user.click(screen.getByRole("button", { name: "模型设置" }));
  const option = await screen.findByRole("radio", { name: "DeepSeek · API Key" });
  expect(option.getAttribute("aria-checked")).toBe("false");
  await user.click(option);
  expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("DeepSeek · API Key");
  mounted.rerender(view.wrap(<Picker />));
  await screen.findByText("Model A · Low");
  expect(screen.queryByRole("radio", { name: "DeepSeek · API Key" })).toBeNull();
  expect(vi.mocked(readNativeConfiguration).mock.calls.map(([input]) => input.purpose)).toEqual(["personal_skybot", undefined]);
  view.client.clear();
});
function setup(owner = new ClientDraftScope("user", "w")) {
  const client = new QueryClient();
  const wrap = (children: React.ReactNode) => <QueryClientProvider client={client}><ClientDraftScopeContext.Provider value={owner}>{children}</ClientDraftScopeContext.Provider></QueryClientProvider>;
  return { client, owner, wrap };
}
it("整份快照一次加载，首次切 CLI 和模型、切会话、重开与焦点恢复均不请求", async () => {
  vi.mocked(readNativeConfiguration).mockResolvedValue(snapshot());
  const user = userEvent.setup(), view = setup();
  const mounted = render(view.wrap(<Picker />));
  await screen.findByText("Model A · Low");
  expect(readNativeConfiguration).toHaveBeenCalledTimes(1);
  expect(readNativeConfiguration).toHaveBeenCalledWith({ workspaceId: "w", snapshot: true, refresh: false }, { kind: "cloud" });
  await user.click(screen.getByRole("button", { name: "模型设置" }));
  await screen.findByRole("slider", { name: "思考深度" });
  await user.click(screen.getByRole("radio", { name: "Model B" }));
  expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Model B");
  await user.keyboard("{Escape}");
  await user.click(screen.getByRole("button", { name: "切换 CLI" }));
  await user.click(screen.getByRole("button", { name: "模型设置" }));
  expect(screen.getByRole("slider", { name: "思考深度" })).toBeTruthy();
  await user.keyboard("{Escape}");
  const now = Date.now(); vi.spyOn(Date, "now").mockReturnValue(now + 600_000);
  mounted.rerender(view.wrap(<Picker conversationId="second" />));
  await user.click(screen.getByRole("button", { name: "模型设置" }));
  await act(async () => { focusManager.setFocused(false); focusManager.setFocused(true); onlineManager.setOnline(false); onlineManager.setOnline(true); });
  expect(readNativeConfiguration).toHaveBeenCalledTimes(1);
  mounted.unmount(); render(view.wrap(<Picker conversationId="third" />));
  await user.click(screen.getByRole("button", { name: "模型设置" }));
  expect(screen.getByRole("slider", { name: "思考深度" })).toBeTruthy();
  expect(readNativeConfiguration).toHaveBeenCalledTimes(1); view.client.clear();
});
it("只有空模型历史时采用有效目录默认值，不将缺失身份显示成配置失败", async () => {
  vi.mocked(readNativeConfiguration).mockResolvedValue(snapshot());
  const user = userEvent.setup(), view = setup();
  render(view.wrap(<Picker turns={[{ id: "dispatch", model: { gatewayId: "", logicalModel: "" } } as ChatConversationTurn]} />));
  await screen.findByText("Model A · Low");
  await user.click(screen.getByRole("button", { name: "模型设置" }));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByRole("radio", { name: "Model A" }).getAttribute("aria-checked")).toBe("true");
  view.client.clear();
});

it("新草稿已选模型被移除时保留不可用身份，不静默改选第一个模型", async () => {
  vi.mocked(readNativeConfiguration).mockResolvedValue(snapshot());
  const user = userEvent.setup(), first = setup();
  const mounted = render(first.wrap(<Picker conversationId="" />));
  await screen.findByText("Model A · Low");
  await user.click(screen.getByRole("button", { name: "模型设置" }));
  await user.click(screen.getByRole("radio", { name: "Model B" }));
  mounted.unmount(); first.client.clear();
  const available = snapshot();
  for (const item of available.runtimeConfigurations!) {
    item.availableModels = { ...catalog, models: catalog.models.slice(0, 1) };
    item.configurations = item.configurations.slice(0, 1);
  }
  vi.mocked(readNativeConfiguration).mockResolvedValue(available);
  const restored = setup();
  render(restored.wrap(<Picker conversationId="" />));
  await screen.findByText("b（不可用）");
  restored.client.clear();
});

it("手动整体刷新只发一次请求，失败保留配置，成功更新所有 CLI 和模型", async () => {
  vi.mocked(readNativeConfiguration).mockResolvedValue(snapshot());
  const user = userEvent.setup(), view = setup(); render(view.wrap(<Picker />));
  await screen.findByText("Model A · Low"); await user.click(screen.getByRole("button", { name: "模型设置" }));
  let finish!: (value: ChatConfiguration) => void;
  vi.mocked(readNativeConfiguration).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  await user.click(screen.getByRole("button", { name: "刷新配置" }));
  expect(screen.getByRole("button", { name: "正在刷新配置…" })).toHaveProperty("disabled", true);
  expect(screen.getByRole("slider", { name: "思考深度" })).toBeTruthy();
  await act(async () => finish(snapshot({ ...native, thinking: { ...native.thinking!, defaultValue: "high" } })));
  await waitFor(() => expect(screen.getByRole("slider").getAttribute("aria-valuetext")).toBe("High"));
  expect(readNativeConfiguration).toHaveBeenCalledTimes(2);
  expect(vi.mocked(readNativeConfiguration).mock.lastCall?.[0]).toEqual({ workspaceId: "w", snapshot: true, refresh: true });
  await user.click(screen.getByRole("radio", { name: "Model B" }));
  expect(screen.getByRole("slider").getAttribute("aria-valuetext")).toBe("High");
  vi.mocked(readNativeConfiguration).mockRejectedValue(new Error("offline"));
  await user.click(screen.getByRole("button", { name: "刷新配置" })); await screen.findByRole("alert");
  expect(screen.getByRole("slider").getAttribute("aria-valuetext")).toBe("High");
  expect(screen.getByRole("button", { name: "模型设置" }).textContent).toContain("Model B");
  vi.mocked(readNativeConfiguration).mockResolvedValue(snapshot());
  await user.click(screen.getByRole("button", { name: "刷新配置" }));
  await waitFor(() => expect(screen.queryByRole("alert")).toBeNull()); view.client.clear();
});
it("单个组合探测失败显示错误，保留历史选择且不伪装成不支持思考", async () => {
  const result = snapshot();
  result.runtimeConfigurations![0].configurations[0] = { modelRef: model, errorCode: "chat.configuration_unavailable" };
  vi.mocked(readNativeConfiguration).mockResolvedValue(result);
  const user = userEvent.setup(), view = setup(); render(view.wrap(<Picker previous={{ configId: "effort", value: "high" }} />));
  await screen.findByText("Model A"); await user.click(screen.getByRole("button", { name: "模型设置" }));
  await screen.findByRole("alert");
  expect(screen.getByRole("status").textContent).toBe("high");
  expect(screen.queryByText("当前 CLI 未提供可调思考档位")).toBeNull();
  await user.click(screen.getByRole("radio", { name: "Model B" }));
  expect(screen.queryByRole("alert")).toBeNull(); expect(screen.getByRole("slider")).toBeTruthy();
  expect(readNativeConfiguration).toHaveBeenCalledTimes(1); view.client.clear();
});
it("用户、工作区与环境隔离，模型切换共享快照，退出清理并拒绝迟到结果", async () => {
  const view = setup();
  let finish!: (value: ChatConfiguration) => void;
  vi.mocked(readNativeConfiguration).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  function Query({ workspaceId = "w", machine = "one", selected = model }: { workspaceId?: string; machine?: string; selected?: typeof model }) {
    const query = useChatConfiguration({ workspaceId, runtimeId: "pi", model: selected, environment: { kind: "machine", machineId: machine }, enabled: true });
    return <output>{query.data?.currentWorkMode ?? "pending"}</output>;
  }
  const mounted = render(view.wrap(<Query />));
  await waitFor(() => expect(readNativeConfiguration).toHaveBeenCalledTimes(1));
  await act(async () => finish(snapshot())); await screen.findByText("default");
  mounted.rerender(view.wrap(<Query selected={otherModel} />)); expect(readNativeConfiguration).toHaveBeenCalledTimes(1);
  mounted.rerender(view.wrap(<Query machine="two" />));
  await waitFor(() => expect(readNativeConfiguration).toHaveBeenCalledTimes(2));
  mounted.rerender(view.wrap(<Query workspaceId="other" />));
  await waitFor(() => expect(readNativeConfiguration).toHaveBeenCalledTimes(3));
  mounted.unmount(); act(() => view.owner.clear()); await act(async () => finish(snapshot()));
  expect(view.client.getQueryCache().findAll({ queryKey: ["chat-configuration", "w", "user"] })).toHaveLength(0);
  const other = new ClientDraftScope("other-user", "w");
  vi.mocked(readNativeConfiguration).mockResolvedValue(snapshot({ ...native, currentWorkMode: "other-user-value" }));
  render(<QueryClientProvider client={view.client}><ClientDraftScopeContext.Provider value={other}><Query /></ClientDraftScopeContext.Provider></QueryClientProvider>);
  await screen.findByText("other-user-value"); expect(readNativeConfiguration).toHaveBeenCalledTimes(4); view.client.clear();
});
