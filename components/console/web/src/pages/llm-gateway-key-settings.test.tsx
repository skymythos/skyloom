// @vitest-environment jsdom
import { act, cleanup, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { useLLMGatewayKeySettings } from "./llm-gateway-key-settings";
import { getKeyManagement, saveKeyManagement, verifyKeyManagement } from "../lib/llm-gateway-key-management-api";
vi.mock("../components/use-i18n", () => ({ useI18n: () => ({ t: (key: string) => key }) }));
vi.mock("../lib/llm-gateway-key-management-api", () => ({ getKeyManagement: vi.fn(), saveKeyManagement: vi.fn(), verifyKeyManagement: vi.fn() }));
afterEach(() => { cleanup(); vi.resetAllMocks(); });
it("读取已有配置并保留已存令牌，关闭时无需远端验证", async () => {
  vi.mocked(getKeyManagement).mockResolvedValue({ gatewayId: "g", enabled: true, provider: "openrouter", baseUrl: "https://openrouter.ai/api/v1", configured: true, revision: 4, ready: 1, pending: 0, failed: 0 });
  const hook = renderHook(() => useLLMGatewayKeySettings({ gatewayId: "g", catalogType: "openrouter", existing: true, ownerId: "u" }));
  await waitFor(() => expect(hook.result.current.valid).toBe(true));
  expect(hook.result.current.dirty).toBe(false);
  await act(async () => { await hook.result.current.verify(); });
  expect(verifyKeyManagement).toHaveBeenCalledWith(expect.objectContaining({ gatewayId: "g", token: undefined, expectedRevision: 4 }));
});
it("新网关首次保存后不重置发钥草稿", async () => {
  const hook = renderHook(({ existing }) => useLLMGatewayKeySettings({ gatewayId: "g", catalogType: "openrouter", existing, ownerId: "u" }), { initialProps: { existing: false } });
  hook.rerender({ existing: true });
  expect(getKeyManagement).not.toHaveBeenCalled();
  expect(hook.result.current.valid).toBe(true);
});
it("Auto 类型不展示通用密钥管理表单", () => {
  const hook = renderHook(() => useLLMGatewayKeySettings({ gatewayId: "g", catalogType: "auto", existing: true, ownerId: "u" }));
  expect(hook.result.current.view).toBeNull();
  expect(hook.result.current.dirty).toBe(false);
  expect(saveKeyManagement).not.toHaveBeenCalled();
});

it("ApiGo 自动分配预填管理地址并提示 Workspace ID 获取方式", async () => {
  vi.mocked(verifyKeyManagement).mockResolvedValue({ gatewayId: "g", enabled: true, provider: "apigo", baseUrl: "https://openapi.apigo.ai", scope: "workspace-1", configured: true, revision: 0, ready: 0, pending: 0, failed: 0 });
  let current: ReturnType<typeof useLLMGatewayKeySettings>;
  function Form() {
    current = useLLMGatewayKeySettings({ gatewayId: "g", catalogType: "apigo", existing: false, ownerId: "u" });
    return current.view;
  }
  const user = userEvent.setup();
  render(<Form />);
  const disclosure = screen.getByRole("button", { name: /llmGatewayKeyManagement.title/ });
  expect(disclosure.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("switch")).toBeNull();
  disclosure.focus();
  await user.keyboard("{Enter}");
  expect(screen.getByText("llmGatewayKeyManagement.purposeHint")).toBeTruthy();
  await user.click(screen.getByRole("switch", { name: "llmGatewayKeyManagement.enabled" }));

  expect((screen.getByLabelText("llmGatewayKeyManagement.baseUrl") as HTMLInputElement).value).toBe("https://openapi.apigo.ai");
  const workspaceId = screen.getByLabelText("llmGatewayKeyManagement.workspaceId");
  const guide = screen.getByText("llmGatewayKeyManagement.apigoWorkspaceIdHint");
  expect(document.getElementById(workspaceId.getAttribute("aria-describedby") ?? "")?.contains(guide)).toBe(true);
  const memberId = screen.getByRole("textbox", { name: "llmGatewayKeyManagement.memberId" });
  const memberGuide = document.getElementById(memberId.getAttribute("aria-describedby") ?? "");
  expect(memberGuide?.textContent).toContain("llmGatewayKeyManagement.apigoMemberIdHint");
  expect(memberGuide?.textContent).toContain("llmGatewayKeyManagement.apigoMemberAssignmentHint");
  expect(workspaceId.compareDocumentPosition(memberId) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(memberId.hasAttribute("required")).toBe(false);
  expect(screen.getByText("llmGatewayKeyManagement.apigoTokenHint")).toBeTruthy();
  expect(current!.valid).toBe(false);
  await expect(current!.verify()).rejects.toThrow("llmGatewayKeyManagement.incomplete");
  expect(verifyKeyManagement).not.toHaveBeenCalled();

  await user.type(workspaceId, "workspace-1");
  await user.type(screen.getByLabelText("llmGatewayKeyManagement.token"), "workspace-openapi-key");
  await user.click(disclosure);
  expect(disclosure.getAttribute("aria-expanded")).toBe("false");
  expect(disclosure.textContent).toContain("llmGatewayKeyManagement.on");
  expect(screen.queryByLabelText("llmGatewayKeyManagement.token")).toBeNull();
  expect(current!.enabled).toBe(true);
  expect(current!.valid).toBe(true);
  await user.click(disclosure);
  expect((screen.getByLabelText("llmGatewayKeyManagement.workspaceId") as HTMLInputElement).value).toBe("workspace-1");
  expect((screen.getByLabelText("llmGatewayKeyManagement.token") as HTMLInputElement).value).toBe("workspace-openapi-key");
  await act(async () => { await current!.verify(); });
  expect(verifyKeyManagement).toHaveBeenCalledWith(expect.objectContaining({
    gatewayId: "g",
    provider: "apigo",
    baseUrl: "https://openapi.apigo.ai",
    scope: "workspace-1",
    memberId: undefined,
    token: "workspace-openapi-key",
  }));
});

it("已有 ApiGo 配置使用保存的管理地址", async () => {
  vi.mocked(getKeyManagement).mockResolvedValue({ gatewayId: "g", enabled: true, provider: "apigo", baseUrl: "https://openapi.example.com", scope: "workspace-1", configured: true, revision: 4, ready: 1, pending: 0, failed: 0 });
  const hook = renderHook(() => useLLMGatewayKeySettings({ gatewayId: "g", catalogType: "apigo", existing: true, ownerId: "u" }));
  await waitFor(() => expect(hook.result.current.valid).toBe(true));
  await act(async () => { await hook.result.current.verify(); });
  expect(verifyKeyManagement).toHaveBeenCalledWith(expect.objectContaining({ baseUrl: "https://openapi.example.com", memberId: undefined, token: undefined }));
});

it("修改管理目标时必须重新填写令牌，部分保存失败保留草稿", async () => {
  vi.mocked(getKeyManagement).mockResolvedValue({ gatewayId: "g", enabled: true, provider: "openrouter", baseUrl: "https://openrouter.ai/api/v1", configured: true, revision: 4, ready: 1, pending: 0, failed: 0 });
  vi.mocked(saveKeyManagement).mockRejectedValue(new Error("offline"));
  let current: ReturnType<typeof useLLMGatewayKeySettings>;
  function Form() { current = useLLMGatewayKeySettings({ gatewayId: "g", catalogType: "openrouter", existing: true, ownerId: "u" }); return current.view; }
  const user = userEvent.setup(); render(<Form />);
  await user.click(await screen.findByRole("button", { name: /llmGatewayKeyManagement.title/ }));
  const url = await screen.findByLabelText("llmGatewayKeyManagement.baseUrl");
  await user.clear(url); await user.type(url, "https://other.example");
  expect(current!.valid).toBe(false);
  await user.type(screen.getByLabelText("llmGatewayKeyManagement.token"), "new-token");
  expect(current!.valid).toBe(true);
  await expect(current!.save("g")).rejects.toThrow("offline");
  expect(current!.dirty).toBe(true);
  expect((url as HTMLInputElement).value).toBe("https://other.example");
});
it("自定义协议可在 Console 阅读并下载同一 OpenAPI 文件", async () => {
  function Form() { return useLLMGatewayKeySettings({ gatewayId: "g", catalogType: "custom", existing: false, ownerId: "u" }).view; }
  const user = userEvent.setup(); render(<Form />);
  await user.click(screen.getByRole("button", { name: /llmGatewayKeyManagement.title/ }));
  await user.click(screen.getByRole("switch", { name: "llmGatewayKeyManagement.enabled" }));
  expect(screen.queryByRole("textbox", { name: "llmGatewayKeyManagement.memberId" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "llmGatewayKeyManagement.contract" }));
  const dialog = within(screen.getByRole("dialog", { name: "llmGatewayKeyManagement.contract" }));
  expect(await dialog.findByRole("heading", { name: "管理 API" })).toBeTruthy();
  expect(dialog.getByRole("table").textContent).toContain("POST /credentials/ensure");
  const download = dialog.getByRole("link", { name: "llmGatewayKeyManagement.downloadOpenAPI" });
  expect(download.getAttribute("href")).toBeTruthy();
  expect(download.getAttribute("download")).toBe("llm-gateway-key-management.openapi.yaml");
  expect(dialog.getByRole("link", { name: "OpenAPI" }).getAttribute("href")).toBe(download.getAttribute("href"));
});

it("managed-maas 平台统一推理网关跳过通用密钥管理请求并隐藏表单", () => {
  const hook = renderHook(() => useLLMGatewayKeySettings({ gatewayId: "managed-maas", catalogType: "apigo", existing: true, ownerId: "u" }));
  expect(hook.result.current.view).toBeNull();
  expect(hook.result.current.dirty).toBe(false);
  expect(hook.result.current.enabled).toBe(false);
  expect(getKeyManagement).not.toHaveBeenCalled();
});
