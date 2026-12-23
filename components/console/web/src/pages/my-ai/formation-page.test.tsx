// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AssistantAuthoringProvider, useAssistantAuthoring } from "../../components/assistant-authoring-context";
import { colleagueQueryKey, type ColleagueApi, type FormationSource, type LearningOperation } from "../../store/colleague-store";
import { FormationPage } from "./formation-page";

const scope = { ownerId: "alice", workspaceId: "ws1" };
const source: FormationSource = { employeeId: "worker", entryId: "method", revision: 3, employeeName: "发布检查员工", title: "核对回滚路径", content: "发布前核对回滚路径与权限。", kind: "method", state: "active", evidenceIds: ["work1"], available: true };
const preview: LearningOperation = { id: "op1", employeeId: "root", goal: "负责发布前检查", revision: 2, stage: "等待确认方案", phase: "analysis", status: "awaiting_confirmation", coverage: "已选择 1 条经验来源", errors: [], outputs: [], retryable: false, sourceDetails: [source], plan: { name: "发布准备员工", responsibility: "负责发布前检查", skills: [{ name: "回滚路径检查", description: "检查发布的回滚条件", sourceKeys: ["worker/method"] }] } };
function createApi() {
  return {
    formationSources: vi.fn().mockResolvedValue({ items: [source], page: 1, size: 10, total: 1 }),
    formations: vi.fn().mockResolvedValue({ items: [preview], page: 1, size: 5, total: 1 }),
    form: vi.fn().mockResolvedValue(preview), learning: vi.fn().mockResolvedValue(preview),
    confirmFormation: vi.fn().mockResolvedValue({ ...preview, revision: 3, phase: "creation", status: "running", stage: "生成技能" }),
    retry: vi.fn().mockResolvedValue({ ...preview, revision: 4, status: "running" }),
  } as unknown as ColleagueApi;
}
function Surface({ api }: { api: ColleagueApi }) {
  const { search } = useLocation();
  return <><output aria-label="当前地址">{search}</output><FormationPage scope={scope} api={api} /></>;
}
let authoring: ReturnType<typeof useAssistantAuthoring> = null;
function AuthoringProbe() {
  authoring = useAssistantAuthoring();
  return null;
}
function show(api: ColleagueApi, route = "/w/ws1/my-ai?create=experience") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  authoring = null;
  return { client, ...render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[route]}><AssistantAuthoringProvider><AuthoringProbe /><Surface api={api} /></AssistantAuthoringProvider></MemoryRouter></QueryClientProvider>) };
}
afterEach(cleanup);

describe("从工作经验创建员工工作面", () => {
  it("单字段分区只显示一次职责标签，并保持输入和起草入口可访问", () => {
    show(createApi());
    expect(screen.getAllByText("员工负责什么", { exact: true })).toHaveLength(1);
    expect(screen.queryByRole("heading", { name: "员工负责什么" })).toBeNull();
    const field = screen.getByRole("textbox", { name: "员工负责什么" });
    expect(screen.getByLabelText("员工负责什么")).toBe(field);
    expect(screen.getByRole("button", { name: "帮我起草：员工负责什么" })).toBeTruthy();
  });
  it("目标字段通过全局助手发起润色，明确采用后只回填草稿", async () => {
    const api = createApi(); show(api); const user = userEvent.setup();
    const goal = screen.getByRole("textbox", { name: "员工负责什么" });
    await user.type(goal, "负责发布前检查");
    await user.click(screen.getByRole("button", { name: "AI 润色：员工负责什么" }));
    const task = authoring?.task;
    expect(task).toMatchObject({ label: "员工负责什么", purpose: "responsibility", value: "负责发布前检查", maxLength: 4000 });
    expect(goal).toHaveProperty("value", "负责发布前检查");
    expect(api.form).not.toHaveBeenCalled();
    let result = "";
    await act(async () => { result = task!.apply("清楚的职责"); });
    expect(result).toBe("applied");
    expect(goal).toHaveProperty("value", "清楚的职责");
    expect(api.form).not.toHaveBeenCalled();
    expect(api.confirmFormation).not.toHaveBeenCalled();
  });
  it("润色后目标草稿继续变化时拒绝覆盖", async () => {
    const api = createApi(); show(api); const user = userEvent.setup();
    const goal = screen.getByRole("textbox", { name: "员工负责什么" });
    await user.type(goal, "原始目标");
    await user.click(screen.getByRole("button", { name: "AI 润色：员工负责什么" }));
    const task = authoring?.task;
    expect(task?.value).toBe("原始目标");
    await user.type(goal, "，新增约束");
    expect(task!.apply("旧建议")).toBe("conflict");
    expect(goal).toHaveProperty("value", "原始目标，新增约束");
    expect(api.form).not.toHaveBeenCalled();
    expect(api.confirmFormation).not.toHaveBeenCalled();
  });
  it("目标与来源必填，分析后展示真实方案，明确确认才创建", async () => {
    const api = createApi(); show(api); const user = userEvent.setup();
    const analyze = await screen.findByRole("button", { name: "分析所选经验" });
    expect(analyze.hasAttribute("disabled")).toBe(true);
    expect(screen.getByText("职责").getAttribute("aria-current")).toBe("step");
    await user.type(screen.getByRole("textbox", { name: "员工负责什么" }), "负责发布前检查");
    expect(analyze.hasAttribute("disabled")).toBe(true);
    await user.click(await screen.findByRole("checkbox", { name: "选择 核对回滚路径" }));
    await user.click(analyze);
    expect(await screen.findByRole("heading", { name: "确认员工方案" })).toBeTruthy();
    expect(screen.getByText("员工方案").getAttribute("aria-current")).toBe("step");
    expect(screen.getByText("发布准备员工")).toBeTruthy(); expect(screen.getByText("回滚路径检查")).toBeTruthy();
    expect(api.confirmFormation).not.toHaveBeenCalled();
    expect(api.form).toHaveBeenCalledWith(expect.objectContaining({ goal: "负责发布前检查", requireConfirmation: true, experienceRefs: [{ employeeId: "worker", entryId: "method", revision: 3 }], idempotencyKey: expect.any(String) }));
    await user.dblClick(screen.getByRole("button", { name: "确认方案并创建员工" }));
    await waitFor(() => expect(api.confirmFormation).toHaveBeenCalledTimes(1));
    expect(api.confirmFormation).toHaveBeenCalledWith(expect.objectContaining({ operationId: "op1", employeeId: "root", expectedRevision: 2 }));
  });
  it("分页真实查询，跨页选择保留且候选经验禁选", async () => {
    const api = createApi();
    vi.mocked(api.formationSources!).mockImplementation(async input => ({ items: input.page === 1 ? [source] : [{ ...source, entryId: "candidate", title: "未验证方法", available: false, unavailableReason: "needs_validation", state: "candidate" }], total: 11, page: input.page, size: input.size }));
    show(api); const user = userEvent.setup();
    await user.click(await screen.findByRole("checkbox", { name: "选择 核对回滚路径" }));
    await user.click(screen.getByRole("button", { name: "下一页" }));
    expect((await screen.findByRole("checkbox", { name: "选择 未验证方法" })).hasAttribute("disabled")).toBe(true);
    expect(screen.getByText("尚待验证，暂不能用于创建")).toBeTruthy();
    expect(screen.getByRole("button", { name: "移除 核对回滚路径" })).toBeTruthy();
    expect(api.formationSources).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2, size: 10, ...scope }), expect.any(AbortSignal));
  });
  it("来源错误与空分开并可重新读取", async () => {
    const api = createApi(); vi.mocked(api.formationSources!).mockRejectedValueOnce({ status: 503 }); show(api);
    expect(await screen.findByText("工作经验读取失败")).toBeTruthy(); expect(screen.queryByText("还没有已保存的工作经验")).toBeNull();
    vi.mocked(api.formationSources!).mockResolvedValue({ items: [], total: 0, page: 1, size: 10 });
    await userEvent.setup().click(screen.getByRole("button", { name: "重新读取" }));
    expect(await screen.findByText("还没有已保存的工作经验")).toBeTruthy(); expect(api.form).not.toHaveBeenCalled();
  });
  it("刷新深链只读操作，保留来源和产物，部分失败按版本重试", async () => {
    const api = createApi();
    vi.mocked(api.learning).mockResolvedValue({ ...preview, revision: 4, phase: "creation", status: "partial", stage: "创建角色", retryable: true, errors: ["角色依赖尚未授权"], outputs: [{ kind: "skill", label: "回滚检查技能", href: "/w/ws1/marketplace?asset=skill1" }] });
    show(api, "/w/ws1/my-ai?operation=op1&operationEmployee=root");
    expect(await screen.findByRole("link", { name: "回滚检查技能" })).toHaveProperty("href", expect.stringContaining("asset=skill1"));
    expect(screen.getByRole("heading", { name: "所选经验来源" })).toBeTruthy();
    expect(screen.getByText("角色依赖尚未授权")).toBeTruthy(); expect(api.form).not.toHaveBeenCalled(); expect(api.confirmFormation).not.toHaveBeenCalled();
    await userEvent.setup().click(screen.getByRole("button", { name: "重试失败阶段" }));
    await waitFor(() => expect(api.retry).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 4, operationId: "op1", employeeId: "root" })));
  });
  it("提交失败保留输入与选择，重试复用幂等键，键盘可选择来源", async () => {
    const api = createApi(); vi.mocked(api.form).mockRejectedValueOnce({ status: 503 }); show(api); const user = userEvent.setup();
    await user.type(screen.getByRole("textbox", { name: "员工负责什么" }), "负责发布前检查");
    (await screen.findByRole("checkbox", { name: "选择 核对回滚路径" })).focus(); await user.keyboard(" ");
    const analyze = screen.getByRole("button", { name: "分析所选经验" }); await user.click(analyze); await screen.findByRole("alert");
    expect(screen.getByRole("textbox", { name: "员工负责什么" })).toHaveProperty("value", "负责发布前检查");
    await user.click(analyze); await screen.findByRole("heading", { name: "确认员工方案" });
    expect(vi.mocked(api.form).mock.calls[0][0].idempotencyKey).toBe(vi.mocked(api.form).mock.calls[1][0].idempotencyKey);
  });
  it("来源版本变化隐藏方案后可重新选择，保留职责并重新分析新版本", async () => {
    const api = createApi();
    vi.mocked(api.learning).mockResolvedValue({ ...preview, plan: undefined, errors: ["经验版本已更新，请重新选择并分析"], sourceDetails: [{ ...source, available: false, unavailableReason: "revision_changed" }] });
    vi.mocked(api.formationSources!).mockResolvedValue({ items: [{ ...source, revision: 4 }], total: 1, page: 1, size: 10 });
    show(api, "/w/ws1/my-ai?operation=op1&operationEmployee=root");
    expect(await screen.findByText("方案尚不可用，请重新读取操作状态。")).toBeTruthy();
    expect(screen.getAllByText("经验版本已更新，请重新选择并分析").length).toBeGreaterThan(0);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "重新选择经验" }));
    expect(await screen.findByRole("textbox", { name: "员工负责什么" })).toHaveProperty("value", preview.goal);
    expect(screen.getByLabelText("当前地址").textContent).toBe("?section=employees&create=experience");
    expect(screen.queryByRole("heading", { name: "确认员工方案" })).toBeNull();
    expect(screen.getByRole("button", { name: "分析所选经验" }).hasAttribute("disabled")).toBe(true);
    expect(api.form).not.toHaveBeenCalled(); expect(api.confirmFormation).not.toHaveBeenCalled();
    await user.click(await screen.findByRole("checkbox", { name: "选择 核对回滚路径" }));
    await user.click(screen.getByRole("button", { name: "分析所选经验" }));
    await waitFor(() => expect(api.form).toHaveBeenCalledWith(expect.objectContaining({ goal: preview.goal, requireConfirmation: true, experienceRefs: [{ employeeId: "worker", entryId: "method", revision: 4 }] })));
  });
  it("确认冲突后可只重新读取状态，不自动再次提交", async () => {
    const api = createApi(); vi.mocked(api.confirmFormation!).mockRejectedValue({ status: 409 });
    show(api, "/w/ws1/my-ai?operation=op1&operationEmployee=root"); const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "确认方案并创建员工" }));
    await screen.findByRole("button", { name: "重新读取状态" });
    vi.mocked(api.learning).mockResolvedValue({ ...preview, status: "needs_validation", plan: undefined, errors: ["部分经验来源当前不可访问，请重新选择来源"] });
    await user.click(screen.getByRole("button", { name: "重新读取状态" }));
    expect(await screen.findByText("部分经验来源当前不可访问，请重新选择来源")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重新选择经验" })).toBeTruthy();
    expect(api.confirmFormation).toHaveBeenCalledTimes(1); expect(api.form).not.toHaveBeenCalled();
  });
  it.each([false, true])("缺失或不可用的方案来源阻止确认，available=%s", async available => {
    const api = createApi();
    vi.mocked(api.learning).mockResolvedValue({ ...preview, sourceDetails: available ? [] : [{ ...source, available: false, unavailableReason: "revision_changed" }] });
    show(api, "/w/ws1/my-ai?operation=op1&operationEmployee=root");
    expect((await screen.findByRole("button", { name: "确认方案并创建员工" })).hasAttribute("disabled")).toBe(true);
    expect(screen.getByText("部分经验来源当前不可访问，请重新选择来源")).toBeTruthy();
    expect(api.confirmFormation).not.toHaveBeenCalled();
  });
  it("已进入创建阶段的失败操作不能改选来源", async () => {
    const api = createApi(); vi.mocked(api.learning).mockResolvedValue({ ...preview, status: "failed", phase: "creation", retryable: true });
    show(api, "/w/ws1/my-ai?operation=op1&operationEmployee=root");
    await screen.findByRole("button", { name: "重试失败阶段" });
    expect(screen.queryByRole("button", { name: "重新选择经验" })).toBeNull();
  });

  it("确认写入期间暂停失效刷新，延迟旧GET不能覆盖新回执", async () => {
    const api = createApi();
    let finishConfirmation!: (value: LearningOperation) => void;
    let finishOldRead!: (value: LearningOperation) => void;
    const creation: LearningOperation = { ...preview, revision: 3, status: "running", phase: "creation", stage: "生成技能" };
    vi.mocked(api.confirmFormation!).mockImplementation(() => new Promise(resolve => { finishConfirmation = resolve; }));
    const { client } = show(api, "/w/ws1/my-ai?operation=op1&operationEmployee=root");
    await userEvent.setup().click(await screen.findByRole("button", { name: "确认方案并创建员工" }));
    await waitFor(() => expect(api.confirmFormation).toHaveBeenCalledTimes(1));
    const queryKey = colleagueQueryKey(scope, "formation", "root", "op1");
    await act(async () => { await client.invalidateQueries({ queryKey }); });
    expect(api.learning).toHaveBeenCalledTimes(1);
    // 模拟另一个观察者已经派发、忽略 AbortSignal 的旧读取。
    const oldRead = client.fetchQuery({ queryKey, queryFn: () => new Promise<LearningOperation>(resolve => { finishOldRead = resolve; }) }).catch(() => undefined);
    vi.mocked(api.learning).mockResolvedValue(creation);
    await act(async () => { finishConfirmation(creation); });
    await screen.findByText("生成技能");
    await act(async () => { finishOldRead(preview); await oldRead; });
    expect(screen.getByText("生成技能")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "确认方案并创建员工" })).toBeNull();
    expect(client.getQueryData<LearningOperation>(queryKey)?.revision).toBe(3);
    expect(api.confirmFormation).toHaveBeenCalledTimes(1);
  });

});
