// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TaskCreationAssistant } from "./task-creation-assistant";
import { TaskCreationProvider, useTaskCreationBinding, type TaskCreationBinding } from "./task-creation-context";
import { EmployeeDraftBindingProvider } from "./employee/employee-draft-context";
import { ConsolePreferencesProvider } from "./console-preferences";
import { colleagueApi } from "../lib/colleague-api";
import * as api from "../lib/http-api";
import type { Capability, SkillDraftView } from "../lib/types";
import type { Employee } from "../store/colleague-store";
import { publishedTaskCapabilities } from "../lib/task-creation-assistant";

vi.mock("../lib/http-api", () => ({ getCurrentIdentity: vi.fn(), listCapabilities: vi.fn(), listWorkNodeDefinitions: vi.fn(), listManagedRoleModels: vi.fn(), listMarketplaceAssets: vi.fn(), listSkillDrafts: vi.fn(), createPlatformSkillDraft: vi.fn(), saveSkillDraftFile: vi.fn(), saveSkillDraft: vi.fn(), getSkillDraft: vi.fn() }));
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
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn(), get: vi.fn(), save: vi.fn() } }));

let binding: TaskCreationBinding | undefined;
let employees: Employee[];
let capabilities: Capability[];
const model = { gatewayId: "gateway", model: "model" };
const skillSource = "---\nname: review-skill\ndescription: Review changes\n---\nCheck the requested changes.";
const employee: Employee = { id: "real-employee", ownerUserId: "owner", name: "审查员", kind: "specialist", responsibility: "审查", revision: 1, lifecycle: "active", status: "ready", reasons: [], configuration: { responsibility: "审查", instructions: "检查改动", capabilities: [], defaultModel: model, roles: [] } };
const skill: Capability = { id: "skill-id", kind: "skill", name: "review-skill", displayName: "Review", owner: "Owner", scope: "workspace_private", tags: { latest: "1.0.0" }, tagRevision: 1, releases: [{ version: "1.0.0", sha256: "a".repeat(64), manifest: { apiVersion: "v1", kind: "skill", name: "review-skill", owner: "Owner", version: "1.0.0", raw: "" }, manifestSha256: "", size: 1, publishedAt: "now" }] };
const draft: SkillDraftView = { capabilityId: "skill-id", name: "review-skill", displayName: "Review", scope: "workspace_private", revision: 1, files: [] };
const target = `apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: review\nspec:\n  title: 审查节点\n  employee:\n    id: real-employee\n`;

beforeEach(() => {
  binding = undefined; employees = []; capabilities = []; vi.resetAllMocks();
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", isAdmin: true, workspaceMemberships: [] });
  vi.mocked(api.listCapabilities).mockImplementation(async input => input.kind === "skill" ? capabilities : []);
  vi.mocked(api.listWorkNodeDefinitions).mockResolvedValue([]);
  vi.mocked(api.listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(api.listSkillDrafts).mockResolvedValue([]);
  vi.mocked(api.listManagedRoleModels).mockResolvedValue({ defaultModelRef: model, models: [{ modelRef: model, displayName: "Model" }] });
  vi.mocked(colleagueApi.list).mockImplementation(async () => ({ items: employees, total: employees.length, page: 1, size: 100 }));
  vi.mocked(colleagueApi.save).mockImplementation(async () => { employees = [employee]; return employee; });
  vi.mocked(colleagueApi.get).mockResolvedValue(employee);
  vi.mocked(api.createPlatformSkillDraft).mockResolvedValue(draft);
  vi.mocked(api.saveSkillDraftFile).mockResolvedValue({ ...draft, revision: 2, files: [{ path: "SKILL.md", content: skillSource, size: 100, kind: "text" }] });
  vi.mocked(api.saveSkillDraft).mockImplementation(async () => { capabilities = [skill]; return { ...draft, revision: 3 }; });
});
afterEach(() => { cleanup(); localStorage.clear(); });

function Probe() { binding = useTaskCreationBinding("ws"); return null; }
function Harness() {
  const [source, setSource] = useState("原目标草稿");
  return <><TaskCreationAssistant workspaceId="ws" kind="worknode" source={source} scope="workspace_private" onSource={setSource}><textarea aria-label="目标草稿" value={source} onChange={event => setSource(event.target.value)} /></TaskCreationAssistant><Probe /></>;
}
async function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/worknodes?create=1"]}><TaskCreationProvider><EmployeeDraftBindingProvider><Harness /></EmployeeDraftBindingProvider></TaskCreationProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  await waitFor(() => expect(binding?.read().inventory).toEqual(expect.objectContaining({ status: "ready" })));
  return { ...view, user: userEvent.setup(), client };
}
async function receive(value: unknown, turnId: string) { await act(async () => binding!.receive(JSON.stringify(value), binding!.read().revision, turnId)); }

it("Skill→真实Employee→目标草稿逐项显式确认，回执后只准备原对话续聊", async () => {
  const view = await setup();
  const draftId = binding!.id;
  await receive({ stage: "skill", source: skillSource }, "skill-turn");
  expect(screen.getByRole("textbox", { name: "SKILL.md" })).toBeTruthy();
  expect(api.createPlatformSkillDraft).not.toHaveBeenCalled();
  expect(colleagueApi.save).not.toHaveBeenCalled();
  await view.user.click(screen.getByRole("button", { name: "确认创建 Skill 并继续" }));
  await waitFor(() => expect(binding!.read().receipts).toHaveLength(1));
  expect(api.saveSkillDraft).toHaveBeenCalledOnce();
  expect(binding!.id).toBe(draftId);
  expect(binding!.read().request?.text).toContain("前置资源已确认创建成功");
  expect((screen.getByRole("textbox", { name: "目标草稿" }) as HTMLTextAreaElement).value).toBe("原目标草稿");
  await act(async () => binding!.consume(binding!.read().request!.id));
  await receive({ stage: "employee", employee: { displayName: "审查员", description: "审查", instructions: "检查改动", capabilityRefs: publishedTaskCapabilities(skill) } }, "employee-turn");
  expect(screen.getByRole("textbox", { name: "员工名称" })).toBeTruthy();
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Model"));
  await view.user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await view.user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  expect(colleagueApi.save).not.toHaveBeenCalled();
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(binding!.read().receipts).toHaveLength(2));
  expect(colleagueApi.get).toHaveBeenCalledWith(expect.objectContaining({ employeeId: "real-employee" }), expect.any(AbortSignal));
  await receive({ stage: "worknode", source: target }, "target-turn");
  expect((screen.getByRole("textbox", { name: "目标草稿" }) as HTMLTextAreaElement).value).toBe(target);
  expect(api.createPlatformSkillDraft).toHaveBeenCalledOnce();
  expect(colleagueApi.save).toHaveBeenCalledOnce();
});

it("等待依赖期间拒绝越级目标，人工改动后不应用旧轮次", async () => {
  await setup();
  const oldRevision = binding!.read().revision;
  fireEvent.change(screen.getByRole("textbox", { name: "目标草稿" }), { target: { value: "人工改动" } });
  await act(async () => binding!.receive(JSON.stringify({ stage: "skill", source: skillSource }), oldRevision, "old-turn"));
  expect(screen.getByRole("alert").textContent).toContain("草稿已改变");
  expect((screen.getByRole("textbox", { name: "目标草稿" }) as HTMLTextAreaElement).value).toBe("人工改动");
  await receive({ stage: "skill", source: skillSource }, "skill-turn");
  await receive({ stage: "worknode", source: target }, "skip-turn");
  expect(screen.getByRole("alert").textContent).toContain("先确认当前依赖表单");
  expect(screen.getByRole("textbox", { name: "SKILL.md" })).toBeTruthy();
  expect(api.createPlatformSkillDraft).not.toHaveBeenCalled();
});

it("员工未ready时保留真实结果，重查不重复创建也不继续目标", async () => {
  const view = await setup();
  vi.mocked(colleagueApi.get).mockResolvedValueOnce({ ...employee, status: "preparing" });
  await receive({ stage: "employee", employee: { displayName: "审查员", description: "审查", instructions: "检查改动", capabilityRefs: [] } }, "employee-turn");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Model"));
  await view.user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await view.user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  expect((await screen.findByRole("alert")).textContent).toContain("尚未就绪");
  expect(binding!.read().receipts).toEqual([]);
  expect(binding!.read().request).toBeUndefined();
  await view.user.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() => expect(binding!.read().receipts).toHaveLength(1));
  expect(colleagueApi.save).toHaveBeenCalledOnce();
});

it("待确认Skill的人工编辑进入上下文，同阶段追问可更新但旧版本不能覆盖", async () => {
  await setup();
  await receive({ stage: "skill", source: skillSource }, "skill-turn");
  const revision = binding!.read().revision;
  const edited = `${skillSource}\n人工增加的约束。`;
  fireEvent.change(screen.getByRole("textbox", { name: "SKILL.md" }), { target: { value: edited } });
  expect(binding!.read().pending).toEqual(expect.objectContaining({ suggestion: { stage: "skill", source: edited } }));
  await act(async () => binding!.receive(JSON.stringify({ stage: "skill", source: skillSource }), revision, "stale-skill"));
  expect((screen.getByRole("textbox", { name: "SKILL.md" }) as HTMLTextAreaElement).value).toBe(edited);
  const updated = `${edited}\n根据追问增加检查步骤。`;
  await receive({ stage: "skill", source: updated }, "updated-skill");
  expect((screen.getByRole("textbox", { name: "SKILL.md" }) as HTMLTextAreaElement).value).toBe(updated);
  expect(api.createPlatformSkillDraft).not.toHaveBeenCalled();
});

it("员工模型的人工选择进入版本快照，同阶段追问保留所选模型", async () => {
  const other = { gatewayId: "gateway", model: "other-model" };
  vi.mocked(api.listManagedRoleModels).mockResolvedValue({ defaultModelRef: model, models: [{ modelRef: model, displayName: "Model" }, { modelRef: other, displayName: "Other Model" }] });
  const view = await setup();
  const suggestion = { stage: "employee", employee: { displayName: "审查员", description: "审查", instructions: "检查改动", capabilityRefs: [] } };
  await receive(suggestion, "employee-turn");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Model"));
  const revision = binding!.read().revision;
  await view.user.click(screen.getByRole("combobox", { name: "使用模型" }));
  await view.user.click(await screen.findByRole("option", { name: "Other Model" }));
  await waitFor(() => expect(binding!.read().pending).toEqual(expect.objectContaining({ suggestion: expect.objectContaining({ employee: expect.objectContaining({ defaultModel: other }) }) })));
  await act(async () => binding!.receive(JSON.stringify(suggestion), revision, "old-model-turn"));
  expect(screen.getByRole("alert").textContent).toContain("草稿已改变");
  await receive({ ...suggestion, employee: { ...suggestion.employee, instructions: "根据追问调整检查步骤" } }, "new-employee-turn");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Other Model"));
  expect((screen.getByRole("textbox", { name: "角色 Prompt" }) as HTMLTextAreaElement).value).toBe("根据追问调整检查步骤");
  expect(colleagueApi.save).not.toHaveBeenCalled();
});
