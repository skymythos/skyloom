// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import { listEnterpriseProviders } from "../../lib/auth-api";
import * as clipboard from "../../lib/clipboard";
import { getSandboxRuntimeOptions } from "../../lib/http-api";
import { ManagedAgentStepDeploy } from "./managed-agent-step-deploy";

const mutations = vi.hoisted(() => ({
  bind: vi.fn((..._args: unknown[]): Promise<unknown> => Promise.resolve(undefined)),
  setState: vi.fn((..._args: unknown[]): Promise<unknown> => Promise.resolve(undefined)),
  unbind: vi.fn((..._args: unknown[]): Promise<unknown> => Promise.resolve(undefined)),
}));
vi.mock("../../lib/clipboard", () => ({ copyTextToClipboard: vi.fn() }));
vi.mock("../../lib/auth-api", () => ({
  useCurrentIdentity: () => ({ isPending: false, data: { userId: "u-1", workspaceMemberships: [{ workspaceId: "ws-1", organizationId: "org-1" }] } }),
  listEnterpriseProviders: vi.fn(),
}));
vi.mock("../../lib/http-api", () => ({ getSandboxRuntimeOptions: vi.fn() }));
vi.mock("../../lib/autopilot/queries", () => ({
  useBindManagedAgentIM: () => ({ mutateAsync: mutations.bind }),
  useSetManagedAgentIMState: () => ({ mutateAsync: mutations.setState }),
  useUnbindManagedAgentIM: () => ({ mutateAsync: mutations.unbind }),
}));
vi.mock("../product/resource-openapi-keys-summary", () => ({ ResourceOpenApiKeysSummary: () => <div data-testid="keys-summary" /> }));

let client: QueryClient;
const draft = {
  id: "agent-1", workspaceId: "ws-1", name: "Demo Agent", description: "", systemPrompt: "",
  channels: { openApiEnabled: true }, memory: { extractSharedInsights: false },
} as unknown as AutopilotManagedAgent;
const boundDraft = {
  ...draft,
  channels: { ...draft.channels, imBindings: [{ provider: "feishu", enabled: true, botName: "Support", appId: "cli-1", health: "ready" }] },
} as AutopilotManagedAgent;

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(listEnterpriseProviders).mockResolvedValue([]);
  vi.mocked(getSandboxRuntimeOptions).mockResolvedValue({ images: [] } as never);
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
});
afterEach(() => { cleanup(); client.clear(); });

function renderForm(options: { agent?: AutopilotManagedAgent; dirty?: boolean; detail?: boolean; onSaveDraft?: () => void } = {}) {
  const onPatch = vi.fn((_patch: Partial<AutopilotManagedAgent>) => {});
  const onAgentUpdated = vi.fn((_agent: AutopilotManagedAgent) => {});
  const onBusyChange = vi.fn((_busy: boolean) => {});
  const result = render(<QueryClientProvider client={client}><MemoryRouter>
    <ManagedAgentStepDeploy workspaceId="ws-1" draft={options.agent ?? draft} environments={[]} onPatch={onPatch}
      onAgentUpdated={onAgentUpdated} onOpenEnvironmentDialog={vi.fn()}
      detail={options.detail ? { dirty: options.dirty ?? false, onBusyChange, onSaveDraft: options.onSaveDraft } : undefined} />
  </MemoryRouter></QueryClientProvider>);
  return { ...result, onPatch, onAgentUpdated, onBusyChange };
}

describe("ManagedAgentStepDeploy", () => {
  it("keeps creation endpoint copy feedback tied to clipboard success", async () => {
    const user = userEvent.setup();
    vi.mocked(clipboard.copyTextToClipboard).mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    renderForm();
    const copyButtons = await screen.findAllByRole("button", { name: "复制" });
    await user.click(copyButtons[0]!);
    await waitFor(() => expect(clipboard.copyTextToClipboard).toHaveBeenCalledTimes(1));
    expect(screen.queryByRole("button", { name: "已复制" })).toBeNull();
    await user.click(copyButtons[0]!);
    expect(await screen.findByRole("button", { name: "已复制" })).toBeTruthy();
  });

  it("opens OpenAPI settings with endpoints, examples and keys while runtime remains editable", async () => {
    const user = userEvent.setup();
    const { onPatch } = renderForm({ detail: true });
    expect(screen.queryByTestId("keys-summary")).toBeNull();
    await user.click(screen.getByRole("switch", { name: "提取团队共享记忆洞察" }));
    expect(onPatch).toHaveBeenCalledWith({ memory: { extractSharedInsights: true } });
    await user.click(screen.getByRole("button", { name: "配置 OpenAPI" }));
    const dialog = screen.getByRole("dialog", { name: "OpenAPI 配置" });
    expect(within(dialog).getByTestId("keys-summary")).toBeTruthy();
    expect(within(dialog).getAllByRole("button", { name: "复制" })).toHaveLength(2);
    await user.click(within(dialog).getByRole("switch", { name: "启用 OpenAPI Session 接入" }));
    expect(onPatch).toHaveBeenCalledWith({ channels: { openApiEnabled: false } });
    await user.click(within(dialog).getByRole("button", { name: "查看接入代码示例" }));
    const examples = screen.getByRole("dialog", { name: "OpenAPI 接入代码示例" });
    expect(within(examples).getByText(/agents\/sessions/)).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "OpenAPI 接入代码示例" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "OpenAPI 配置" })).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "OpenAPI 配置" })).toBeNull();
  });

  it("shows all available channels and clears unsent credentials when the dialog closes", async () => {
    const user = userEvent.setup();
    vi.mocked(listEnterpriseProviders).mockResolvedValue([
      { id: "feishu", name: "飞书", enabled: true }, { id: "slack", name: "Slack", enabled: true },
    ]);
    renderForm({ agent: boundDraft, detail: true, dirty: true });
    await screen.findByRole("button", { name: "配置 Slack" });
    await user.click(screen.getByRole("button", { name: "配置 飞书" }));
    const dialog = screen.getByRole("dialog", { name: "飞书 配置" });
    expect(within(dialog).getByText(/请先保存草稿/)).toBeTruthy();
    expect((within(dialog).getByRole("switch", { name: "启用该 IM 机器人通道" }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(dialog).getByRole("button", { name: "解绑通道" }) as HTMLButtonElement).disabled).toBe(true);
    expect((within(dialog).getByRole("button", { name: "校验并绑定通道" }) as HTMLButtonElement).disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("App Secret"), "private-secret");
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "配置 飞书" }));
    expect((within(screen.getByRole("dialog", { name: "飞书 配置" })).getByLabelText("App Secret") as HTMLInputElement).value).toBe("");
    expect(mutations.bind).not.toHaveBeenCalled();
    expect(mutations.setState).not.toHaveBeenCalled();
    expect(mutations.unbind).not.toHaveBeenCalled();
  });

  it("keeps IM version configuration and sends the selected platform credentials", async () => {
    const user = userEvent.setup();
    vi.mocked(listEnterpriseProviders).mockResolvedValue([{ id: "feishu", name: "飞书", enabled: true }]);
    mutations.bind.mockResolvedValueOnce(boundDraft);
    const { onPatch, onAgentUpdated, onBusyChange } = renderForm({ agent: boundDraft, detail: true });
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    const dialog = screen.getByRole("dialog", { name: "飞书 配置" });
    await user.click(within(dialog).getByRole("combobox", { name: "IM 生效版本模式" }));
    await user.click(screen.getByRole("option", { name: "固定锁定版本号" }));
    expect(onPatch).toHaveBeenCalledWith({ channels: { ...boundDraft.channels, imVersionMode: "pinned", imPinnedVersion: 1 } });
    await user.type(within(dialog).getByLabelText("App Secret"), "fresh-secret");
    await user.click(within(dialog).getByRole("button", { name: "校验并绑定通道" }));
    expect(mutations.bind).toHaveBeenCalledWith({
      agentId: "agent-1", input: { provider: "feishu", botName: "Support", credentials: { appId: "cli-1", appSecret: "fresh-secret" } },
    });
    await waitFor(() => expect(onAgentUpdated).toHaveBeenCalledWith(boundDraft));
    expect(onBusyChange.mock.calls).toEqual([[true], [false]]);
    expect((within(dialog).getByLabelText("App Secret") as HTMLInputElement).value).toBe("");
  });

  it.each([
    { current: 7, published: 4, expected: 7 },
    { current: undefined, published: 4, expected: 4 },
    { current: -1, published: undefined, expected: 1 },
  ])("selects a valid pinned version from the draft or published version", async ({ current, published, expected }) => {
    const user = userEvent.setup();
    const agent = { ...boundDraft, publishedVersion: published, channels: { ...boundDraft.channels, imPinnedVersion: current } };
    const { onPatch } = renderForm({ agent, detail: true });
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    await user.click(screen.getByRole("combobox", { name: "IM 生效版本模式" }));
    await user.click(screen.getByRole("option", { name: "固定锁定版本号" }));
    expect(onPatch).toHaveBeenCalledWith({ channels: { ...agent.channels, imVersionMode: "pinned", imPinnedVersion: expected } });
  });

  it("rejects non-positive and fractional version input", async () => {
    const user = userEvent.setup();
    const agent = { ...boundDraft, channels: { ...boundDraft.channels, imVersionMode: "pinned" as const, imPinnedVersion: 2 } };
    const { onPatch } = renderForm({ agent, detail: true });
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    const input = screen.getByLabelText("锁定版本号") as HTMLInputElement;
    fireEvent.change(input, { target: { value: "-3" } });
    fireEvent.change(input, { target: { value: "1.5" } });
    fireEvent.change(input, { target: { value: "0" } });
    expect(onPatch).not.toHaveBeenCalled();
    expect(input.value).toBe("2");
    fireEvent.change(input, { target: { value: "5" } });
    expect(onPatch).toHaveBeenCalledWith({ channels: { ...agent.channels, imPinnedVersion: 5 } });
  });

  it("permits disabling and unbinding but blocks binding and enabling when the organization status is unavailable", async () => {
    const user = userEvent.setup();
    vi.mocked(listEnterpriseProviders).mockRejectedValue(new Error("unavailable"));
    mutations.setState.mockResolvedValueOnce(boundDraft);
    renderForm({ agent: boundDraft, detail: true });
    await screen.findByRole("alert");
    await user.click(screen.getByRole("button", { name: "配置 飞书" }));
    expect((screen.getByRole("button", { name: "校验并绑定通道" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "解绑通道" }) as HTMLButtonElement).disabled).toBe(false);
    const state = screen.getByRole("switch", { name: "启用该 IM 机器人通道" }) as HTMLButtonElement;
    expect(state.disabled).toBe(false);
    await user.click(state);
    expect(mutations.setState).toHaveBeenCalledWith({ agentId: "agent-1", provider: "feishu", enabled: false });
    expect(mutations.bind).not.toHaveBeenCalled();
  });

  it("blocks a disabled IM binding from being enabled when the directory is unavailable", async () => {
    const user = userEvent.setup();
    const disabled = { ...boundDraft, channels: { ...boundDraft.channels, imBindings: [{ ...boundDraft.channels.imBindings![0]!, enabled: false }] } };
    vi.mocked(listEnterpriseProviders).mockRejectedValue(new Error("unavailable"));
    renderForm({ agent: disabled, detail: true });
    await screen.findByRole("alert");
    await user.click(screen.getByRole("button", { name: "配置 飞书" }));
    expect((screen.getByRole("switch", { name: "启用该 IM 机器人通道" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "校验并绑定通道" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "解绑通道" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("blocks an open form when a provider becomes unavailable after refresh", async () => {
    const user = userEvent.setup();
    vi.mocked(listEnterpriseProviders).mockResolvedValueOnce([{ id: "feishu", name: "飞书", enabled: true }]);
    renderForm({ agent: boundDraft, detail: true });
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    const bind = screen.getByRole("button", { name: "校验并绑定通道" }) as HTMLButtonElement;
    await waitFor(() => expect(bind.disabled).toBe(false));
    let finishRefresh!: (value: { id: "feishu"; name: string; enabled: boolean }[]) => void;
    vi.mocked(listEnterpriseProviders).mockReturnValueOnce(new Promise((resolve) => { finishRefresh = resolve; }));
    act(() => { void client.refetchQueries({ queryKey: ["enterprise-providers", "org-1"] }); });
    await waitFor(() => expect(bind.disabled).toBe(true));
    await act(async () => finishRefresh([{ id: "feishu", name: "飞书", enabled: false }]));
    expect(bind.disabled).toBe(true);
    await user.click(bind);
    expect(mutations.bind).not.toHaveBeenCalled();
  });

  it("retries provider loading without hiding existing bindings", async () => {
    const user = userEvent.setup();
    vi.mocked(listEnterpriseProviders).mockRejectedValueOnce(new Error("unavailable"))
      .mockResolvedValueOnce([{ id: "slack", name: "Slack", enabled: true }]);
    renderForm({ agent: boundDraft, detail: true });
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByRole("button", { name: "配置 飞书" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("button", { name: "配置 Slack" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "配置 飞书" })).toBeTruthy();
  });

  it("requires unbind confirmation, locks the parent during the request, and keeps failures retryable", async () => {
    const user = userEvent.setup();
    vi.mocked(listEnterpriseProviders).mockResolvedValue([{ id: "feishu", name: "飞书", enabled: true }]);
    let rejectFirst!: (error: Error) => void;
    let resolveSecond!: (agent: AutopilotManagedAgent) => void;
    mutations.unbind.mockReturnValueOnce(new Promise((_resolve, reject) => { rejectFirst = reject; }))
      .mockReturnValueOnce(new Promise((resolve) => { resolveSecond = resolve; }));
    const { onAgentUpdated, onBusyChange } = renderForm({ agent: boundDraft, detail: true });
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    await user.click(screen.getByRole("button", { name: "解绑通道" }));
    expect(mutations.unbind).not.toHaveBeenCalled();
    const confirmation = screen.getByRole("alertdialog", { name: "解绑 飞书" });
    await user.click(within(confirmation).getByRole("button", { name: "确认解绑" }));
    expect(mutations.unbind).toHaveBeenCalledWith({ agentId: "agent-1", provider: "feishu" });
    expect(onBusyChange).toHaveBeenLastCalledWith(true);
    expect((within(confirmation).getByRole("button", { name: "确认解绑" }) as HTMLButtonElement).disabled).toBe(true);
    await act(async () => rejectFirst(new Error("unavailable")));
    expect(onBusyChange).toHaveBeenLastCalledWith(false);
    expect(within(confirmation).getByRole("alert")).toBeTruthy();
    await user.click(within(confirmation).getByRole("button", { name: "确认解绑" }));
    await act(async () => resolveSecond(draft));
    expect(onAgentUpdated).toHaveBeenCalledWith(draft);
    expect(onBusyChange).toHaveBeenLastCalledWith(false);
    expect(screen.queryByRole("alertdialog", { name: "解绑 飞书" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "飞书 配置" })).toBeTruthy();
  });

  it("closes an organization-disabled platform after unbinding", async () => {
    const user = userEvent.setup();
    mutations.unbind.mockResolvedValueOnce(draft);
    renderForm({ agent: boundDraft, detail: true });
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    await user.click(screen.getByRole("button", { name: "解绑通道" }));
    await user.click(screen.getByRole("button", { name: "确认解绑" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "飞书 配置" })).toBeNull());
  });

  it("releases parent busy state on unmount and ignores a late result", async () => {
    const user = userEvent.setup();
    vi.mocked(listEnterpriseProviders).mockResolvedValue([{ id: "feishu", name: "飞书", enabled: true }]);
    let resolveRequest!: (agent: AutopilotManagedAgent) => void;
    mutations.bind.mockReturnValueOnce(new Promise((resolve) => { resolveRequest = resolve; }));
    const { unmount, onBusyChange, onAgentUpdated } = renderForm({ agent: boundDraft, detail: true });
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    await waitFor(() => expect((screen.getByRole("button", { name: "校验并绑定通道" }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole("button", { name: "校验并绑定通道" }));
    expect(onBusyChange).toHaveBeenLastCalledWith(true);
    unmount();
    expect(onBusyChange).toHaveBeenLastCalledWith(false);
    await act(async () => resolveRequest(draft));
    expect(onAgentUpdated).not.toHaveBeenCalled();
    expect(onBusyChange).toHaveBeenCalledTimes(2);
  });

  it("offers inline draft save when dirty in detail dialog and warns non-Lark channels about OBO MCPs", async () => {
    const user = userEvent.setup();
    const onSaveDraft = vi.fn();
    vi.mocked(listEnterpriseProviders).mockResolvedValue([
      { id: "feishu", name: "飞书", enabled: true },
      { id: "slack", name: "Slack", enabled: true },
    ]);
    const agentWithObo = {
      ...boundDraft,
      mcpBindings: [{ mcpId: "mcp/asset-1@1.0.0", credentialMode: "obo" as const, toolPolicies: {} }],
    };
    renderForm({ agent: agentWithObo, detail: true, dirty: true, onSaveDraft });
    await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
    const feishuDialog = screen.getByRole("dialog", { name: "飞书 配置" });
    expect(within(feishuDialog).queryByText(/仅飞书\/Lark 渠道支持个人身份映射/)).toBeNull();
    const saveBtn = within(feishuDialog).getByRole("button", { name: "保存草稿" });
    await user.click(saveBtn);
    expect(onSaveDraft).toHaveBeenCalledTimes(1);
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: "配置 Slack" }));
    const slackDialog = screen.getByRole("dialog", { name: "Slack 配置" });
    expect(within(slackDialog).getByText(/需在「设置 → 企业连接」开启对应渠道的企业登录并由用户完成账号绑定/)).toBeTruthy();
  });
});
