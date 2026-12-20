import { LocalizedError, formatTranslatedError } from "./i18n-errors";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpClient } from "../api/client";
import { translate } from "./i18n";
import { localizeColleague } from "./i18n/chat-colleague-projection";
import { mapEmployee, colleagueApi } from "./colleague-api";
import { getMarketplaceAsset } from "./http-api";
vi.mock("../api/client", () => ({ httpClient: vi.fn() }));
vi.mock("./http-api", () => ({ getMarketplaceAsset: vi.fn() }));
const scope = { ownerId: "alice", workspaceId: "ws1" };
const entry = {
  id: "entry1",
  employeeId: "employee1",
  title: "访问检查",
  content: "先确认授权",
  kind: "instruction",
  state: "active",
  revision: 3,
  evidenceIds: ["evidence1", "restricted-evidence"],
  workspaceId: "ws1",
  updatedAt: "2026-10-02",
};
const envelope = (data: unknown) => ({ code: "ok", info: "", data });
beforeEach(() => vi.resetAllMocks());
describe("员工 OpenAPI 适配边界", () => {


  it("头像通过生成客户端提交CAS和幂等键，读取与语言切换保留服务端头像", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope({ employeeId: "employee1", avatarPreset: "cloud-rose", revision: 2 }));
    await colleagueApi.setAvatar!({ employeeId: "employee1", expectedRevision: 1, avatarPreset: "cloud-rose", idempotencyKey: "avatar-1" });
    const [url, init] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe("/api/v1/employees/set-avatar");
    expect(init.method).toBe("POST");
    expect(init.headers).toMatchObject({ "Idempotency-Key": "avatar-1" });
    expect(JSON.parse(init.body as string)).toEqual({ employeeId: "employee1", expectedRevision: 1, avatarPreset: "cloud-rose" });
    const mapped = mapEmployee({ employeeId: "employee1", displayName: "Reviewer", kind: "professional", lifecycle: "active", revision: 2, readiness: { state: "ready", reasons: [] }, avatarPreset: "cloud-rose" });
    expect(mapped.avatarPreset).toBe("cloud-rose");
    expect(localizeColleague(mapped, translate.bind(null, "en")).avatarPreset).toBe("cloud-rose");
  });

  it("市场投影保留共享定义指针，语言切换不丢失", () => {
    const mapped = mapEmployee({ employeeId: "employee1", displayName: "Reviewer", kind: "professional", lifecycle: "active", revision: 2, readiness: { state: "ready", reasons: [] }, shareAssetId: "shared" });
    for (const employee of [mapped, localizeColleague(mapped, translate.bind(null, "en"))]) {
      expect(employee).toMatchObject({ shareAssetId: "shared" });
    }
  });

  it("复制提交来源员工、新名称与幂等键，并保留来源引用", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope({ employeeId: "copied", displayName: "发布员工副本", kind: "professional", lifecycle: "active", revision: 1, readiness: { state: "ready", reasons: [] }, sourceEmployeeId: "employee1", canTrain: true }));
    const copied = await colleagueApi.copy!({ ...scope, sourceEmployeeId: "employee1", displayName: "发布员工副本", idempotencyKey: "copy-1" });
    const [url, init] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe("/api/v1/employees/copy");
    expect(init.method).toBe("POST");
    expect(init.headers).toMatchObject({ "Idempotency-Key": "copy-1" });
    expect(JSON.parse(init.body as string)).toEqual({ sourceEmployeeId: "employee1", displayName: "发布员工副本", workspaceId: "ws1" });
    expect(copied.sourceEmployeeId).toBe("employee1");
    expect(copied.canTrain).toBe(true);
  });

  it.each([undefined, "root", "professional"] as const)("员工类别 %s 在服务端计数与分页前过滤", async (kind) => {
    vi.mocked(httpClient).mockResolvedValue({ ...envelope([]), total: 23 });
    const signal = new AbortController().signal;
    const result = await colleagueApi.list({ ...scope, page: 2, size: 10, ...(kind ? { kind } : {}) }, signal);
    const [url, options] = vi.mocked(httpClient).mock.calls[0];
    const query = new URL(url, "https://fixture.local").searchParams;
    expect(query.get("kind")).toBe(kind ?? null);
    expect(query.get("page")).toBe("2");
    expect(query.get("size")).toBe("10");
    expect(query.get("workspaceId")).toBe("ws1");
    expect(query.has("ownerId")).toBe(false);
    expect(options.signal).toBe(signal);
    expect(result).toEqual({ items: [], page: 2, size: 10, total: 23 });
  });

  it("所有受权经验不错误缩为当前 Workspace，显式范围在服务端分页前过滤", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope({ items: [], total: 0 }));
    const signal = new AbortController().signal;
    await colleagueApi.experience(
      { ...scope, employeeId: "employee1", size: 20, scope: "all", status: "all" },
      signal,
    );
    const all = new URL(
      vi.mocked(httpClient).mock.calls[0][0],
      "https://fixture.local",
    );
    expect(all.searchParams.has("workspaceId")).toBe(false);
    expect(all.searchParams.has("scope")).toBe(false);
    await colleagueApi.experience(
      { ...scope, employeeId: "employee1", size: 20, scope: "project", status: "excluded" },
      signal,
    );
    const project = new URL(
      vi.mocked(httpClient).mock.calls[1][0],
      "https://fixture.local",
    );
    expect(project.searchParams.get("workspaceId")).toBe("ws1");
    expect(project.searchParams.get("scope")).toBe("project");
    expect(project.searchParams.get("state")).toBe("excluded");
  });
  it("纠正提交真实版本与来源范围，不将范围显示名称作为协议字段", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope(entry));
    await colleagueApi.correct({
      ...scope,
      employeeId: "employee1",
      entryId: "entry1",
      expectedRevision: 3,
      title: "访问检查",
      content: "重写规则",
      scope: "显示用名称",
      executionScope: { workspaceId: "source-ws", projectId: "project1" },
      idempotencyKey: "correct-1",
    });
    const [url, init] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe("/api/v1/employees/correct-experience");
    expect(JSON.parse(init.body as string)).toEqual({
      employeeId: "employee1",
      entryId: "entry1",
      expectedRevision: 3,
      title: "访问检查",
      content: "重写规则",
      workspaceId: "source-ws",
      projectId: "project1",
    });
    expect(new Headers(init.headers).get("Idempotency-Key")).toBe("correct-1");
  });
  it("候选缺真实采用与检查证据时显示待验证，保留覆盖与经验版本，不能当完成", async () => {
    vi.mocked(httpClient).mockResolvedValue(
      envelope({
        id: "op1",
        employeeId: "root1",
        request: { name: "培养检查员" },
        state: "needs_validation",
        revision: 4,
        artifacts: [],
        experienceRefs: [
          {
            employeeId: "root1",
            entryId: "entry1",
            revision: 3,
            workspaceId: "source-ws",
          },
        ],
        coverage: {
          sourcesScanned: 6,
          sourcesCaptured: 4,
          scanComplete: true,
          unavailable: ["ws2"],
        },
        failureCode: "learning.needs_validation",
      }),
    );
    const result = await colleagueApi.learning(
      { ...scope, operationId: "op1", employeeId: "root1" },
      new AbortController().signal,
    );
    expect(result.status).toBe("needs_validation");
    expect(result.outputs).toEqual([]);
    const english = localizeColleague(result, (key, values) => translate("en", key, values));
    expect(english.stage).toBe("Awaiting real-work adoption and verification evidence");
    expect(english.coverage).toContain("6");
    expect(english.coverage).not.toContain("已扫描");
    expect(result.coverage).toContain("已扫描");
    expect(result.coverage).toContain("已扫描 6 项，已采集 4 项");
    expect(result.sources?.[0]).toMatchObject({
      label: "root1 / entry1 · 版本 3",
      href: "/w/source-ws/my-ai?employee=root1&tab=memory",
    });
    expect(result.errors).toContain("来源不可访问：ws2");
    expect(result.retryable).toBe(true);
  });
  it("缺少个人 Key 时说明配置位置并保留主动重试入口", async () => {
    vi.mocked(httpClient).mockResolvedValue(envelope({
      id: "op-key", employeeId: "root1", state: "failed", revision: 2,
      request: { name: "形成检查方法" }, artifacts: [], failureCode: "learning.personal_credential_required",
    }));
    const result = await colleagueApi.learning({ ...scope, operationId: "op-key", employeeId: "root1" }, new AbortController().signal);
    expect(result.errors.join(" ")).toContain("自己的 API Key");
    expect(result.errors.join(" ")).toContain("连接器");
    expect(result.retryable).toBe(true);
    const english = localizeColleague(result, (key, values) => translate("en", key, values));
    expect(english.errors.join(" ")).toContain("your own API Key");
  });
  it("历史传递游标，正文版本与当前来源分开返回", async () => {
    vi.mocked(httpClient).mockImplementation(async url => url.includes("experience-history")
      ? envelope({items:[{id:"event1",revision:2,content:"旧正文",event:"UPDATE",updatedAt:"2026-10-01"}],nextCursor:"25"})
      : envelope([{id:"evidence1",employeeId:"employee1",workId:"task1",source:{workspaceId:"source-ws",taskId:"task1",turnId:"attempt1"}},{id:"foreign",employeeId:"other",source:{taskId:"secret"}}]));
    const result=await colleagueApi.history({...scope,employeeId:"employee1",entryId:"entry1",cursor:"5",evidenceRefs:["evidence1","foreign"]},new AbortController().signal);
    expect(result.items).toEqual([{revision:2,title:"UPDATE",content:"旧正文",evidenceRefs:[]}]);
    expect(result.nextCursor).toBe("25");expect(result.currentSources).toHaveLength(1);
    expect(vi.mocked(httpClient).mock.calls[0][0]).toContain("cursor=5");
  });
  it("来源读取失败不伪造空证据成功",async()=>{
    vi.mocked(httpClient).mockImplementation(async url=>{if(url.includes("experience-history"))return envelope({items:[],nextCursor:""});throw new Error("unavailable");});
    await expect(colleagueApi.history({...scope,employeeId:"employee1",entryId:"entry1"},new AbortController().signal)).rejects.toThrow("unavailable");
  });
  it("工作记录用证据 ID 区分同 Task Attempt，并链接真实 Task；旧 Chat 保持兼容", async () => {
    vi.mocked(httpClient).mockResolvedValue({ ...envelope([
        { evidenceId: "evidence-a", workId: "task-1", taskId: "task-1", workspaceId: "source-ws", conversationId: "task:task-1", turnId: "attempt-1", outcome: "failure" },
        { evidenceId: "evidence-b", workId: "task-1", taskId: "task-1", workspaceId: "source-ws", conversationId: "task:task-1", turnId: "attempt-2", outcome: "success" },
        { workId: "work-2", workspaceId: "source-ws", conversationId: "chat-1", turnId: "turn-3", outcome: "success" },
      ]),
      total: 3,
    });
    const page = await colleagueApi.records({ ...scope, employeeId: "employee1", page: 1, size: 20 }, new AbortController().signal);
    expect(page.items.map((record) => record.id)).toEqual(["evidence-a", "evidence-b", expect.stringContaining("source:")]);
    expect(page.items.slice(0, 2).map((record) => record.href)).toEqual(["/w/source-ws/tasks/task-1", "/w/source-ws/tasks/task-1"]);
    expect(page.items.slice(0, 2).map(record => record.sourceChat)).toEqual([undefined, undefined]);
    expect(page.items.slice(0, 2).map(record => record.taskHref)).toEqual(["/w/source-ws/tasks/task-1", "/w/source-ws/tasks/task-1"]);
    expect(page.items[2].sourceChat).toMatchObject({ conversationId: "chat-1", turnId: "turn-3", workspaceId: "source-ws" });
    expect(page.items[0].details).toEqual(["Task task-1", "执行记录 attempt-1"]);
    expect(page.items[1].details).toEqual(["Task task-1", "执行记录 attempt-2"]);
    expect(page.items[2].href).toBe("/w/source-ws/chat?mode=agent&conversation=chat-1&turn=turn-3");
    expect(page.items[2].details).toEqual(["Turn turn-3"]);
  });
  it("未关联独立工作的记录使用真实请求标题、会话和发起人，消息优先于轮次定位", async () => {
    vi.mocked(httpClient).mockResolvedValue({ ...envelope([
      { evidenceId: "weather", workId: "", title: "查询北京明天的天气", sourceTitle: "周末出行安排", sourceUserName: "验收用户", sourceMessageId: "message /1", workspaceId: "source-ws", conversationId: "chat-1", turnId: "turn-1", outcome: "success" },
      { evidenceId: "trip", workId: "", title: "根据天气调整出行时间", sourceTitle: "周末出行安排", sourceUserName: "验收用户", sourceMessageId: "message-2", workspaceId: "source-ws", conversationId: "chat-1", turnId: "turn-2", outcome: "failure" },
      { evidenceId: "task", workId: "task-1", taskId: "task-1", title: "核对发布前检查结果", sourceTitle: "不能冒充聊天来源", sourceMessageId: "synthetic-message", workspaceId: "source-ws", conversationId: "task:task-1", outcome: "success" },
    ]), total: 3 });
    const page = await colleagueApi.records({ ...scope, employeeId: "employee1", page: 1, size: 3 }, new AbortController().signal);
    expect(page.items.map(record => record.goal)).toEqual(["查询北京明天的天气", "根据天气调整出行时间", "核对发布前检查结果"]);
    expect(page.items[0].sourceChat).toEqual({ workspaceId: "source-ws", conversationId: "chat-1", turnId: "turn-1", messageId: "message /1", title: "周末出行安排", userName: "验收用户" });
    expect(page.items[0].href).toBe("/w/source-ws/chat?mode=agent&conversation=chat-1&message=message+%2F1");
    expect(page.items[1].status).toBe("failure");
    expect(page.items[2].sourceChat).toBeUndefined();
    expect(page.items[2].taskHref).toBe("/w/source-ws/tasks/task-1");
    expect(localizeColleague(page.items[0], (key, values) => translate("en", key, values)).goal).toBe("查询北京明天的天气");
  });
  it("没有可读标题时如实提示缺失，语言切换不拿内部编号冒充内容", async () => {
    vi.mocked(httpClient).mockResolvedValue({ ...envelope([
      { evidenceId: "old", workId: "internal-work-id", title: "  ", workspaceId: "source-ws", conversationId: "legacy-chat", turnId: "legacy-turn" },
      { evidenceId: "unknown", workId: "" },
    ]), total: 2 });
    const page = await colleagueApi.records({ ...scope, employeeId: "employee1", page: 1, size: 3 }, new AbortController().signal);
    expect(page.items.map(record => record.goal)).toEqual(["工作内容暂不可用", "工作内容暂不可用"]);
    expect(localizeColleague(page.items[0], (key, values) => translate("en", key, values)).goal).toBe("Work details unavailable");
    expect(page.items[0].href).toBe("/w/source-ws/chat?mode=agent&conversation=legacy-chat&turn=legacy-turn");
    expect(page.items[1].sourceChat).toBeUndefined();
    expect(page.items[1].href).toBeUndefined();
  });
  it("旧记录缺证据 ID 时仍用来源组合区分同 Work 的多个 Attempt", async () => {
    vi.mocked(httpClient).mockResolvedValue({ ...envelope([
      { workId: "task-1", taskId: "task-1", workspaceId: "ws1", conversationId: "task:task-1", turnId: "attempt-1" },
      { workId: "task-1", taskId: "task-1", workspaceId: "ws1", conversationId: "task:task-1", turnId: "attempt-2" },
    ]), total: 2 });
    const page = await colleagueApi.records({ ...scope, employeeId: "employee1", page: 1, size: 20 }, new AbortController().signal);
    expect(page.items[0].id).toMatch(/^source:/);
    expect(page.items[1].id).toMatch(/^source:/);
    expect(page.items[0].id).not.toBe(page.items[1].id);
  });

});

describe("员工服务异常与缓存展示边界", () => {
  const wire = { employeeId: "root-1", displayName: "我的昵称", kind: "root", lifecycle: "active", revision: 1001, readiness: { state: "ready", reasons: [] } };
  it.each([
    ["缺少对象", null], ["文本类型无效", { ...wire, employeeId: 12 }],
    ["版本不可用", { ...wire, revision: -1 }], ["原因列表格式无效", { ...wire, readiness: { state: "ready", reasons: {} } }],
    ["未来状态不可猜测", { ...wire, readiness: { state: "future-state" } }],
  ])("%s 返回可重译的错误，不把错误数据变成员工记录", async (_, data) => {
    vi.mocked(httpClient).mockResolvedValue(envelope(data));
    const error = await colleagueApi.get({ ...scope, employeeId: "root-1" }, new AbortController().signal).catch(error => error);
    expect(error).toBeInstanceOf(LocalizedError);
    expect(formatTranslatedError((key, values) => translate("zh-CN", key, values), error)).toMatch(/[\u4e00-\u9fff]/);
    expect(formatTranslatedError((key, values) => translate("en", key, values), error)).not.toMatch(/[\u4e00-\u9fff]/);
  });
  it("列表保留用户姓名，已缓存经验仅重译系统范围和待验证提示", async () => {
    vi.mocked(httpClient).mockResolvedValueOnce({ ...envelope([wire]), total: 1 }).mockResolvedValueOnce(envelope({ items: [{ ...entry, state: "candidate", workspaceId: "", projectId: "" }], total: 1 }));
    const employees = await colleagueApi.list({ ...scope, page: 1, size: 20 }, new AbortController().signal);
    expect(employees.items[0].name).toBe("我的昵称");
    const result = await colleagueApi.experience({ ...scope, employeeId: "root-1", size: 20, scope: "all", status: "all" }, new AbortController().signal);
    const cached = result.items[0];
    const english = localizeColleague(cached, (key, values) => translate("en", key, values));
    expect(english.scope).toBe("Personal general scope");
    expect(english.gaps[0]).not.toMatch(/[\u4e00-\u9fff]/);
    expect(english.title).toBe("访问检查");
    expect(english.content).toBe("先确认授权");
    expect(cached.scope).toBe("本人通用");
  });
  it("缺根员工时不提交形成操作，无法识别的阶段和产物也不假称完成", async () => {
    vi.mocked(httpClient).mockResolvedValueOnce(envelope([{ ...wire, kind: "professional" }]));
    await expect(colleagueApi.form({ ...scope, goal: "整理经验", idempotencyKey: "form-1" })).rejects.toBeInstanceOf(LocalizedError);
    expect(httpClient).toHaveBeenCalledTimes(1);
    vi.mocked(httpClient).mockResolvedValueOnce(envelope({ id: "op-1", request: { name: "用户目标" }, state: "future-stage", revision: 1 }));
    await expect(colleagueApi.learning({ ...scope, employeeId: "root-1", operationId: "op-1" }, new AbortController().signal)).rejects.toBeInstanceOf(LocalizedError);
    vi.mocked(httpClient).mockResolvedValueOnce(envelope({ id: "op-1", request: { name: "用户目标" }, state: "completed", revision: 1, artifacts: [{ kind: "future-artifact" }] }));
    await expect(colleagueApi.learning({ ...scope, employeeId: "root-1", operationId: "op-1" }, new AbortController().signal)).rejects.toBeInstanceOf(LocalizedError);
  });

});

it("员工保存提交当前配置，模板雇用只提交模板ID", async () => {
  const configuration = { responsibility: "检查发布", instructions: "检查产物", capabilities: [] };
  const value = { employeeId: "worker", ownerUserId: "alice", kind: "professional", displayName: "发布员工", lifecycle: "active", revision: 2, readiness: { state: "ready", reasons: [] }, configuration, templateId: "template" };
  vi.mocked(httpClient).mockResolvedValue(envelope(value));
  const saved = await colleagueApi.save({ ...scope, employeeId: "worker", expectedRevision: 1, displayName: "发布员工", configuration, idempotencyKey: "save" });
  expect(saved.configuration).toMatchObject(configuration);
  expect(httpClient).toHaveBeenLastCalledWith("/api/v1/employees/save", expect.objectContaining({ body: JSON.stringify({ employeeId: "worker", expectedRevision: 1, displayName: "发布员工", configuration, workspaceId: "ws1" }) }));
  await colleagueApi.hire({ ...scope, templateId: "template", idempotencyKey: "hire" });
  expect(httpClient).toHaveBeenLastCalledWith("/api/v1/employees/hire", expect.objectContaining({ body: JSON.stringify({ templateId: "template", workspaceId: "ws1" }) }));
  expect(getMarketplaceAsset).not.toHaveBeenCalled();
});

it("创建员工不提交 employeeId，使用零修订与稳定幂等键交给服务端生成", async () => {
  const configuration = { responsibility: "检查发布", instructions: "检查产物", capabilities: [] };
  vi.mocked(httpClient).mockResolvedValue(envelope({ employeeId: "created", ownerUserId: "alice", kind: "professional", displayName: "新员工", lifecycle: "active", revision: 1, readiness: { state: "ready", reasons: [] }, configuration, canTrain: true }));
  const created = await colleagueApi.save({ ...scope, expectedRevision: 0, displayName: "新员工", configuration, idempotencyKey: "employee-create" });
  const [url, init] = vi.mocked(httpClient).mock.calls[0];
  expect(url).toBe("/api/v1/employees/save");
  expect(init.headers).toMatchObject({ "Idempotency-Key": "employee-create" });
  expect(JSON.parse(init.body as string)).toEqual({ expectedRevision: 0, displayName: "新员工", configuration, workspaceId: "ws1" });
  expect(init.body as string).not.toContain("employeeId");
  expect(created).toMatchObject({ id: "created", canTrain: true });
});

it("共享提交当前员工修订与范围，返回自动选定的市场资产和最新员工", async () => {
  vi.mocked(httpClient).mockResolvedValue(envelope({ employee: { employeeId: "employee1", ownerUserId: "alice", kind: "professional", displayName: "发布员工", lifecycle: "active", revision: 4, readiness: { state: "ready", reasons: [] }, canTrain: true }, assetId: "asset-1", releaseId: "release-1", version: "1.2.0" }));
  const shared = await colleagueApi.share!({ ...scope, employeeId: "employee1", expectedRevision: 3, scope: "workspace", idempotencyKey: "share-1" });
  const [url, init] = vi.mocked(httpClient).mock.calls[0];
  expect(url).toBe("/api/v1/employees/share");
  expect(init.headers).toMatchObject({ "Idempotency-Key": "share-1" });
  expect(JSON.parse(init.body as string)).toEqual({ employeeId: "employee1", expectedRevision: 3, scope: "workspace", workspaceId: "ws1" });
  expect(shared).toMatchObject({ assetId: "asset-1", releaseId: "release-1", version: "1.2.0", employee: { id: "employee1", revision: 4 } });
});

it("训练仍提交当前员工修订与确认要求，停用恢复保留CAS", async () => {
  vi.mocked(httpClient).mockResolvedValue(envelope({ id: "op", employeeId: "employee1", revision: 1, state: "queued", request: { workspaceId: "ws1", intent: "训练", training: true }, artifacts: [] }));
  await colleagueApi.form({ ...scope, employeeId: "employee1", goal: "训练", training: true, expectedEmployeeRevision: 7, requireConfirmation: true, idempotencyKey: "train-key" });
  expect(JSON.parse(vi.mocked(httpClient).mock.calls[0][1].body as string)).toMatchObject({ employeeId: "employee1", training: true, expectedEmployeeRevision: 7, requireConfirmation: true });
  vi.mocked(httpClient).mockResolvedValue(envelope({ employeeId: "employee1", revision: 8, lifecycle: "retired" }));
  await colleagueApi.retire({ employeeId: "employee1", expectedRevision: 7, idempotencyKey: "retire-key" });
  expect(JSON.parse(vi.mocked(httpClient).mock.calls[1][1].body as string)).toEqual({ employeeId: "employee1", expectedRevision: 7 });
  await colleagueApi.restore({ employeeId: "employee1", expectedRevision: 8, idempotencyKey: "restore-key" });
  expect(JSON.parse(vi.mocked(httpClient).mock.calls[2][1].body as string)).toEqual({ employeeId: "employee1", expectedRevision: 8 });
});

it("创建前试做只提交草稿，不发送幂等键，也不创建员工", async () => {
  const configuration = { responsibility: "检查发布", instructions: "检查产物", capabilities: [] };
  const preview = { output: "已检查", model: "gateway/model", dependencies: [{ kind: "mcp", name: "repo", status: "not_connected", reason: "mcp_not_connected" }], limitations: ["未连接 MCP"], persisted: false };
  vi.mocked(httpClient).mockResolvedValue(envelope(preview));
  const result = await colleagueApi.preview!({ workspaceId: "ws1", displayName: "新员工", prompt: "检查产物", configuration });
  const [url, init] = vi.mocked(httpClient).mock.calls[0];
  expect(url).toBe("/api/v1/employees/preview");
  expect(init.method).toBe("POST");
  expect(init.headers).not.toHaveProperty("Idempotency-Key");
  expect(JSON.parse(init.body as string)).toEqual({ workspaceId: "ws1", displayName: "新员工", configuration, prompt: "检查产物" });
  expect(result).toEqual(preview);
});

it("反馈提交携带证据记录与幂等键，列表按员工分页读取", async () => {
  const created = { id: "feedback-1", employeeId: "employee1", authorUserId: "alice", workspaceId: "ws1", content: "结果准确", workRecordId: "evidence-1", createdAt: "2026-01-02T03:04:00Z" };
  vi.mocked(httpClient).mockResolvedValue(envelope(created));
  const submitted = await colleagueApi.submitFeedback!({ ...scope, employeeId: "employee1", content: "结果准确", workRecordId: "evidence-1", idempotencyKey: "feedback-1" });
  const [url, init] = vi.mocked(httpClient).mock.calls[0];
  expect(url).toBe("/api/v1/employees/feedback");
  expect(init.method).toBe("POST");
  expect(init.headers).toMatchObject({ "Idempotency-Key": "feedback-1" });
  expect(JSON.parse(init.body as string)).toEqual({ employeeId: "employee1", content: "结果准确", workRecordId: "evidence-1", workspaceId: "ws1" });
  expect(submitted).toEqual(created);
  vi.mocked(httpClient).mockResolvedValue({ ...envelope([created]), total: 23 });
  const page = await colleagueApi.listFeedback!({ ...scope, employeeId: "employee1", page: 2, size: 10 }, new AbortController().signal);
  const [listUrl] = vi.mocked(httpClient).mock.calls[1];
  const query = new URL(listUrl, "https://fixture.local").searchParams;
  expect(query.get("employeeId")).toBe("employee1");
  expect(query.get("workspaceId")).toBe("ws1");
  expect(query.get("page")).toBe("2");
  expect(query.get("size")).toBe("10");
  expect(page).toEqual({ items: [created], total: 23, page: 2, size: 10 });
});
