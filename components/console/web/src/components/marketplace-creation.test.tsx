// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MarketplaceCreationProvider, useMarketplaceCreation } from "./marketplace-creation-context";
import { MarketplaceCreationEditor } from "./marketplace-creation-editor";
import { GlobalAssistant } from "./global-assistant";
import { withAssistantMessageContext, type AssistantMessageContext } from "../lib/assistant-message-context";
import type { EmbeddedAssistant } from "../pages/workspace-chat-page";
import type { ChatConversationDetail } from "../lib/types";
import * as api from "../lib/http-api";
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), listChatConversations: vi.fn(), getChatConversation: vi.fn(), getSkillDraft: vi.fn(), createPlatformSkillDraft: vi.fn(), saveSkillDraftFile: vi.fn(), saveSkillDraft: vi.fn(), createMarketplaceAssetDraft: vi.fn() }));
// 本组验证真实上下文、全局助手和草稿组合；完整聊天由 production 浏览器在 HTTP 替身下验证。
vi.mock("../pages/workspace-chat-page", () => ({ WorkspaceChatPage: ({ assistant }: { assistant: EmbeddedAssistant }) => <><output data-testid="context">{JSON.stringify(assistant.context)}</output><button onClick={() => assistant.onParamsChange(new URLSearchParams({ mode: "assistant", conversation: "creation-chat" }))}>绑定测试会话</button></> }));
const identity = { userId: "u", displayName: "成员", platformRole: "member", workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] };
const skill = '---\nname: review\ndescription: 审查变更\n---\n\n# 审查\n按证据输出。';
const draft = { capabilityId: "skill-1", name: "review", displayName: "review", scope: "workspace_private" as const, revision: 1, files: [] };
let client: QueryClient;
beforeEach(() => {
  vi.resetAllMocks();window.localStorage.clear();client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData(["auth", "me"], identity);vi.mocked(api.getCurrentIdentity).mockResolvedValue(identity as never);vi.mocked(api.listChatConversations).mockResolvedValue([]);
  vi.mocked(api.createPlatformSkillDraft).mockResolvedValue(draft);vi.mocked(api.getSkillDraft).mockResolvedValue(draft);vi.mocked(api.saveSkillDraftFile).mockResolvedValue({ ...draft, revision: 2 });vi.mocked(api.saveSkillDraft).mockResolvedValue({ ...draft, revision: 3 });vi.mocked(api.createMarketplaceAssetDraft).mockResolvedValue({ id: "asset-1", name: "review" } as never);
});
afterEach(() => { cleanup();client.clear(); });
function Harness({ kind }: { kind: "skill" | "flow" | "worknode" }) {
  const creation = useMarketplaceCreation();const navigate = useNavigate();
  return <><button onClick={() => creation?.start({ kind, scope: "workspace", workspaceId: "ws" })}>开始创建</button><button onClick={() => navigate("/w/ws/settings")}>离开页面</button>{creation?.task && <MarketplaceCreationEditor />}<GlobalAssistant workspaceId="ws" userId="u" onPinnedChange={() => undefined} /></>;
}
async function start(kind: "skill" | "flow" | "worknode" = "skill") {
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/ws/marketplace?type=${kind}`]}><MarketplaceCreationProvider userId="u" workspaceId="ws"><Harness kind={kind} /></MarketplaceCreationProvider></MemoryRouter></QueryClientProvider>);
  fireEvent.click(screen.getByRole("button", { name: "开始创建" }));await screen.findByRole("button", { name: "绑定测试会话" });fireEvent.click(screen.getByRole("button", { name: "绑定测试会话" }));
}
function context() { return JSON.parse(screen.getByTestId("context").textContent!) as AssistantMessageContext; }
async function candidate(source: string, frozen = context(), status = "succeeded", id = "turn-1", messageId = `user-${id}`) {
  const detail = { conversation: { id: "creation-chat" }, turns: [{ id, messageId, status }], messages: [{ id: messageId, role: "user", text: withAssistantMessageContext("请调整", frozen) }, { id: `reply-${id}`, role: "assistant", turnId: id, text: `\`\`\`\`fusion-field-draft\n${source}\n\`\`\`\`` }] } as ChatConversationDetail;
  await act(async () => { client.setQueryData(["chat", "ws", "creation-chat"], detail); });
}
const confirm = (kind = "Skill") => screen.getByRole("button", { name: `确认创建 ${kind}` });
describe("Marketplace chat creation", () => {
  it("真实助手接收可编辑 Skill，确认前无写入，创建采用人工修改后的内容", async () => {
    await start();expect(api.getCurrentIdentity).not.toHaveBeenCalled();expect(context().authoring?.instruction).toContain("不调用修改资源");expect(context().page?.view.scope).toBe("workspace");expect(confirm().hasAttribute("disabled")).toBe(true);
    await candidate(skill);await screen.findByRole("textbox", { name: "SKILL.md" });expect(api.createPlatformSkillDraft).not.toHaveBeenCalled();
    fireEvent.change(screen.getByRole("textbox", { name: "SKILL.md" }), { target: { value: skill + "\n人工补充。" } });fireEvent.click(confirm());await screen.findAllByText("已创建 review");
    expect(api.createPlatformSkillDraft).toHaveBeenCalledTimes(1);expect(api.saveSkillDraft).toHaveBeenCalledTimes(1);
    expect(new TextDecoder().decode(Uint8Array.from(atob(vi.mocked(api.saveSkillDraftFile).mock.calls[0][0].dataBase64), c => c.charCodeAt(0)))).toContain("人工补充。");
  });
  it("进入 Stage 2 后清空源码编辑器不卸载表单并禁用确认创建", async () => {
    await start();
    await candidate(skill);
    const editor = await screen.findByRole("textbox", { name: "SKILL.md" });
    fireEvent.change(editor, { target: { value: "" } });
    expect((screen.getByRole("textbox", { name: "SKILL.md" }) as HTMLTextAreaElement).value).toBe("");
    const buttons = screen.getAllByRole("button", { name: "确认创建 Skill" });
    expect(buttons.length).toBeGreaterThan(0);
    expect(buttons.every(button => button.hasAttribute("disabled"))).toBe(true);
  });
  it("失败后重试共用原请求消息，无 turnId 的用户消息仍能定位并回填", async () => {
    await start();const frozen = context();
    await candidate(skill, frozen, "failed", "failed-turn", "original-request");
    expect(screen.queryByRole("textbox", { name: "SKILL.md" })).toBeNull();
    await candidate(skill, frozen, "succeeded", "retry-turn", "original-request");
    expect((await screen.findByRole("textbox", { name: "SKILL.md" }) as HTMLTextAreaElement).value).toBe(skill);
    expect(confirm().hasAttribute("disabled")).toBe(false);expect(api.createPlatformSkillDraft).not.toHaveBeenCalled();
  });
  it("员工引用的 Task Node 可编辑并确认创建，不要求内嵌 Prompt", async () => {
    await start("worknode");
    await candidate('apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata: {name: review}\nspec:\n  employee: {id: employee-a}\n  unitGate: test');
    await screen.findByRole("textbox", { name: "WorkNode.yaml" });
    expect(confirm("Task Node").hasAttribute("disabled")).toBe(false);fireEvent.click(confirm("Task Node"));
    await screen.findAllByText("已创建 review");
    expect(api.createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ kind: "worknode", content: expect.objectContaining({ spec: { employee: { id: "employee-a" }, unitGate: "test" } }) }));
  });
  it("关闭恢复草稿，成功后再发起不会沿用旧创建状态", async () => {
    await start();await candidate(skill);await screen.findByRole("textbox", { name: "SKILL.md" });fireEvent.change(screen.getByRole("textbox", { name: "SKILL.md" }), { target: { value: skill + "\n关闭前人工修改" } });fireEvent.click(screen.getByRole("button", { name: "关闭助手" }));fireEvent.click(screen.getByRole("button", { name: "打开页面助手" }));
    expect((screen.getByRole("textbox", { name: "SKILL.md" }) as HTMLTextAreaElement).value).toContain("关闭前人工修改");expect(confirm().hasAttribute("disabled")).toBe(false);fireEvent.click(confirm());await screen.findAllByText("已创建 review");fireEvent.click(screen.getByRole("button", { name: "开始创建" }));
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "SKILL.md" })).toBeNull());expect(confirm().hasAttribute("disabled")).toBe(true);
  });
  it("迟到建议保留人工编辑，明确审阅替换后才采用", async () => {
    await start();await candidate(skill);await screen.findByRole("textbox", { name: "SKILL.md" });const frozen = context();fireEvent.change(screen.getByRole("textbox", { name: "SKILL.md" }), { target: { value: skill + "\n手工内容" } });await candidate(skill + "\n新建议", frozen, "succeeded", "turn-2");
    expect((screen.getByRole("textbox", { name: "SKILL.md" }) as HTMLTextAreaElement).value).toContain("手工内容");await screen.findByRole("button", { name: "查看助手建议" });expect(confirm().hasAttribute("disabled")).toBe(true);fireEvent.click(screen.getByRole("button", { name: "查看助手建议" }));fireEvent.click(within(screen.getByRole("dialog", { name: "查看助手建议" })).getByRole("button", { name: "用此建议替换草稿" }));
    await waitFor(() => expect((screen.getByRole("textbox", { name: "SKILL.md" }) as HTMLTextAreaElement).value).toContain("新建议"));
  });
  it("文件保存失败保留真实创建回执，重试不新建第二个资源", async () => {
    vi.mocked(api.saveSkillDraftFile).mockRejectedValueOnce(new Error("file failure"));await start();await candidate(skill);await screen.findByRole("textbox", { name: "SKILL.md" });fireEvent.click(confirm());await screen.findByText("Skill 已建立，保存结果尚未确认；重试会核对版本并继续保存。");fireEvent.click(confirm());await screen.findAllByText("已创建 review");expect(api.createPlatformSkillDraft).toHaveBeenCalledTimes(1);expect(api.saveSkillDraftFile).toHaveBeenCalledTimes(2);
  });
  it.each(["flow", "worknode"] as const)("%s 在真实助手与主区编辑器创建市场定义", async kind => {
    await start(kind);const source = `apiVersion: fusion.io/v1alpha1\nkind: ${kind === "flow" ? "Flow" : "WorkNode"}\nmetadata:\n  name: review\nspec:\n  title: 审查\n${kind === "flow" ? '  worknodes: []' : '  prompt: 检查变更'}`;await candidate(source);await screen.findByRole("textbox", { name: `${kind === "flow" ? "Flow" : "WorkNode"}.yaml` });fireEvent.click(confirm(kind === "flow" ? "Task Flow" : "Task Node"));await screen.findAllByText("已创建 review");expect(api.createMarketplaceAssetDraft).toHaveBeenCalledWith(expect.objectContaining({ kind, scope: "workspace", workspaceId: "ws" }));
  });
  it("失败轮次、不同请求和离开页面后的旧建议都不可采用", async () => {
    await start();const frozen = context();await candidate(skill, frozen, "failed");expect(screen.queryByRole("textbox", { name: "SKILL.md" })).toBeNull();await candidate(skill, { ...frozen, authoring: { ...frozen.authoring!, requestId: "other" } }, "succeeded", "turn-2");expect(screen.queryByRole("textbox", { name: "SKILL.md" })).toBeNull();fireEvent.click(screen.getByRole("button", { name: "离开页面" }));await candidate(skill, frozen, "succeeded", "turn-3");expect(screen.queryByRole("textbox", { name: "SKILL.md" })).toBeNull();expect(api.createPlatformSkillDraft).not.toHaveBeenCalled();
  });
  it("点击表单自己创建后，支持从 Stage 2 切回 Assistant 对话创建并保留已编辑草稿", async () => {
    const user = userEvent.setup();
    await start();
    await user.click(await screen.findByRole("tab", { name: "表单自己创建" }));
    await waitFor(() => expect(screen.getByRole("textbox", { name: "SKILL.md" })).toBeTruthy());
    await user.click(await screen.findByRole("tab", { name: "Assistant 对话创建" }));
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "SKILL.md" })).toBeNull());

    await user.click(await screen.findByRole("tab", { name: "表单自己创建" }));
    const editor = await screen.findByRole("textbox", { name: "SKILL.md" });
    expect(screen.getByRole("tab", { name: "表单自己创建" }).getAttribute("aria-selected")).toBe("true");
    fireEvent.change(editor, { target: { value: skill + "\n手工修改" } });
    await user.click(screen.getByRole("tab", { name: "Assistant 对话创建" }));
    expect((screen.getByRole("textbox", { name: "SKILL.md" }) as HTMLTextAreaElement).value).toContain("手工修改");
    await waitFor(() => expect(screen.getByRole("tab", { name: "Assistant 对话创建" }).getAttribute("aria-selected")).toBe("true"));
    await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
    await waitFor(() => expect(screen.getByRole("tab", { name: "表单自己创建" }).getAttribute("aria-selected")).toBe("true"));
  });
});
