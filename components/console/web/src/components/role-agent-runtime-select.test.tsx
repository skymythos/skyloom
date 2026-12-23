// @vitest-environment jsdom
import { useState } from "react";
import { render, screen, waitFor, cleanup } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { listAgentRuntimeCatalog, listChatModels } from "../lib/http-api";
import type { AgentRuntimeDescriptor } from "../lib/types";
import { RoleAgentRuntimeSelect } from "./role-agent-runtime-select";

vi.mock("../lib/http-api", () => ({
  listAgentRuntimeCatalog: vi.fn(),
  listChatModels: vi.fn(),
}));

const runtimes: AgentRuntimeDescriptor[] = [
  { runtimeId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", adapterPackage: "codex-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Codex", agentVersion: "1", modelProtocols: ["openai-responses"] },
  { runtimeId: "pi", requiresTokenCapacities: true, displayName: "Pi + SoL-Pi", adapterPackage: "pi-acp", adapterVersion: "1", acpProtocolVersion: 1, agentName: "Pi", agentVersion: "0.84.2", modelProtocols: ["openai-responses", "anthropic-messages", "openai-chat-completions"] },
];

it("仅从共享运行时目录提供 Pi，并按所选运行时读取兼容模型", async () => {
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue(runtimes);
  vi.mocked(listChatModels).mockImplementation(async (_workspace, _type, runtime) => ({
    models: runtime === "pi" ? [{ modelRef: { gatewayId: "gateway", model: "pi-model" }, displayName: "Pi 模型" }] : [],
  }));
  const onChange = vi.fn();
  const user = userEvent.setup();
  render(<RoleAgentRuntimeSelect workspaceId="workspace" onChange={onChange} />);
  await waitFor(() => expect(listAgentRuntimeCatalog).toHaveBeenCalledWith("workspace"));
  await user.click(screen.getByRole("combobox", { name: "成员运行时" }));
  await user.click(await screen.findByRole("option", { name: "Pi" }));
  await waitFor(() => expect(listChatModels).toHaveBeenCalledWith("workspace", "agent_session", "pi"));
  await user.click(screen.getByRole("combobox", { name: "成员模型" }));
  await user.click(await screen.findByRole("option", { name: "Pi 模型" }));
  expect(onChange).toHaveBeenLastCalledWith({ runtimeId: "pi", gatewayId: "gateway", model: "pi-model" });
});

it("目录读取失败时不伪造可选 CLI，并提供重试", async () => {
  vi.mocked(listAgentRuntimeCatalog).mockRejectedValue(new Error("offline"));
  render(<RoleAgentRuntimeSelect workspaceId="workspace" onChange={() => {}} />);
  expect(await screen.findByRole("button", { name: "重试运行时列表" })).toBeTruthy();
  expect(screen.queryByRole("option", { name: /Codex|Claude|Pi/ })).toBeNull();
});


afterEach(() => { cleanup(); vi.clearAllMocks(); });

const suggestion = { runtimeId: "pi", gatewayId: "gateway", model: "pi-model" };
function SuggestedFixture() {
  const [value, setValue] = useState<typeof suggestion>();
  return <><RoleAgentRuntimeSelect workspaceId="workspace" recommended={suggestion} value={value} onChange={setValue} /><output data-testid="binding">{JSON.stringify(value)}</output></>;
}

it("采用角色的 CLI 与兼容模型建议，默认摘要并支持键盘展开调整", async () => {
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue(runtimes);
  vi.mocked(listChatModels).mockResolvedValue({ models: [{ modelRef: suggestion, displayName: "推荐模型" }] });
  const user = userEvent.setup();
  render(<SuggestedFixture />);
  const adjust = await screen.findByRole("button", { name: "调整" });
  expect(screen.getByTestId("binding").textContent).toBe(JSON.stringify(suggestion));
  expect(screen.queryByRole("combobox", { name: "成员模型" })).toBeNull();
  expect(listChatModels).toHaveBeenCalledWith("workspace", "agent_session", "pi");
  adjust.focus();
  await user.keyboard("{Enter}");
  expect(screen.getByRole("combobox", { name: "成员运行时" }).textContent).toContain("Pi");
  expect(screen.getByRole("button", { name: "收起" }).getAttribute("aria-expanded")).toBe("true");
});

it("失效建议不采用列表首项或平台默认模型，明确要求调整", async () => {
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue(runtimes);
  vi.mocked(listChatModels).mockResolvedValue({ models: [{ modelRef: { gatewayId: "gateway", model: "other" }, displayName: "其他模型" }], defaultModelRef: { gatewayId: "gateway", model: "other" } });
  const onChange = vi.fn();
  render(<RoleAgentRuntimeSelect workspaceId="workspace" recommended={suggestion} onChange={onChange} />);
  expect(await screen.findByText("角色建议的运行时或模型当前不可用，请调整后加入。")).toBeTruthy();
  expect(onChange).not.toHaveBeenCalled();
});

it("手动切换 CLI 后不重新套用原建议", async () => {
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue(runtimes);
  vi.mocked(listChatModels).mockImplementation(async (_w, _t, runtime) => ({ models: [{ modelRef: { gatewayId: "gateway", model: runtime === "pi" ? "pi-model" : "codex-model" }, displayName: "兼容模型" }] }));
  const user = userEvent.setup(); render(<SuggestedFixture />);
  await user.click(await screen.findByRole("button", { name: "调整" }));
  await user.click(screen.getByRole("combobox", { name: "成员运行时" }));
  await user.click(screen.getByRole("option", { name: "Codex" }));
  await waitFor(() => expect(listChatModels).toHaveBeenLastCalledWith("workspace", "agent_session", "codex"));
  expect(screen.getByTestId("binding").textContent).toBe("");
  await user.click(screen.getByRole("combobox", { name: "成员模型" }));
  await user.click(await screen.findByRole("option", { name: "兼容模型" }));
  expect(JSON.parse(screen.getByTestId("binding").textContent!)).toEqual({ runtimeId: "codex", gatewayId: "gateway", model: "codex-model" });
});

const multiple = [suggestion, { runtimeId: "codex", gatewayId: "gateway", model: "codex-model" }, { ...suggestion, model: "pi-fast" }];
function MultipleFixture({ options = multiple }: { options?: typeof multiple }) {
  const [value, setValue] = useState<typeof suggestion>();
  return <><RoleAgentRuntimeSelect workspaceId="workspace" recommendations={options} value={value} onChange={setValue} /><output data-testid="multiple-binding">{JSON.stringify(value)}</output></>;
}

it("多组建议默认采用第一项，并可切换到其他 CLI 和同 CLI 的不同模型", async () => {
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue(runtimes);
  vi.mocked(listChatModels).mockImplementation(async (_w, _t, runtime) => ({ models: multiple.filter(item => item.runtimeId === runtime).map(item => ({ modelRef: item, displayName: item.model })) }));
  const user = userEvent.setup(); render(<MultipleFixture />);
  await user.click(await screen.findByRole("button", { name: "调整" }));
  const saved = () => JSON.parse(screen.getByTestId("multiple-binding").textContent!);
  expect(saved()).toEqual(multiple[0]);
  await user.click(screen.getByRole("combobox", { name: "推荐运行配置" }));
  await user.click(screen.getByRole("option", { name: "Codex CLI · codex-model" }));
  await waitFor(() => expect(saved()).toEqual(multiple[1]));
  await user.click(screen.getByRole("combobox", { name: "推荐运行配置" }));
  await user.click(screen.getByRole("option", { name: "Pi + SoL-Pi · pi-fast" }));
  await waitFor(() => expect(saved()).toEqual(multiple[2]));
  await user.click(screen.getByRole("combobox", { name: "推荐运行配置" }));
  await user.click(screen.getByRole("option", { name: "Pi + SoL-Pi · pi-model（默认）" }));
  await waitFor(() => expect(saved()).toEqual(multiple[0]));
});

it("默认失效不自动采用另一项，显式选择有效备选后才产生绑定", async () => {
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue(runtimes);
  vi.mocked(listChatModels).mockResolvedValue({ models: [{ modelRef: multiple[2], displayName: "pi-fast" }] });
  const user = userEvent.setup(); render(<MultipleFixture options={[multiple[0], multiple[2]]} />);
  expect(await screen.findByText("角色建议的运行时或模型当前不可用，请调整后加入。")).toBeTruthy();
  expect(screen.getByTestId("multiple-binding").textContent).toBe("");
  await user.click(screen.getByRole("combobox", { name: "推荐运行配置" }));
  await user.click(screen.getByRole("option", { name: "Pi + SoL-Pi · pi-fast" }));
  await waitFor(() => expect(JSON.parse(screen.getByTestId("multiple-binding").textContent!)).toEqual(multiple[2]));
});

it("编辑失效组合后按当前草稿校验，不保留旧建议的失效提示", async () => {
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue(runtimes);
  vi.mocked(listChatModels).mockResolvedValue({ models: [{ modelRef: multiple[2], displayName: "pi-fast" }] });
  function EditFixture() {
    const [value, setValue] = useState<typeof suggestion | undefined>(suggestion);
    return <RoleAgentRuntimeSelect workspaceId="workspace" value={value} recommended={suggestion} onChange={setValue} configuration />;
  }
  const user = userEvent.setup(); render(<EditFixture />);
  expect(await screen.findByText("已配置的助手运行时或模型当前不可用；可更换或清除建议。")).toBeTruthy();
  await user.click(screen.getByRole("combobox", { name: "成员模型" }));
  await user.click(screen.getByRole("option", { name: "pi-fast" }));
  expect(screen.queryByText("已配置的助手运行时或模型当前不可用；可更换或清除建议。")).toBeNull();
});
