// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { completeChatActionForm, createPlatformSkillDraft, getCurrentIdentity, saveSkillDraft, saveSkillDraftFile } from "../lib/http-api";
import type { ChatActionProposal } from "../lib/types";
import { usePlatformResourceDrafts } from "./use-platform-resource-drafts";
import { PlatformResourceCards, PlatformResourceContextChip, PlatformResourcePanel } from "./platform-resource-workspace";

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async importOriginal => ({ ...await importOriginal<typeof import("../lib/http-api")>(), getCurrentIdentity: mockGetCurrentIdentity, createPlatformSkillDraft: vi.fn(), saveSkillDraftFile: vi.fn(), saveSkillDraft: vi.fn(), completeChatActionForm: vi.fn() }));
const source = "---\nname: incident-review\ndescription: Review incidents\n---\n\nCheck the evidence.\n";
const proposal = (patch: Partial<ChatActionProposal> = {}): ChatActionProposal => ({ id: "origin", kind: "resource.create", workspaceId: "ws", userId: "owner", conversationId: "conversation", turnId: "turn", summary: "Incident reviewer", revision: 1, status: "pending", payload: { resourceKind: "skill", draftId: "origin", baseRevision: 0, scope: "workspace", source }, createdAt: "2026-11-17T00:00:00Z", updatedAt: "2026-11-17T00:00:00Z", ...patch });

function Host({ proposals }: { proposals: ChatActionProposal[] }) {
  const controller = usePlatformResourceDrafts({ userId: "owner", workspaceId: "ws", conversationId: "conversation", enabled: true, proposals, onCompleted: () => {} });
  return <><PlatformResourceContextChip controller={controller} /><PlatformResourceCards workspaceId="ws" controller={controller} onDependency={() => {}} /><PlatformResourcePanel workspaceId="ws" controller={controller} onRegenerate={() => {}} /></>;
}
function mount(proposals: ChatActionProposal[]) {
  const scope = new ClientDraftScope("owner", "ws");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const tree = (items: ChatActionProposal[]) => <QueryClientProvider client={client}><ClientDraftScopeContext value={scope}><MemoryRouter><Host proposals={items} /></MemoryRouter></ClientDraftScopeContext></QueryClientProvider>;
  const view = render(tree(proposals));
  return { ...view, update: (items: ChatActionProposal[]) => view.rerender(tree(items)), scope };
}
beforeEach(() => {
  sessionStorage.clear();
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner" } as never);
});
afterEach(() => { cleanup(); vi.resetAllMocks(); sessionStorage.clear(); });

it("真实侧栏表单与聊天草稿共享人工编辑，新建议待审，关开不丢内容", async () => {
  const view = mount([proposal()]);
  const editor = await screen.findByLabelText("SKILL.md") as HTMLTextAreaElement;
  const manual = source + "Preserve my instructions.\n";
  fireEvent.change(editor, { target: { value: manual } });
  const next = proposal({ id: "suggestion", payload: { ...proposal().payload, source: source + "Model suggestion.\n", baseRevision: 2 } });
  view.update([proposal(), next]);
  await screen.findByRole("region", { name: "审核草稿建议" });
  expect((screen.getByLabelText("SKILL.md") as HTMLTextAreaElement).value).toBe(manual);
  fireEvent.click(screen.getByRole("button", { name: "关闭表单，保留草稿" }));
  expect(screen.queryByRole("complementary", { name: "平台资源表单" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "审核草稿建议" }));
  expect((await screen.findByLabelText("SKILL.md") as HTMLTextAreaElement).value).toBe(manual);
  fireEvent.click(screen.getByRole("button", { name: "用建议替换当前定义" }));
  expect((screen.getByLabelText("SKILL.md") as HTMLTextAreaElement).value).toContain("Model suggestion.");
});

it("审核期间再次手改使建议过期，拒绝旧建议替换", async () => {
  const view = mount([proposal()]);
  fireEvent.change(await screen.findByLabelText("SKILL.md"), { target: { value: source + "manual" } });
  view.update([proposal(), proposal({ id: "suggestion", payload: { ...proposal().payload, baseRevision: 1, source: source + "late" } })]);
  await screen.findByRole("region", { name: "审核草稿建议" });
  fireEvent.change(screen.getByLabelText("SKILL.md"), { target: { value: source + "new manual" } });
  expect(screen.getByRole("button", { name: "用建议替换当前定义" })).toHaveProperty("disabled", true);
  fireEvent.click(screen.getByRole("button", { name: "保留当前定义" }));
  expect((screen.getByLabelText("SKILL.md") as HTMLTextAreaElement).value).toContain("new manual");
});

it("回执失败后保留真实保存结果，重试仅核验不重复创建", async () => {
  const draft = { capabilityId: "cap-real", name: "incident-review", scope: "workspace_private", revision: 1, files: [] };
  vi.mocked(createPlatformSkillDraft).mockResolvedValue(draft as never);
  vi.mocked(saveSkillDraftFile).mockResolvedValue({ ...draft, revision: 2, files: [{ path: "SKILL.md", content: source }] } as never);
  vi.mocked(saveSkillDraft).mockResolvedValue({ ...draft, revision: 3 } as never);
  const applied = proposal({ status: "applied", revision: 2, result: { resourceKind: "skill", resourceId: "cap-real", link: "/w/ws/marketplace/skills/cap-real" } });
  vi.mocked(completeChatActionForm).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(applied);
  mount([proposal()]);
  const save = await screen.findByRole("button", { name: "保存" });
  await waitFor(() => expect(save).toHaveProperty("disabled", false));
  fireEvent.click(save);
  await screen.findByText("回执暂未核实，已保留资源标识。请重试核实，无需再次创建。");
  expect(screen.queryByLabelText("SKILL.md")).toBeNull();
  const card = screen.getByRole("article");
  fireEvent.click(screen.getByRole("button", { name: "核实回执" }));
  await waitFor(() => expect(within(card).getByText("已保存")).toBeTruthy());
  expect(createPlatformSkillDraft).toHaveBeenCalledTimes(1);
  expect(completeChatActionForm).toHaveBeenCalledTimes(2);
  expect(completeChatActionForm).toHaveBeenLastCalledWith("ws", "origin", 1, "resource-receipt:origin", expect.objectContaining({ resourceKind: "skill", resourceId: "cap-real" }), undefined);
});

it("跨用户/工作区/会话候选不展示，资源详情只使用同workspace安全链接", async () => {
  const view = mount([proposal({ userId: "other" }), proposal({ workspaceId: "other" }), proposal({ conversationId: "other" })]);
  expect(screen.queryByRole("article")).toBeNull();
  view.update([proposal({ status: "applied", result: { resourceKind: "skill", resourceId: "cap-real", link: "https://untrusted.example" } })]);
  await screen.findByRole("article");
  expect(screen.queryByRole("link", { name: "打开资源" })).toBeNull();
});
