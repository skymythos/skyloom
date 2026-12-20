// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { createQueryClient } from "../../lib/query-feedback";
import type { EmployeeCultivationState, EmployeeCultivationApi } from "../../lib/employee-cultivation";
import type { ColleagueApi, Employee } from "../../store/colleague-store";
import { EmployeeCultivation } from "./employee-cultivation";
import { ApiClientError } from "../../api/errors";
import { ConsoleStateProvider } from "../console-state-provider";

vi.mock("../../lib/http-api", () => ({ listAccessibleKnowledgeBases: vi.fn().mockResolvedValue([]), listKnowledgeDocuments: vi.fn().mockResolvedValue({ items: [] }) }));
const employee: Employee = { id: "employee", name: "研究助理", kind: "specialist", canTrain: true, responsibility: "核对来源", revision: 8, lifecycle: "active", status: "ready", reasons: [] };
const scope = { ownerId: "alice", workspaceId: "ws" };
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
afterEach(() => { cleanup(); vi.clearAllMocks(); vi.unstubAllGlobals(); });

function setup(canTrain = true, changes: EmployeeCultivationState["changes"] = [], provider = false) {
  let state: EmployeeCultivationState = { employeeId: employee.id, revision: 0, baseEmployeeRevision: 8, materials: [], guidance: "", changes };
  const receive = () => structuredClone(state);
  const api = {
    cultivation: vi.fn(async () => receive()),
    get: vi.fn<ColleagueApi["get"]>().mockResolvedValue(employee),
    listFeedback: vi.fn<NonNullable<ColleagueApi["listFeedback"]>>().mockResolvedValue({ items: [], total: 0, page: 1, size: 10 }),
    records: vi.fn<ColleagueApi["records"]>().mockResolvedValue({ items: [{ id: "record", goal: "研究简报", contribution: "核对资料", status: "success", details: ["缺少引用"], sourceChat: { conversationId: "conversation", messageId: "message", turnId: "turn" } }], total: 1, page: 1, size: 10 }),
    experience: vi.fn<ColleagueApi["experience"]>().mockResolvedValue({ items: [{ id: "feedback", employeeId: "employee", title: "补齐引用", content: "列出出处再总结", kind: "instruction", scope: "workspace", status: "effective", revision: 3, gaps: [], evidenceRefs: ["evidence"] }], nextCursor: "" }),
    saveCultivation: vi.fn<Required<EmployeeCultivationApi>["saveCultivation"]>(async input => { if (input.expectedRevision !== state.revision) throw new ApiClientError(409, "cultivation.employee_conflict", "revision conflict", {}); state = { ...state, materials: input.materials, guidance: input.guidance, revision: state.revision + 1 }; return receive(); }),
    prepareCultivation: vi.fn(async () => { state = { ...state, revision: state.revision + 1, changes: [{ id: "role", target: "role", title: "核对出处", before: "归纳资料", after: "先核对出处再归纳", sources: [], selected: true, verified: false }, { id: "unselected", target: "skill", title: "未采用建议", before: "", after: "逐项检查", sources: [], selected: false, verified: false }] }; return receive(); }),
    editCultivation: vi.fn<Required<EmployeeCultivationApi>["editCultivation"]>(async input => { state = { ...state, revision: state.revision + 1, changes: input.changes.map(change => ({ ...change, verified: false })) }; return receive(); }),
    verifyCultivation: vi.fn(async () => { state = { ...state, revision: state.revision + 1, changes: state.changes.map(change => ({ ...change, verified: change.selected })) }; return receive(); }),
    applyCultivation: vi.fn(async () => { state = { ...state, revision: state.revision + 1, baseEmployeeRevision: state.baseEmployeeRevision + 1, changes: state.changes.filter(change => !change.selected) }; return receive(); }),
  } satisfies Required<EmployeeCultivationApi> & Pick<ColleagueApi, "records" | "experience" | "get" | "listFeedback">;
  const client = createQueryClient({ notify });
  const onApplied = vi.fn();
  const content = <MemoryRouter><EmployeeCultivation scope={scope} employee={{ ...employee, canTrain }} api={api as unknown as ColleagueApi} onApplied={onApplied} /></MemoryRouter>;
  const view = render(<QueryClientProvider client={client}>{provider ? <ConsoleStateProvider userId={scope.ownerId} workspaceId={scope.workspaceId}>{content}</ConsoleStateProvider> : content}</QueryClientProvider>);
  return { api, onApplied, view, client, setServer: (next: Partial<EmployeeCultivationState>) => { state = { ...state, ...next }; } };
}

it("保存、整理、检查和明确应用走真实父子组合；未选建议保留", async () => {
  const { api, onApplied } = setup();
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("这次希望如何改进"), "先核对来源");
  await user.click(screen.getByRole("button", { name: "整理能力改进" }));
  await screen.findByRole("article", { name: "核对出处" });
  expect(api.saveCultivation).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 0, guidance: "先核对来源" }));
  expect(api.prepareCultivation).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 1, expectedEmployeeRevision: 8 }));
  expect(screen.getByRole("button", { name: "确认应用所选改进" }).hasAttribute("disabled")).toBe(true);
  await user.click(screen.getByRole("button", { name: "检查所选改进" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "确认应用所选改进" }).hasAttribute("disabled")).toBe(false));
  await user.click(screen.getByRole("button", { name: "确认应用所选改进" }));
  const dialog = screen.getByRole("dialog", { name: "应用所选能力改进？" });
  expect(api.applyCultivation).not.toHaveBeenCalled();
  await user.click(within(dialog).getByRole("button", { name: "确认应用" }));
  await waitFor(() => expect(onApplied).toHaveBeenCalledOnce());
  expect(api.applyCultivation).toHaveBeenCalledWith(expect.objectContaining({ expectedEmployeeRevision: 8, expectedRevision: 3 }));
  expect(screen.getByRole("article", { name: "未采用建议" })).toBeTruthy();
  expect(screen.queryByRole("article", { name: "核对出处" })).toBeNull();
});

it("保存失败保留资料草稿和幂等键，原位重试不重复弹错", async () => {
  const { api } = setup();
  api.saveCultivation.mockRejectedValueOnce(new Error("revision_conflict"));
  const user = userEvent.setup();
  const guidance = await screen.findByLabelText("这次希望如何改进");
  await user.type(guidance, "保留这段带教");
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  await screen.findByRole("alert");
  expect((guidance as HTMLTextAreaElement).value).toBe("保留这段带教");
  const first = api.saveCultivation.mock.calls[0][0];
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  await waitFor(() => expect(api.saveCultivation).toHaveBeenCalledTimes(2));
  expect(api.saveCultivation.mock.calls[1][0]).toEqual(first);
  expect(notify.error).not.toHaveBeenCalled();
});

it("手改建议清除检查结果；保存失败留在编辑框，原输入可以重试", async () => {
  const { api } = setup();
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("这次希望如何改进"), "核对出处");
  await user.click(screen.getByRole("button", { name: "整理能力改进" }));
  await screen.findByRole("article", { name: "核对出处" });
  await user.click(screen.getByRole("button", { name: "检查所选改进" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "确认应用所选改进" }).hasAttribute("disabled")).toBe(false));
  await user.click(within(screen.getByRole("article", { name: "核对出处" })).getByRole("button", { name: "编辑建议" }));
  const dialog = screen.getByRole("dialog", { name: "编辑能力改进" });
  await user.clear(within(dialog).getByLabelText("改进内容"));
  await user.type(within(dialog).getByLabelText("改进内容"), "先列出待核实事项");
  api.editCultivation.mockRejectedValueOnce(new Error("revision_conflict"));
  await user.click(within(dialog).getByRole("button", { name: "保存建议" }));
  await within(dialog).findByRole("alert");
  expect((within(dialog).getByLabelText("改进内容") as HTMLTextAreaElement).value).toBe("先列出待核实事项");
  await user.click(within(dialog).getByRole("button", { name: "保存建议" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.editCultivation.mock.calls[1][0]).toEqual(api.editCultivation.mock.calls[0][0]);
  expect(screen.getByRole("button", { name: "确认应用所选改进" }).hasAttribute("disabled")).toBe(true);
  expect(notify.error).not.toHaveBeenCalled();
});

it("背景刷新不把旧输入应用到新的培养基础", async () => {
  const { api, client } = setup();
  const user = userEvent.setup();
  const guidance = await screen.findByLabelText("这次希望如何改进");
  await user.type(guidance, "旧基础上的输入");
  const key = ["colleagues", scope.ownerId, scope.workspaceId, "cultivation", employee.id];
  act(() => client.setQueryData(key, { ...client.getQueryData<EmployeeCultivationState>(key)!, revision: 9, guidance: "另一成员的新输入" }));
  expect((guidance as HTMLTextAreaElement).value).toBe("旧基础上的输入");
  api.saveCultivation.mockRejectedValueOnce(new Error("revision_conflict"));
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  await screen.findByRole("alert");
  expect(api.saveCultivation).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 0, guidance: "旧基础上的输入" }));
  expect((guidance as HTMLTextAreaElement).value).toBe("旧基础上的输入");
});

it("保存等待期间阻止重复提交和变更输入", async () => {
  const { api } = setup();
  const user = userEvent.setup();
  const guidance = await screen.findByLabelText("这次希望如何改进");
  await user.type(guidance, "等待保存");
  let complete!: (state: EmployeeCultivationState) => void;
  api.saveCultivation.mockImplementationOnce(() => new Promise(resolve => { complete = resolve; }));
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  expect(guidance.hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("button", { name: "整理能力改进" }).hasAttribute("disabled")).toBe(true);
  expect(api.saveCultivation).toHaveBeenCalledOnce();
  await act(async () => complete({ employeeId: employee.id, revision: 1, baseEmployeeRevision: 8, guidance: "等待保存", materials: [], changes: [] }));
  await waitFor(() => expect(guidance.hasAttribute("disabled")).toBe(false));
});

it("外部雇佣只读，不读取私有培养资料", async () => {
  const { api } = setup(false);
  expect(screen.getByText("由归属 Workspace 成员维护培养")).toBeTruthy();
  expect(api.cultivation).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "添加资料与带教" })).toBeNull();
});

it("选择真实工作与纠正作为来源，保留会话和证据身份且不改写原记录", async () => {
  const { api } = setup();
  const user = userEvent.setup();
  await screen.findByLabelText("这次希望如何改进");
  expect(api.records).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "选择工作与经验" }));
  await user.click(await screen.findByRole("checkbox", { name: "研究简报" }));
  await user.click(await screen.findByRole("checkbox", { name: "补齐引用" }));
  expect(api.records).toHaveBeenCalledWith(expect.objectContaining({ ...scope, employeeId: employee.id, page: 1, size: 10 }), expect.any(AbortSignal));
  await user.click(screen.getByRole("button", { name: "确认添加 2 份资料" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const materials = api.saveCultivation.mock.calls[0][0].materials;
  expect(materials[0]).toMatchObject({ id: expect.any(String), kind: "markdown" });
  expect(materials[0].content).toContain("sourceId: record");
  expect(materials[0].content).toContain("conversationId: conversation");
  expect(materials[0].content).toContain("messageId: message");
  expect(materials[1].content).toContain("evidenceIds: evidence");
  expect(materials[1].content).toContain("列出出处再总结");
  expect(api.prepareCultivation).not.toHaveBeenCalled();
  api.records.mockResolvedValueOnce({ items: [{ id: "record", goal: "研究简报补齐", contribution: "补上引用", status: "success", details: [] }], total: 1, page: 1, size: 10 });
  await user.click(screen.getByRole("button", { name: "选择工作与经验" }));
  await user.click(await screen.findByRole("checkbox", { name: "研究简报补齐" }));
  await user.click(screen.getByRole("button", { name: "确认添加 1 份资料" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const updated = api.saveCultivation.mock.calls[1][0].materials;
  expect(updated).toHaveLength(3);
  expect(new Set(updated.map(item => item.id)).size).toBe(3);
  expect(updated.filter(item => item.content?.includes("sourceId: record"))).toHaveLength(2);
});

it("新增在线资料后重读可用性，逐项显示服务端原因", async () => {
  const { api } = setup();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "添加资料与带教" }));
  await user.click(screen.getByRole("tab", { name: "Lark / 飞书文档" }));
  await user.type(screen.getByLabelText("文档链接，每行一个"), "https://team.feishu.cn/docx/guide");
  await user.click(screen.getByRole("button", { name: "添加这些链接" }));
  api.cultivation.mockResolvedValueOnce({ employeeId: employee.id, revision: 1, baseEmployeeRevision: 8, guidance: "", changes: [], materials: [{ id: "source", kind: "lark", name: "Feishu · guide", url: "https://team.feishu.cn/docx/guide", available: false, unavailableReason: "lark_connector_unavailable" }] });
  await user.click(screen.getByRole("button", { name: "确认添加 1 份资料" }));
  expect(await screen.findByText("Lark / 飞书读取服务暂不可用")).toBeTruthy();
  expect(api.cultivation).toHaveBeenCalledTimes(2);
});

it.each([
  ["lark_scope_missing", "Lark / 飞书连接缺少文档读取权限"],
  ["lark_authorization_expired", "请重新授权 Lark / 飞书文档访问"],
  ["lark_connection_revoked", "请重新授权 Lark / 飞书文档访问"],
  ["lark_document_empty", "文档没有可读取的文本"],
  ["lark_forbidden", "无权读取此文档"],
])("在线资料原因 %s 给出可操作提示", async (reason, message) => {
  const { api, setServer, client } = setup();
  await screen.findByLabelText("这次希望如何改进");
  setServer({ employeeId: employee.id, revision: 1, baseEmployeeRevision: 8, guidance: "", changes: [], materials: [{ id: "source", kind: "lark", name: "Guide", url: "https://team.feishu.cn/docx/guide", available: false, unavailableReason: reason }] });
  await act(async () => { await client.invalidateQueries(); });
  expect(await screen.findByText(message)).toBeTruthy();
  expect(api.prepareCultivation).not.toHaveBeenCalled();
});

it("精确 Skill 引用只供审阅和选择，检查确认前不改变绑定", async () => {
  const reference = { kind: "skill", name: "来源核查", version: "1.2.3", digest: "sha256:fixed", assetId: "source-skill" };
  const { api } = setup(true, [
    { id: "add", target: "skill", title: "引入来源核查", before: "", after: "引入 Skill 来源核查@1.2.3", skill: reference, sources: [], selected: true, verified: false },
    { id: "remove", target: "skill", title: "取消原引用", before: "来源核查@1.2.3", after: "取消 Skill 引用 来源核查@1.2.3", skill: reference, remove: true, sources: [], selected: true, verified: false },
  ]);
  const user = userEvent.setup();
  const added = await screen.findByRole("article", { name: "引入来源核查" });
  const removed = screen.getByRole("article", { name: "取消原引用" });
  expect(within(added).getByText("引入 Skill · 来源核查 · 1.2.3")).toBeTruthy();
  expect(within(removed).getByText("取消 Skill 引用 · 来源核查 · 1.2.3")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "编辑建议" })).toBeNull();
  expect(screen.getByRole("button", { name: "确认应用所选改进" }).hasAttribute("disabled")).toBe(true);
  await user.click(within(added).getByRole("checkbox"));
  await waitFor(() => expect(api.editCultivation).toHaveBeenCalledOnce());
  expect(api.editCultivation.mock.calls[0][0].changes).toEqual([
    expect.objectContaining({ id: "add", skill: reference, selected: false }),
    expect.objectContaining({ id: "remove", skill: reference, remove: true, selected: true }),
  ]);
  expect(api.applyCultivation).not.toHaveBeenCalled();
});

it("应用等待期间切走员工后，迟到结果不调用旧宿主回调", async () => {
  const { api, view, onApplied, client } = setup(true, [{ id: "role", target: "role", title: "已检查改进", before: "原内容", after: "新内容", sources: [], selected: true, verified: true }]);
  let complete!: (value: EmployeeCultivationState) => void;
  api.applyCultivation.mockImplementationOnce(() => new Promise(resolve => { complete = resolve; }));
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "确认应用所选改进" }));
  await user.click(within(screen.getByRole("dialog", { name: "应用所选能力改进？" })).getByRole("button", { name: "确认应用" }));
  expect(api.applyCultivation).toHaveBeenCalledOnce();
  view.unmount();
  const key = ["colleagues", scope.ownerId, scope.workspaceId, "cultivation", employee.id];
  client.removeQueries({ queryKey: key });
  await act(async () => complete({ employeeId: employee.id, revision: 1, baseEmployeeRevision: 9, materials: [], guidance: "", changes: [] }));
  expect(client.getQueryCache().find({ queryKey: key })).toBeUndefined();
  expect(onApplied).not.toHaveBeenCalled();
});

it("带教按 UTF-8 字节限制，超限保留输入并允许缩短后重试", async () => {
  const { api } = setup();
  const user = userEvent.setup();
  const guidance = await screen.findByLabelText("这次希望如何改进");
  await user.click(guidance);
  await user.paste("中".repeat(5500));
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  expect((await screen.findByRole("alert")).textContent).toBe("带教内容不能超过 16 KB，请缩短后重试。");
  expect(api.saveCultivation).not.toHaveBeenCalled();
  expect((guidance as HTMLTextAreaElement).value.length).toBe(5500);
  await user.clear(guidance);
  await user.type(guidance, "先核对出处");
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  await waitFor(() => expect(api.saveCultivation).toHaveBeenCalledOnce());
});

it("应用后员工详情尚未刷新，整理使用响应中已知的新员工版本", async () => {
  const { api } = setup(true, [{ id: "role", target: "role", title: "已检查改进", before: "旧", after: "新", sources: [], selected: true, verified: true }]);
  const user = userEvent.setup();
  const guidance = await screen.findByLabelText("这次希望如何改进");
  await user.click(screen.getByRole("button", { name: "确认应用所选改进" }));
  await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "确认应用" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await user.type(guidance, "继续核对来源");
  await user.click(screen.getByRole("button", { name: "整理能力改进" }));
  await waitFor(() => expect(api.prepareCultivation).toHaveBeenCalledWith(expect.objectContaining({ expectedEmployeeRevision: 9 })));
});

it("真实并发冲突保留输入，重读不静默换基础，明确确认后才可保存", async () => {
  const { api, setServer } = setup();
  const user = userEvent.setup();
  const guidance = await screen.findByLabelText("这次希望如何改进");
  await user.type(guidance, "本地带教");
  setServer({ revision: 4, guidance: "另一成员的新带教", baseEmployeeRevision: 10 });
  api.get.mockResolvedValue({ ...employee, revision: 10 });
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  let conflict = await screen.findByRole("dialog", { name: "培养内容已更新" });
  const original = api.saveCultivation.mock.calls[0][0];
  await user.click(within(conflict).getByRole("button", { name: "重新读取" }));
  await within(conflict).findByText("另一成员的新带教");
  expect((guidance as HTMLTextAreaElement).value).toBe("本地带教");
  expect(api.saveCultivation).toHaveBeenCalledOnce();
  await user.click(within(conflict).getByRole("button", { name: "取消" }));
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  conflict = await screen.findByRole("dialog", { name: "培养内容已更新" });
  expect(api.saveCultivation.mock.calls[1][0]).toEqual(original);
  await user.click(within(conflict).getByRole("button", { name: "重新读取" }));
  await user.click(await within(conflict).findByRole("button", { name: "保留输入，使用当前基础" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.saveCultivation).toHaveBeenCalledTimes(2);
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  await waitFor(() => expect(api.saveCultivation).toHaveBeenCalledTimes(3));
  expect(api.saveCultivation.mock.calls[2][0]).toMatchObject({ expectedRevision: 4, guidance: "本地带教" });
  expect(api.saveCultivation.mock.calls[2][0].idempotencyKey).not.toBe(original.idempotencyKey);
  await waitFor(() => expect(screen.getByRole("button", { name: "整理能力改进" }).hasAttribute("disabled")).toBe(false));
  await user.click(screen.getByRole("button", { name: "整理能力改进" }));
  await waitFor(() => expect(api.prepareCultivation).toHaveBeenCalledWith(expect.objectContaining({ expectedEmployeeRevision: 10 })));
});

it("冲突重读失败可重试，放弃输入后显示已保存内容", async () => {
  const { api, setServer } = setup();
  const user = userEvent.setup();
  const guidance = await screen.findByLabelText("这次希望如何改进");
  await user.type(guidance, "放弃这段输入");
  setServer({ revision: 2, guidance: "已保存带教" });
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  const conflict = await screen.findByRole("dialog", { name: "培养内容已更新" });
  api.cultivation.mockRejectedValueOnce(new Error("offline"));
  await user.click(within(conflict).getByRole("button", { name: "重新读取" }));
  await within(conflict).findByRole("alert");
  await user.click(within(conflict).getByRole("button", { name: "重新读取" }));
  await user.click(await within(conflict).findByRole("button", { name: "放弃本次输入" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect((guidance as HTMLTextAreaElement).value).toBe("已保存带教");
  expect(api.saveCultivation).toHaveBeenCalledOnce();
});

it("撤权但组件未卸载时，在途保存不能复活培养缓存", async () => {
  let stream!: ReadableStreamDefaultController<Uint8Array>;
  vi.stubGlobal("fetch", vi.fn(async () => new Response(new ReadableStream<Uint8Array>({ start(controller) { stream = controller; } }), { headers: { "Content-Type": "text/event-stream" } })));
  const { api, client } = setup(true, [], true);
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("这次希望如何改进"), "私人带教");
  let complete!: (value: EmployeeCultivationState) => void;
  api.saveCultivation.mockImplementationOnce(() => new Promise(resolve => { complete = resolve; }));
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  await act(async () => stream.enqueue(new TextEncoder().encode('id: revoked\nevent: state.access-revoked\ndata: {"eventId":"revoked","type":"state.access-revoked","resourceId":"","revision":"1","payload":{"scope":"user"}}\n\n')));
  const key = ["colleagues", scope.ownerId, scope.workspaceId, "cultivation", employee.id];
  await waitFor(() => expect(client.getQueryData(key)).toBeUndefined());
  const reads = api.cultivation.mock.calls.length;
  await act(async () => complete({ employeeId: employee.id, revision: 1, baseEmployeeRevision: 8, materials: [], guidance: "私人带教", changes: [] }));
  expect(client.getQueryData(key)).toBeUndefined();
  expect(api.cultivation).toHaveBeenCalledTimes(reads);
  expect(api.prepareCultivation).not.toHaveBeenCalled();
});

it("建议编辑冲突保留正文，确认新基础后重试且保留他人新增建议", async () => {
  const change = { id: "role", target: "role" as const, title: "核对出处", before: "旧内容", after: "先核对出处", sources: [], selected: true, verified: false };
  const { api, setServer } = setup(true, [change]);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑建议" }));
  const editor = screen.getByRole("dialog", { name: "编辑能力改进" });
  await user.clear(within(editor).getByLabelText("改进内容"));
  await user.type(within(editor).getByLabelText("改进内容"), "我补充的改进");
  setServer({ revision: 3, guidance: "他人新带教", materials: [{ id: "new-source", kind: "markdown", name: "他人新资料", content: "新正文" }], changes: [{ ...change, after: "他人修改" }, { ...change, id: "other", title: "他人新增", after: "新建议" }] });
  api.editCultivation.mockRejectedValueOnce(new ApiClientError(409, "cultivation.employee_conflict", "conflict", {}));
  await user.click(within(editor).getByRole("button", { name: "保存建议" }));
  const conflict = await screen.findByRole("dialog", { name: "培养内容已更新" });
  await user.click(within(conflict).getByRole("button", { name: "重新读取" }));
  expect(await within(conflict).findByText("他人修改")).toBeTruthy();
  expect(within(conflict).getByText("我补充的改进")).toBeTruthy();
  await user.click(within(conflict).getByRole("button", { name: "保留输入，使用当前基础" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "培养内容已更新" })).toBeNull());
  expect((within(editor).getByLabelText("改进内容") as HTMLTextAreaElement).value).toBe("我补充的改进");
  expect(api.editCultivation).toHaveBeenCalledOnce();
  await user.click(within(editor).getByRole("button", { name: "保存建议" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.editCultivation.mock.calls[1][0]).toMatchObject({ expectedRevision: 3, changes: [expect.objectContaining({ id: "role", after: "我补充的改进" }), expect.objectContaining({ id: "other", after: "新建议" })] });
  expect(api.saveCultivation).not.toHaveBeenCalled();
  expect((screen.getByLabelText("这次希望如何改进") as HTMLTextAreaElement).value).toBe("他人新带教");
  expect(screen.getByText("他人新资料")).toBeTruthy();
  expect(screen.getByRole("button", { name: "确认应用所选改进" }).hasAttribute("disabled")).toBe(true);
});

it("应用冲突不重放应用，确认恢复后必须重新整理和检查", async () => {
  const change = { id: "role", target: "role" as const, title: "已检查改进", before: "旧", after: "新", sources: [], selected: true, verified: true };
  const { api, setServer } = setup(true, [change]);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "确认应用所选改进" }));
  setServer({ revision: 2, baseEmployeeRevision: 9, guidance: "新带教", changes: [change] });
  api.get.mockResolvedValue({ ...employee, revision: 9 });
  api.applyCultivation.mockRejectedValueOnce(new ApiClientError(409, "cultivation.employee_conflict", "conflict", {}));
  await user.click(within(screen.getByRole("dialog", { name: "应用所选能力改进？" })).getByRole("button", { name: "确认应用" }));
  const conflict = await screen.findByRole("dialog", { name: "培养内容已更新" });
  await user.click(within(conflict).getByRole("button", { name: "重新读取" }));
  await user.click(await within(conflict).findByRole("button", { name: "放弃本次输入" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.applyCultivation).toHaveBeenCalledOnce();
  expect(screen.getByRole("button", { name: "确认应用所选改进" }).hasAttribute("disabled")).toBe(true);
  await user.click(screen.getByRole("button", { name: "检查所选改进" }));
  await waitFor(() => expect(api.verifyCultivation).toHaveBeenCalledOnce());
  expect(screen.getByRole("button", { name: "确认应用所选改进" }).hasAttribute("disabled")).toBe(true);
  await user.click(screen.getByRole("button", { name: "整理能力改进" }));
  await waitFor(() => expect(api.prepareCultivation).toHaveBeenCalledWith(expect.objectContaining({ expectedEmployeeRevision: 9 })));
  expect(api.applyCultivation).toHaveBeenCalledOnce();
});

it("冲突重读时建议已被移除，保留正文不会假报保存成功", async () => {
  const change = { id: "removed", target: "role" as const, title: "核对出处", before: "旧", after: "本次正文", sources: [], selected: true, verified: false };
  const { api, setServer } = setup(true, [change]);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "编辑建议" }));
  const editor = screen.getByRole("dialog", { name: "编辑能力改进" });
  setServer({ revision: 1, changes: [] });
  api.editCultivation.mockRejectedValueOnce(new ApiClientError(409, "cultivation.employee_conflict", "conflict", {}));
  await user.click(within(editor).getByRole("button", { name: "保存建议" }));
  const conflict = await screen.findByRole("dialog", { name: "培养内容已更新" });
  await user.click(within(conflict).getByRole("button", { name: "重新读取" }));
  await user.click(await within(conflict).findByRole("button", { name: "保留输入，使用当前基础" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "培养内容已更新" })).toBeNull());
  expect((within(editor).getByLabelText("改进内容") as HTMLTextAreaElement).value).toBe("本次正文");
  await user.click(within(editor).getByRole("button", { name: "保存建议" }));
  expect((await within(editor).findByRole("alert")).textContent).toContain("此建议已被移除");
  expect(api.editCultivation).toHaveBeenCalledOnce();
});

it("新反馈按员工与身份读取，选择后保留来源且应用前不改变能力", async () => {
  const { api } = setup();
  const user = userEvent.setup();
  await screen.findByLabelText("这次希望如何改进");
  expect(api.listFeedback).not.toHaveBeenCalled();
  api.listFeedback.mockRejectedValueOnce(new Error("offline")).mockResolvedValue({ items: [{ id: "new-feedback", employeeId: "hired", sourceEmployeeId: employee.id, authorUserId: "bob", workspaceId: "ws", workRecordId: "evidence-1", content: "交付前请核对引用日期", createdAt: "2026-11-10T00:00:00Z" }], total: 1, page: 1, size: 10 });
  await user.click(screen.getByRole("button", { name: "选择工作与经验" }));
  const sources = await screen.findByRole("region", { name: "来源反馈" });
  await user.click(await within(sources).findByRole("button", { name: "重新读取" }));
  await user.click(await within(sources).findByRole("checkbox", { name: "交付前请核对引用日期" }));
  expect(api.listFeedback).toHaveBeenCalledWith(expect.objectContaining({ ...scope, employeeId: employee.id, page: 1, size: 10 }), expect.any(AbortSignal));
  expect(api.saveCultivation).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "确认添加 1 份资料" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const content = api.saveCultivation.mock.calls[0][0].materials[0].content;
  expect(content).toContain("feedbackId: new-feedback");
  expect(content).toContain("employeeId: hired");
  expect(content).toContain("sourceEmployeeId: employee");
  expect(content).toContain("authorUserId: bob");
  expect(content).toContain("workRecordId: evidence-1");
  expect(content).toContain("交付前请核对引用日期");
  expect(api.applyCultivation).not.toHaveBeenCalled();
});

it.each(["cultivation.conflict", "employee.idempotency_conflict"])("幂等键冲突 %s 不会被误当版本冲突重设基础", async code => {
  const { api } = setup();
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("这次希望如何改进"), "保留输入");
  api.saveCultivation.mockRejectedValueOnce(new ApiClientError(409, code, "conflict", {}));
  await user.click(screen.getByRole("button", { name: "保存资料与带教" }));
  await screen.findByRole("alert");
  expect(screen.queryByRole("dialog", { name: "培养内容已更新" })).toBeNull();
  expect(api.cultivation).toHaveBeenCalledOnce();
  expect((screen.getByLabelText("这次希望如何改进") as HTMLTextAreaElement).value).toBe("保留输入");
});

it("混合资料先暂存，取消不保存，确认时整批提交", async () => {
  const { api } = setup();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "添加资料与带教" }));
  await user.type(screen.getByLabelText("资料名称"), "来源规范");
  await user.type(screen.getByLabelText("粘贴 Markdown 正文"), "列出可核查的来源。");
  await user.click(screen.getByRole("button", { name: "加入待添加资料" }));
  await user.click(screen.getByRole("tab", { name: "Lark / 飞书文档" }));
  await user.type(screen.getByLabelText("文档链接，每行一个"), "https://team.feishu.cn/docx/guide\nhttps://team.larksuite.com/wiki/process");
  await user.click(screen.getByRole("button", { name: "添加这些链接" }));
  expect(api.saveCultivation).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "确认添加 3 份资料" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.saveCultivation.mock.calls[0][0].materials.map(item => item.kind)).toEqual(["markdown", "lark", "lark"]);
  await user.click(screen.getByRole("button", { name: "添加资料与带教" }));
  await user.type(screen.getByLabelText("资料名称"), "放弃资料");
  await user.type(screen.getByLabelText("粘贴 Markdown 正文"), "不应提交");
  await user.click(screen.getByRole("button", { name: "加入待添加资料" }));
  await user.click(screen.getByRole("button", { name: "取消" }));
  expect(api.saveCultivation).toHaveBeenCalledOnce();
});
