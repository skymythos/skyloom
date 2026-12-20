// @vitest-environment jsdom
// 真实触发分区：先选择就绪来源，再配置过滤和映射；接入配置归 Connector。
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as http from "../../lib/http-api";
import { ConsolePreferencesProvider } from "../../components/console-preferences";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import type { FlowDefinition, Trigger } from "../../lib/fusion-agents/contract";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { SEED_EVENT_TRIGGER, SEED_FLOWS } from "../../lib/fusion-agents/test/mock-seed";
import { WhenSection } from "./flow-sections";

vi.mock("../../lib/http-api", async original => ({ ...await original<typeof http>(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn() }));
const repositories = ["widgets", "other"].map(name => ({ connectorId: "github-com", provider: "github" as const, fullName: `acme/${name}`, cloneUrl: `https://github.com/acme/${name}.git`, webUrl: `https://github.com/acme/${name}`, defaultBranch: "main", private: false }));
beforeEach(() => {
  vi.mocked(http.getUserGitCredentials).mockReset().mockImplementation(async (connectorId?: string) => [{ connectorId: connectorId ?? "github-com", configured: true, revision: 1 }]);
  vi.mocked(http.listGitRepositories).mockReset().mockResolvedValue(repositories);
});
let latest: FlowDefinition;
function draft(patch: Partial<FlowDefinition> = {}, trigger: Trigger = { kind: "event", connectorId: "", eventTypes: [], mapping: {} }): FlowDefinition {
  return { ...SEED_FLOWS[0], repositories: repositories.map(item => ({ connectorId: item.connectorId, url: item.cloneUrl })), trigger, steps: [{ ...SEED_FLOWS[0].steps[0], task: "处理 {{title}} 和 {{text}}" }], ...patch };
}
function Host({ flow: initial, api }: { flow: FlowDefinition; api: MockFusionAgentsApi }) {
  const [flow, setFlow] = useState<FlowDefinition>(initial);
  latest = flow;
  const [client] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: false } } }));
  return <MemoryRouter><ConsolePreferencesProvider><QueryClientProvider client={client}><FusionAgentsApiProvider api={api}>
    <WhenSection flow={flow} update={patch => setFlow(current => ({ ...current, ...patch }))} />
  </FusionAgentsApiProvider></QueryClientProvider></ConsolePreferencesProvider></MemoryRouter>;
}
function setup(flow = draft(), api = new MockFusionAgentsApi({ stepMs: 0 })) {
  render(<Host flow={flow} api={api} />);
  return { user: userEvent.setup(), api };
}
afterEach(async () => {
  cleanup();
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)); });
  window.localStorage.removeItem("fusion-language");
});

describe("event trigger editor", () => {
  it("来源显示品牌图标且名称只出现一次，自定义名称保留 provider 说明", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.listEventConnectors = async () => [
      { id: "github-com", name: "GitHub", provider: "github", ready: true },
      { id: "linear-com", name: "Linear", provider: "linear", ready: true },
      { id: "jira-com", name: "Jira", provider: "jira", ready: true },
      { id: "engineering", name: "Engineering", provider: "github", ready: true },
      { id: "custom", name: "Custom", provider: "custom", ready: false },
    ];
    const { user } = setup(draft(), api);
    const select = await screen.findByRole("combobox", { name: "事件 Connector" });
    await user.click(select);
    for (const name of ["GitHub", "Linear", "Jira"]) {
      const option = screen.getByRole("option", { name });
      expect(option.textContent).toBe(name);
      expect(option.hasAttribute("aria-describedby")).toBe(false);
      expect(option.querySelector('img[alt=""][aria-hidden="true"]')).toBeTruthy();
    }
    const customName = screen.getByRole("option", { name: "Engineering" });
    expect(document.getElementById(customName.getAttribute("aria-describedby")!)?.textContent).toBe("GitHub");
    const unknown = screen.getByRole("option", { name: "Custom" });
    expect(unknown.querySelector("img")).toBeNull();
    expect(unknown.querySelector('[aria-hidden="true"] svg')).toBeTruthy();
    await user.click(screen.getByRole("option", { name: "GitHub" }));
    expect(select.textContent).toBe("GitHub");
    expect(select.querySelector('img[alt=""][aria-hidden="true"]')).toBeTruthy();
  });

  it("先选择来源，未选择时不展示来源字段或读取仓库目录", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const catalog = vi.spyOn(api, "getConnectorEventCatalog");
    const { user } = setup(draft(), api);
    expect(await screen.findByRole("combobox", { name: "事件 Connector" })).toBeTruthy();
    expect(screen.getByText("请先选择事件 Connector，再设置事件类型、仓库过滤和参数映射。")).toBeTruthy();
    expect(screen.queryByLabelText("工作资料仓库")).toBeNull();
    expect(screen.queryByText("事件类型", { exact: true })).toBeNull();
    expect(screen.queryByText("参数映射", { exact: true })).toBeNull();
    expect(http.listGitRepositories).not.toHaveBeenCalled();
    expect(catalog).not.toHaveBeenCalled();
    await user.click(screen.getByRole("combobox", { name: "事件 Connector" }));
    await user.click(await screen.findByRole("option", { name: "GitHub" }));
    expect(await screen.findByRole("combobox", { name: "工作资料仓库" })).toBeTruthy();
    expect(screen.getAllByRole("combobox", { name: "事件 Connector" })).toHaveLength(1);
    expect(latest.trigger).toMatchObject({ connectorId: "github-com", eventTypes: [], subject: "", mapping: {} });
  });

  it("选择事件后可搜索事件类型并映射流程参数", async () => {
    const { user } = setup(draft({}, { ...SEED_EVENT_TRIGGER, eventTypes: [] }));
    await user.click(await screen.findByRole("button", { name: "选择事件类型" }));
    await user.click(await screen.findByRole("checkbox", { name: "github.pull_request.opened" }));
    await user.type(screen.getByLabelText("搜索事件类型"), "issues");
    expect(screen.getByRole("checkbox", { name: "github.issues.opened" })).toBeTruthy();
    expect(screen.queryByRole("checkbox", { name: "github.pull_request.opened" })).toBeNull();
    await user.keyboard("{Escape}");
    const repository = screen.getByRole("combobox", { name: "工作资料仓库" });
    await user.click(repository);
    await user.click(await screen.findByRole("option", { name: "acme/widgets" }));
    await user.type(screen.getByLabelText("目标分支（可选）"), "main");
    await user.type(screen.getByLabelText("包含标签（可选）"), "urgent");
    expect(latest.trigger).toMatchObject({ filters: { branch: "main", label: "urgent" } });
    await user.click(screen.getByRole("button", { name: "同名自动映射" }));
    expect(latest.trigger).toMatchObject({ subject: "acme/widgets", mapping: { title: "title" } });
    await user.click(screen.getByRole("combobox", { name: "“text”的事件字段" }));
    await user.click(await screen.findByRole("option", { name: "number" }));
    expect(latest.trigger).toMatchObject({ mapping: { title: "title", text: "number" } });
    await user.click(screen.getByRole("combobox", { name: "“text”的事件字段" }));
    await user.click(await screen.findByRole("option", { name: "不映射" }));
    expect(latest.trigger).toMatchObject({ mapping: { title: "title" } });
  });

  it("候选来自当前账号的目录，已绑定但无权访问的旧值保留并置灰", async () => {
    const { user } = setup(draft({ repositories: [{ connectorId: "github-com", url: "https://github.com/legacy/repository.git" }] }, { kind: "event", connectorId: "github-com", eventTypes: ["github.push"], subject: "legacy/repository" }));
    expect(await screen.findByText("所选仓库已不可用或当前账号无权访问，请重新选择。")).toBeTruthy();
    const select = screen.getByRole("combobox", { name: "工作资料仓库" });
    await user.click(select);
    expect(screen.getByRole("option", { name: "legacy/repository" }).getAttribute("aria-disabled")).toBe("true");
    await user.click(screen.getByRole("option", { name: "acme/widgets" }));
    expect(latest.trigger).toMatchObject({ subject: "acme/widgets" });
    expect(http.listGitRepositories).toHaveBeenCalledWith("github-com");
    expect(latest.repositories).toHaveLength(2);
  });

  it.each([undefined, [], [{ connectorId: "other-github", url: "https://github.com/elsewhere/repo.git" }]])("没有预绑定工作资料也能选择当前账号有权访问的仓库：%j", async bound => {
    const { user } = setup(draft({ repositories: bound }, { kind: "event", connectorId: "github-com", eventTypes: ["github.push"] }));
    const select = await screen.findByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement;
    await waitFor(() => expect(select.disabled).toBe(false));
    await user.click(select);
    await user.keyboard("other");
    await user.click(await screen.findByRole("option", { name: "acme/other" }));
    expect(latest.trigger).toMatchObject({ subject: "acme/other" });
    expect(latest.repositories).toEqual([...(bound ?? []), { connectorId: "github-com", url: repositories[1].cloneUrl, baseBranch: "main" }]);
    expect(screen.queryByRole("button", { name: "添加 Git 仓库" })).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("当前账号没有仓库时说明授权问题，保留失效订阅", async () => {
    vi.mocked(http.listGitRepositories).mockResolvedValue([]);
    const trigger = { kind: "event" as const, connectorId: "github-com", eventTypes: ["github.push"], subject: "legacy/repository" };
    setup(draft({ repositories: [] }, trigger));
    expect(await screen.findByText("当前账号在此 Connector 下没有可访问的仓库，请检查代码连接凭据和仓库授权。")).toBeTruthy();
    const select = screen.getByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement;
    expect(select.disabled).toBe(true);
    expect(select.textContent).toContain("legacy/repository");
    expect(screen.getByRole("alert").textContent).toContain("当前账号无权访问");
    expect(latest.trigger).toEqual(trigger);
  });

  it("当前账号未配置 Git 凭据时不请求仓库列表，不触发 422 报错", async () => {
    vi.mocked(http.getUserGitCredentials).mockResolvedValue([{ connectorId: "github-com", configured: false, revision: 0 }]);
    const trigger = { kind: "event" as const, connectorId: "github-com", eventTypes: ["github.push"], subject: "legacy/repository" };
    setup(draft({ repositories: [] }, trigger));
    expect(await screen.findByText("当前账号在此 Connector 下没有可访问的仓库，请检查代码连接凭据和仓库授权。")).toBeTruthy();
    expect(http.listGitRepositories).not.toHaveBeenCalled();
    expect(screen.queryByText("仓库列表读取失败，请检查当前账号的代码连接凭据后重试。")).toBeNull();
    const select = screen.getByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement;
    expect(select.disabled).toBe(true);
    expect(select.textContent).toContain("legacy/repository");
    expect(latest.trigger).toEqual(trigger);
  });

  it("目录失败可重试，不回退到流程绑定列表或丢弃原订阅", async () => {
    vi.mocked(http.listGitRepositories).mockRejectedValueOnce(new Error("forbidden"));
    const trigger = { kind: "event" as const, connectorId: "github-com", eventTypes: ["github.push"], subject: "acme/widgets" };
    const { user } = setup(draft({}, trigger));
    await screen.findByText("仓库列表读取失败，请检查当前账号的代码连接凭据后重试。");
    expect((screen.getByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement).disabled).toBe(true);
    expect(latest.trigger).toEqual(trigger);
    await user.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect((screen.getByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole("combobox", { name: "工作资料仓库" }));
    await user.click(screen.getByRole("option", { name: "acme/widgets" }));
    expect(latest.repositories).toHaveLength(2);
    expect(latest.trigger).toEqual(trigger);
  });

  it("工作资料达到上限后仅允许复用已绑定仓库", async () => {
    const bound = [repositories[0], ...Array.from({ length: 31 }, (_, index) => ({ connectorId: "github-com", cloneUrl: `https://github.com/acme/bound-${index}.git` }))].map(item => ({ connectorId: item.connectorId, url: item.cloneUrl }));
    const { user } = setup(draft({ repositories: bound }, { kind: "event", connectorId: "github-com", eventTypes: ["github.push"] }));
    const select = await screen.findByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement;
    await waitFor(() => expect(select.disabled).toBe(false));
    await user.click(select);
    expect(screen.getByRole("option", { name: "acme/other" }).getAttribute("aria-disabled")).toBe("true");
    await user.click(screen.getByRole("option", { name: "acme/widgets" }));
    expect(latest.repositories).toHaveLength(32);
    expect(latest.trigger).toMatchObject({ subject: "acme/widgets" });
  });

  it("仓库名大小写不影响权限匹配或既有绑定复用", async () => {
    const bound = [{ connectorId: "github-com", url: "https://github.com/ACME/WIDGETS.git", baseBranch: "develop", write: true }];
    const { user } = setup(draft({ repositories: bound }, { kind: "event", connectorId: "github-com", eventTypes: ["github.push"], subject: "ACME/WIDGETS" }));
    const select = await screen.findByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement;
    await waitFor(() => expect(select.disabled).toBe(false));
    expect(select.textContent).toContain("acme/widgets");
    expect(screen.queryByRole("alert")).toBeNull();
    await user.click(select);
    await user.click(await screen.findByRole("option", { name: "acme/widgets" }));
    expect(latest.repositories).toEqual(bound);
    expect(latest.trigger).toMatchObject({ subject: "acme/widgets" });
  });

  it("切换 Connector 后只显示当前账号在新 Connector 下的仓库", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    api.listEventConnectors = async () => ["github-com", "engineering"].map(id => ({ id, name: id, provider: "github", ready: true }));
    vi.mocked(http.listGitRepositories).mockImplementation(async id => id === "engineering" ? [{ ...repositories[0], connectorId: id, fullName: "team/private", cloneUrl: "https://github.com/team/private.git" }] : repositories);
    const { user } = setup(draft({}, { kind: "event", connectorId: "github-com", eventTypes: ["github.push"] }), api);
    await user.click(await screen.findByRole("combobox", { name: "事件 Connector" }));
    await user.click(await screen.findByRole("option", { name: "engineering" }));
    const select = screen.getByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement;
    await waitFor(() => expect(select.disabled).toBe(false));
    await user.click(select);
    expect(screen.queryByRole("option", { name: "acme/widgets" })).toBeNull();
    await user.click(await screen.findByRole("option", { name: "team/private" }));
    expect(http.listGitRepositories).toHaveBeenCalledWith("engineering");
    expect(latest.trigger).toMatchObject({ connectorId: "engineering", subject: "team/private" });
  });

  it.each([null, 1])("发布版本%j也不请求或展示Webhook地址和密钥", async publishedRevision => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const spy = vi.spyOn(api, "getFlowTrigger");
    setup(draft({ publishedRevision }, { ...SEED_EVENT_TRIGGER }), api);
    await screen.findByRole("combobox", { name: "工作资料仓库" });
    expect(spy).not.toHaveBeenCalled();
    expect(screen.queryByText(/配置 Webhook/)).toBeNull();
    expect(screen.queryByLabelText("签名密钥")).toBeNull();
    expect(screen.queryByRole("button", { name: "配置 Connector" })).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it.each(["disabled", "not_configured", "unavailable"])("未就绪来源%s置灰且键盘不能选中", async reason => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const [github] = await api.listEventConnectors();
    api.listEventConnectors = async () => [{ ...github, ready: false, reason }];
    const { user } = setup(draft(), api);
    const select = await screen.findByRole("combobox", { name: "事件 Connector" });
    expect(screen.queryByText(/请联系管理员/)).toBeNull();
    await user.click(select);
    const option = await screen.findByRole("option", { name: "GitHub" });
    expect(option.getAttribute("aria-disabled")).toBe("true");
    expect(option.textContent?.match(/GitHub/g)).toHaveLength(1);
    const warning = document.getElementById(option.getAttribute("aria-describedby")!);
    expect(warning?.classList.contains("text-destructive")).toBe(true);
    if (reason === "disabled") expect(warning?.textContent).toContain("Connector 已停用");
    if (reason === "not_configured") expect(warning?.textContent).toContain("Webhook 尚未验证");
    if (reason === "unavailable") expect(warning?.textContent).toContain("事件接入未就绪");
    await user.keyboard("{ArrowDown}{Enter}{Escape}");
    expect(latest.trigger).toMatchObject({ connectorId: "", eventTypes: [] });
    expect(screen.queryByLabelText("工作资料仓库")).toBeNull();
    expect(screen.queryByRole("button", { name: "选择事件类型" })).toBeNull();
    expect(http.listGitRepositories).not.toHaveBeenCalled();
  });

  it("保存的来源失效时保留原过滤和映射，只显示不可用提示", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    const [github] = await api.listEventConnectors();
    api.listEventConnectors = async () => [{ ...github, ready: false, reason: "not_configured" }];
    const trigger = { ...SEED_EVENT_TRIGGER, subject: "acme/widgets", mapping: { title: "title" } };
    setup(draft({}, trigger), api);
    await screen.findByRole("combobox", { name: "事件 Connector" });
    expect(screen.getByText(/保留/)).toBeTruthy();
    expect(latest.trigger).toEqual(trigger);
    expect(screen.queryByLabelText("工作资料仓库")).toBeNull();
    expect(screen.queryByRole("button", { name: "选择事件类型" })).toBeNull();
  });

  it("保留未知Connector引用但不可再次选择，不展示后续字段", async () => {
    const trigger = { kind: "event" as const, connectorId: "ghost-com", eventTypes: ["linear.issue.create"], subject: "ENG" };
    const { user } = setup(draft({}, trigger));
    const select = await screen.findByRole("combobox", { name: "事件 Connector" });
    expect(select.textContent).toContain("ghost-com（已不可用）");
    expect(screen.getByText("这个 Connector 已停用或删除，重新选择一个。")).toBeTruthy();
    expect(screen.queryByLabelText("团队过滤（可选）")).toBeNull();
    expect(screen.queryByRole("button", { name: "选择事件类型" })).toBeNull();
    await user.click(select);
    expect((await screen.findByRole("option", { name: "ghost-com（已不可用）" })).getAttribute("aria-disabled")).toBe("true");
    expect(latest.trigger).toEqual(trigger);
    expect(http.listGitRepositories).not.toHaveBeenCalled();
  });

  it("没有来源时提示管理员配置，无重复配置入口", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 }); api.listEventConnectors = async () => [];
    setup(draft(), api);
    expect(await screen.findByText("还没有可用的事件 Connector。请管理员先在设置中配置并启用 GitHub、Linear 或 Jira Connector。")).toBeTruthy();
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByLabelText("工作资料仓库")).toBeNull();
    expect(screen.queryByRole("button", { name: "配置 Connector" })).toBeNull();
  });

  it("来源目录失败可重试且不显示保存值的配置字段", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 });
    vi.spyOn(api, "listEventConnectors").mockRejectedValueOnce(new Error("offline"));
    const { user } = setup(draft({}, { ...SEED_EVENT_TRIGGER }), api);
    await screen.findByRole("button", { name: "重试" });
    expect(screen.queryByLabelText("工作资料仓库")).toBeNull();
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("combobox", { name: "工作资料仓库" })).toBeTruthy();
  });

  it("事件目录失败不影响选择来源，并保留映射草稿", async () => {
    const api = new MockFusionAgentsApi({ stepMs: 0 }); api.getConnectorEventCatalog = async () => { throw new Error("offline"); };
    setup(draft({}, { ...SEED_EVENT_TRIGGER }), api);
    expect(await screen.findByText("没能读取事件目录")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "事件 Connector" })).toBeTruthy();
  });

  it("参数改名后由用户清除失效映射，不静默丢弃", async () => {
    const { user } = setup(draft({}, { kind: "event", connectorId: "github-com", eventTypes: ["github.pull_request.opened"], mapping: { ghost: "title" } }));
    expect(await screen.findByText("参数映射里的 ghost 不是流程参数，保存前需要清除。")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "清除无效映射" }));
    expect(latest.trigger).toMatchObject({ mapping: {} });
  });

  it("Tracker按所选Provider展示目录与过滤语义", async () => {
    const { user } = setup();
    await user.click(await screen.findByRole("combobox", { name: "事件 Connector" }));
    await user.click(await screen.findByRole("option", { name: "Linear Workspace" }));
    await user.click(await screen.findByRole("button", { name: "选择事件类型" }));
    await user.click(await screen.findByRole("checkbox", { name: "linear.issue.create" }));
    expect(screen.queryByRole("checkbox", { name: "github.pull_request.opened" })).toBeNull();
    expect(screen.getByLabelText("团队过滤（可选）").getAttribute("placeholder")).toBe("例如 ENG");
    expect(latest.trigger).toMatchObject({ connectorId: "linear-com", eventTypes: ["linear.issue.create"] });
  });

  it("保留未知触发类型且不误选其他触发方式", async () => {
    setup(draft({ trigger: { kind: "unsupported", raw: { kind: "api" } } }));
    expect(await screen.findByText("当前版本不支持这个触发方式")).toBeTruthy();
    expect(screen.getByText(/保存其他修改时会原样保留/)).toBeTruthy();
    expect(screen.getByRole("tab", { name: "手动" }).getAttribute("aria-selected")).toBe("false");
  });
});
