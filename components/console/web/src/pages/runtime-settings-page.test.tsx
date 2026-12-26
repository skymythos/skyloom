// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { translate } from "../lib/i18n";
import type { RuntimeSettingsCatalog } from "./runtime-settings-model";
import type {
  SandboxProviderDefinition,
  SandboxProviderInstance,
} from "../lib/types";
import { RuntimeSettingsPage } from "./runtime-settings-page";
import { PlatformSettingsSectionPage } from "./platform-settings-pages";
import { ResourceWatermarks } from "./runtime-provider-catalog";
const resource = {
  id: "standard",
  name: "标准型",
  cpuRequestMillis: 2000,
  memoryRequestMiB: 4096,
  cpuLimitMillis: 2000,
  memoryLimitMiB: 4096,
};
const pinnedAgentsImage = `registry.test/agents@sha256:${"a".repeat(64)}`;
const features = [
  "bootstrap",
  "lifecycle",
  "runner-access",
  "secret-lease",
].map((name) => ({ name, version: 1 }));
const definition: SandboxProviderDefinition = {
  id: "fusion-agent-sandbox",
  name: "Kubernetes Agent Sandbox",
  protocolVersions: ["fusion.provider/v1"],
  features,
  artifactKinds: ["oci-image"],
  platforms: ["linux/arm64"],
  revision: 1,
};
const externalDefinition: SandboxProviderDefinition = {
  ...definition,
  id: "fusion-e2b",
  name: "E2B Sandbox",
};
const local: SandboxProviderInstance = {
  id: "local-a",
  name: "内建集群",
  providerId: definition.id,
  endpoint: "builtin://agent-sandbox",
  protocolVersions: definition.protocolVersions,
  features,
  artifactKinds: ["oci-image"],
  platforms: ["linux/arm64"],
  runnerAccessModes: ["direct"],
  state: "enabled",
  capacity: "available",
  cpuBudgetMillis: 64000,
  memoryBudgetMiB: 131072,
  supportsPersistentWorkspace: true,
  connectionStatus: "mounted",
  allocationStatus: "recorded",
  allocatedCpuMillis: 32000,
  allocatedMemoryMiB: 65536,
  revision: 3,
};
const planned: SandboxProviderInstance = {
  ...local,
  id: "local-b",
  name: "备用集群",
  connectionStatus: "registered",
  allocationStatus: "unknown",
};
const external: SandboxProviderInstance = {
  ...planned,
  id: "external-a",
  name: "外部任务集群",
  providerId: "fusion-e2b",
  supportsPersistentWorkspace: false,
  endpoint: "unix:///run/provider.sock",
  runnerAccessModes: ["provider-relay"],
  connectionTokenConfigured: true,
};
const catalog: RuntimeSettingsCatalog = {
  images: [
    { id: "ubuntu", name: "Ubuntu 24.04", image: "registry.test/development:v1", enabled: true, uses: ["development"] },
    { id: "tasks", name: "Task current", image: "registry.test/tasks:v1", enabled: true, uses: ["workflow"] },
    { id: "agents", name: "Automations current", image: "registry.test/agents:v1", enabled: true, uses: ["agents"] },
    { id: "runtime-v2", name: "Runtime v2", image: pinnedAgentsImage, enabled: true, uses: ["development", "workflow", "agents"] },
  ],
  revision: 4,
  development: {
    images: [
      {
        id: "ubuntu",
        name: "Ubuntu 24.04",
        operatingSystem: "Ubuntu",
        image: "registry.test/development:v1",
      },
    ],
    sizes: [resource],
    disks: [{ id: "disk-standard", name: "标准磁盘", capacityGiB: 50 }],
    defaultDiskId: "disk-standard",
    defaultImageId: "ubuntu",
    defaultSizeId: "standard",
    clusterIds: [local.id],
    clusterId: local.id,
  },
  workflow: {
    image: "registry.test/tasks:v1",
    resources: { ...resource, id: "workflow" },
    maxRetentionSeconds: 3600,
    clusterIds: [local.id],
    clusterId: local.id,
  },
  serverless: {
    image: "registry.test/legacy:v1",
    sizes: [resource],
    defaultSizeId: "standard",
    maxRetentionSeconds: 3600,
  },
  agents: {
    image: "registry.test/agents:v1",
    resources: { ...resource, id: "agents" },
    maxRetentionSeconds: 7200,
    clusterIds: [local.id],
    clusterId: local.id,
  },
  updatedAt: "2026-10-01T00:00:00Z",
};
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
vi.mock("../lib/http-api", () => ({
  getCurrentIdentity: vi.fn(),
  getSandboxRuntime: vi.fn(),
  saveSandboxRuntime: vi.fn(),
  listSandboxProviderDefinitions: vi.fn(),
  listSandboxProviderInstances: vi.fn(),
  saveSandboxProviderInstance: vi.fn(),
}));
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({
    userId: "admin",
    displayName: "Admin",
    isAdmin: true,
    isSystemAdmin: true,
    workspaceMemberships: [],
  });
  vi.mocked(api.getSandboxRuntime).mockResolvedValue(structuredClone(catalog));
  vi.mocked(api.listSandboxProviderDefinitions).mockResolvedValue([
    definition,
    externalDefinition,
  ]);
  vi.mocked(api.listSandboxProviderInstances).mockResolvedValue([
    local,
    planned,
    external,
  ]);
  vi.mocked(api.saveSandboxRuntime).mockImplementation(async (input) => ({
    ...structuredClone(input.catalog!),
    revision: 5,
    updatedAt: catalog.updatedAt,
  }));
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});
describe("平台运行环境", () => {
  it("配置 revision 是身份号，超过千位仍原样显示", async () => {
    vi.mocked(api.getSandboxRuntime).mockResolvedValue({ ...catalog, revision: 12000 });
    mount("development");
    expect(await screen.findByText("配置 v12000")).toBeTruthy();
    expect(screen.queryByText("配置 v12,000")).toBeNull();
  });
  it("分区由 URL 驱动，仅读取全局配置，并取消镜像版本业务入口", async () => {
    const { router } = mount("agents");
    expect(
      await screen.findByRole("table", { name: "Automations可用集群" }),
    ).toBeTruthy();
    expect(screen.getByRole("tablist", { name: "Automations" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "并发策略" })).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toContain(
      "runtimeTab=agents",
    );
    expect(api.getSandboxRuntime).toHaveBeenCalledWith();
    expect(screen.queryByRole("tab", { name: "镜像版本" })).toBeNull();
    await router.navigate(
      "/w/a/settings?section=platform-sandbox&runtimeTab=images",
    );
    expect(await screen.findByText("registry.test/development:v1")).toBeTruthy();
  });
  it("添加从已有支持集群选择，保留默认，成员与参数一起保存", async () => {
    const user = userEvent.setup();
    mount("development");
    await user.click(await screen.findByRole("button", { name: "添加集群" }));
    const picker = screen.getByRole("dialog", { name: "添加SkyBot集群" });
    expect(
      within(picker).queryByRole("checkbox", { name: "选择内建集群" }),
    ).toBeNull();
    expect(
      within(picker).queryByRole("checkbox", { name: "选择外部任务集群" }),
    ).toBeNull();
    await user.click(
      within(picker).getByRole("checkbox", { name: "选择备用集群" }),
    );
    await user.click(
      within(picker).getByRole("button", { name: "添加选中集群" }),
    );
    expect(
      (
        screen.getByRole("button", {
          name: "从SkyBot移除内建集群",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() =>
      expect(api.saveSandboxRuntime).toHaveBeenCalledWith(
        expect.objectContaining({
          expectedRevision: 4,
          catalog: expect.objectContaining({
            development: expect.objectContaining({
              clusterIds: ["local-a", "local-b"],
              clusterId: "local-a",
            }),
            workflow: catalog.workflow,
            agents: catalog.agents,
          }),
        }),
      ),
    );
    expect(api.saveSandboxProviderInstance).not.toHaveBeenCalled();
  });
  it("先切换默认才允许移除原默认，取消后恢复已保存列表", async () => {
    const e2bFeatures = ["bootstrap", "lifecycle", "runner-access"].map((name) => ({ name, version: 1 }));
    const e2bPrimary: SandboxProviderInstance = {
      ...local,
      id: "e2b-a",
      name: "主 E2B 集群",
      providerId: "e2b",
      endpoint: "http://e2b-a.sandbox-system.svc.cluster.local:8080",
      features: e2bFeatures,
      supportsPersistentWorkspace: false,
      connectionTokenConfigured: true,
    };
    const e2bSecondary: SandboxProviderInstance = {
      ...e2bPrimary,
      id: "e2b-b",
      name: "备用 E2B 集群",
      connectionStatus: "registered",
      allocationStatus: "unknown",
    };
    vi.mocked(api.listSandboxProviderInstances).mockResolvedValue([
      local,
      planned,
      external,
      e2bPrimary,
      e2bSecondary,
    ]);
    vi.mocked(api.getSandboxRuntime).mockResolvedValue({
      ...catalog,
      workflow: { ...catalog.workflow, clusterIds: [e2bPrimary.id, e2bSecondary.id], clusterId: e2bPrimary.id },
    });
    const user = userEvent.setup();
    mount("workflow");
    await user.click(await screen.findByRole("button", { name: "编辑配置" }));
    await user.click(
      screen.getByRole("button", { name: "将备用 E2B 集群设为默认" }),
    );
    await user.click(
      screen.getByRole("button", { name: "从Task Flow移除主 E2B 集群" }),
    );
    expect(screen.queryByRole("button", { name: "主 E2B 集群" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "取消" }));
    await user.click(screen.getByRole("button", { name: "放弃修改" }));
    expect(screen.getByRole("button", { name: "主 E2B 集群" })).toBeTruthy();
    expect(api.saveSandboxRuntime).not.toHaveBeenCalled();
  });
  it("Automations 使用目录候选，保存冲突保留草稿和 revision", async () => {
    vi.mocked(api.saveSandboxRuntime).mockRejectedValueOnce(new Error("revision conflict"));
    const user = userEvent.setup();
    mount("agents");
    await user.click(await screen.findByRole("button", { name: "编辑配置" }));
    await user.click(screen.getByRole("combobox", { name: "Automations默认镜像" }));
    await user.click(screen.getByRole("option", { name: "Runtime v2" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    expect((await screen.findByRole("alert")).textContent).toContain("当前草稿已保留");
    expect(screen.getByRole("combobox", { name: "Automations默认镜像" }).textContent).toContain("Runtime v2");
    expect(api.saveSandboxRuntime).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 4, catalog: expect.objectContaining({ workflow: catalog.workflow, development: catalog.development, agents: expect.objectContaining({ image: pinnedAgentsImage }) }) }));
  });
  it("计算与磁盘独立编辑、默认各自保留，非法磁盘拦截保存", async () => {
    const user = userEvent.setup();
    mount("development");
    await user.click(await screen.findByRole("button", { name: "编辑配置" }));
    expect(screen.queryByLabelText(/CPU 核数/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "添加规格" }));
    await user.type(screen.getByLabelText(translate("zh-CN", "runtime.runtimeConfiguration.resourceSizeValueName", { value1: 2 })), "增强型");
    await user.click(screen.getByRole("radio", { name: "默认规格：增强型" }));
    await user.click(screen.getByRole("tab", { name: "磁盘规格" }));
    await user.click(screen.getByRole("button", { name: "添加磁盘规格" }));
    const names = screen.getAllByLabelText("磁盘规格名称");
    await user.type(names[1], "大磁盘");
    const capacities = screen.getAllByLabelText("磁盘容量（GiB）");
    await user.clear(capacities[1]); await user.type(capacities[1], "0");
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    await user.clear(capacities[1]); await user.type(capacities[1], "100");
    await user.click(screen.getByRole("radio", { name: "默认磁盘规格：大磁盘" }));
    await user.click(screen.getByRole("tab", { name: "计算规格" }));
    expect(screen.getByRole("radio", { name: "默认规格：增强型" }).getAttribute("aria-checked")).toBe("true");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(api.saveSandboxRuntime).toHaveBeenCalledTimes(1));
    const saved = vi.mocked(api.saveSandboxRuntime).mock.calls[0][0].catalog as RuntimeSettingsCatalog;
    expect(saved.development.sizes).toHaveLength(2); expect(saved.development.disks).toHaveLength(2);
    expect(saved.development.defaultSizeId).toBe(saved.development.sizes[1].id);
    expect(saved.development.defaultDiskId).toBe(saved.development.disks![1].id);
    expect(saved.development.sizes.every(item => item.cpuRequestMillis === 2000 && item.memoryRequestMiB === 4096)).toBe(true);
  });
  it("旧低上限保留为待修正值，不重置规格或磁盘", async () => {
    vi.mocked(api.getSandboxRuntime).mockResolvedValue({ ...catalog, development: { ...catalog.development, sizes: [{ ...resource, cpuRequestMillis: 250, memoryRequestMiB: 512, cpuLimitMillis: 1000, memoryLimitMiB: 2048 }] } });
    const user = userEvent.setup(); mount("development");
    await user.click(await screen.findByRole("button", { name: "编辑配置" }));
    const cpu = screen.getByLabelText("标准型CPU 上限（核）");
    const memory = screen.getByLabelText("标准型内存上限（GiB）");
    expect((cpu as HTMLInputElement).value).toBe("1"); expect((memory as HTMLInputElement).value).toBe("2");
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    await user.clear(cpu); await user.type(cpu, "2"); await user.clear(memory); await user.type(memory, "4");
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(api.saveSandboxRuntime).toHaveBeenCalledTimes(1));
    expect((vi.mocked(api.saveSandboxRuntime).mock.calls[0][0].catalog as RuntimeSettingsCatalog).development.disks).toEqual(catalog.development.disks);
  });
  it("镜像目录只有允许用途、无操作系统，详情和复制保留完整引用", async () => {
    const user = userEvent.setup(); mount("images");
    const table = await screen.findByRole("table", { name: "镜像列表" });
    expect(api.listSandboxProviderDefinitions).not.toHaveBeenCalled();
    expect(api.listSandboxProviderInstances).not.toHaveBeenCalled();
    expect(within(table).getByRole("columnheader", { name: "允许用途" })).toBeTruthy();
    expect(screen.queryByText(/操作系统/)).toBeNull();
    expect(screen.queryByRole("button", { name: "保存配置" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "查看镜像：Runtime v2" }));
    const dialog = screen.getByRole("dialog", { name: "镜像详情" });
    expect(within(dialog).getByText(pinnedAgentsImage)).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "复制完整镜像地址" }));
    expect(navigator.clipboard.readText()).resolves.toBe(pinnedAgentsImage);
  });
  it("平台设置真实组合只展示镜像页头并保留单一保存入口", async () => {
    const user = userEvent.setup();
    mount("images", false, true);
    expect(await screen.findByRole("heading", { level: 1, name: "Sandbox Image" })).toBeTruthy();
    await screen.findByRole("button", { name: "编辑镜像：Ubuntu 24.04" });
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.queryByRole("heading", { name: "环境" })).toBeNull();
        expect(screen.getAllByRole("button", { name: "添加镜像" })).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "编辑镜像：Ubuntu 24.04" }));
    expect(screen.getAllByRole("button", { name: "保存设置" })).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: "取消" })).toHaveLength(1);
  });
  it("镜像新增走真实 API，失败保留输入，多选用途独立于默认值", async () => {
    vi.mocked(api.saveSandboxRuntime).mockRejectedValueOnce(new Error("revision conflict"));
    const user = userEvent.setup(); mount("images");
    await user.click(await screen.findByRole("button", { name: "添加镜像" }));
    await user.type(screen.getByLabelText("镜像名称"), "New image");
    await user.type(screen.getByLabelText("镜像地址"), `registry.test/new@sha256:${"b".repeat(64)}`);
    await user.click(screen.getByRole("checkbox", { name: "允许用途：SkyBot" }));
    await user.click(screen.getByRole("checkbox", { name: "允许用途：Task Flow" }));
    await user.click(within(screen.getByRole("dialog", { name: "添加镜像" })).getByRole("button", { name: "添加镜像" }));
    expect((await screen.findByRole("alert")).textContent).toContain("当前草稿已保留");
    expect((screen.getByLabelText("镜像名称") as HTMLInputElement).value).toBe("New image");
    await user.click(within(screen.getByRole("dialog", { name: "添加镜像" })).getByRole("button", { name: "添加镜像" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const saved = vi.mocked(api.saveSandboxRuntime).mock.calls[1][0];
    expect(saved.expectedRevision).toBe(4);
    expect((saved.catalog as RuntimeSettingsCatalog).images!.at(-1)?.uses).toEqual(["development", "workflow"]);
    expect(saved.catalog?.development).toEqual(catalog.development);
    expect(saved.catalog?.workflow).toEqual(catalog.workflow);
  });
  it("镜像编辑冻结打开时的revision，后台刷新不能绕过并发冲突", async () => {
    vi.mocked(api.saveSandboxRuntime).mockRejectedValueOnce(new Error("revision conflict"));
    const user = userEvent.setup(); const { client } = mount("images");
    await user.click(await screen.findByRole("button", { name: "编辑镜像：Ubuntu 24.04" }));
    await user.type(screen.getByLabelText("镜像名称"), " next");
    client.setQueryData(["admin", "sandbox-runtime", "platform"], { ...catalog, revision: 9 });
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    expect((await screen.findByRole("alert")).textContent).toContain("当前草稿已保留");
    expect(api.saveSandboxRuntime).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 4 }));
    expect((screen.getByLabelText("镜像名称") as HTMLInputElement).value).toBe("Ubuntu 24.04 next");
  });
  it("镜像编辑固定地址，取消脏输入确认后恢复目录", async () => {
    const user = userEvent.setup(); mount("images");
    await user.click(await screen.findByRole("button", { name: "编辑镜像：Ubuntu 24.04" }));
    expect((screen.getByLabelText("镜像地址") as HTMLInputElement).readOnly).toBe(true);
    await user.type(screen.getByLabelText("镜像名称"), " next");
    await user.click(screen.getByRole("button", { name: "取消" }));
    await user.click(screen.getByRole("button", { name: "放弃修改" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("button", { name: "查看镜像：Ubuntu 24.04" })).toBeTruthy();
    expect(api.saveSandboxRuntime).not.toHaveBeenCalled();
  });
  it("禁用和删除不替换默认，失效默认保留并拦截运行配置保存", async () => {
    const user = userEvent.setup(); const { router } = mount("images");
    await user.click(await screen.findByRole("button", { name: "更多操作：Ubuntu 24.04" }));
    await user.click(screen.getByRole("menuitem", { name: "禁用镜像" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "禁用镜像" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    const disabled = vi.mocked(api.saveSandboxRuntime).mock.calls[0][0].catalog as RuntimeSettingsCatalog;
    expect(disabled.images![0].enabled).toBe(false); expect(disabled.development.defaultImageId).toBe("ubuntu");
    await router.navigate("/w/a/settings?section=platform-sandbox&runtimeTab=development");
    await user.click(await screen.findByRole("button", { name: "编辑配置" }));
    expect(screen.getByRole("combobox", { name: "SkyBot默认镜像" }).textContent).toContain("不可用");
    expect(screen.getByRole("alert").textContent).toContain("请重新选择");
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(screen.getByRole("combobox", { name: "SkyBot默认镜像" }));
    await user.click(screen.getByRole("option", { name: "Runtime v2" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => expect(api.saveSandboxRuntime).toHaveBeenCalledTimes(2));
    expect(vi.mocked(api.saveSandboxRuntime).mock.calls[1][0].expectedRevision).toBe(5);
  });
  it("启用与删除使用当前revision，删除默认镜像保留旧引用", async () => {
    const disabled = structuredClone(catalog);
    disabled.images![0].enabled = false;
    vi.mocked(api.getSandboxRuntime).mockResolvedValue(disabled);
    const user = userEvent.setup(); const { router } = mount("images");
    await user.click(await screen.findByRole("button", { name: "更多操作：Ubuntu 24.04" }));
    await user.click(screen.getByRole("menuitem", { name: "启用镜像" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "启用镜像" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect((vi.mocked(api.saveSandboxRuntime).mock.calls[0][0].catalog as RuntimeSettingsCatalog).images![0].enabled).toBe(true);
    await user.click(screen.getByRole("button", { name: "更多操作：Ubuntu 24.04" }));
    await user.click(screen.getByRole("menuitem", { name: "删除镜像" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "删除镜像" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    const saved = vi.mocked(api.saveSandboxRuntime).mock.calls[1][0];
    expect(saved.expectedRevision).toBe(5);
    expect((saved.catalog as RuntimeSettingsCatalog).images!.some(item => item.id === "ubuntu")).toBe(false);
    expect(saved.catalog?.development.defaultImageId).toBe("ubuntu");
    expect(saved.catalog?.workflow).toEqual(catalog.workflow);
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "添加镜像" }));
    await router.navigate("/w/a/settings?section=platform-sandbox&runtimeTab=development");
    await user.click(await screen.findByRole("button", { name: "编辑配置" }));
    expect(screen.getByRole("combobox", { name: "SkyBot默认镜像" }).textContent).toContain("不可用");
    expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
  });
  it("搜索与状态筛选组合，英文目录使用允许用途语义", async () => {
    localStorage.setItem("fusion-language", "en");
    try {
      const user = userEvent.setup(); mount("images", true);
      await screen.findByRole("table", { name: "Image list" });
      expect(screen.getByRole("columnheader", { name: "Allowed uses" })).toBeTruthy();
      await user.type(screen.getByRole("textbox", { name: "Search images" }), "Runtime v2{Enter}");
      expect(within(screen.getByRole("table")).getAllByRole("row")).toHaveLength(2);
      await user.click(screen.getByRole("combobox", { name: "Image status" }));
      await user.click(screen.getByRole("option", { name: "Disabled" }));
      expect(screen.getByText("No matching images")).toBeTruthy();
    } finally { localStorage.removeItem("fusion-language"); }
  });
  it("计算与磁盘子视图由URL控制，刷新和历史前进后退恢复且保留其他参数", async () => {
    const user = userEvent.setup();
    const first = mount("development", false, false, "runtimeProfileTab=disk&keep=1");
    expect((await screen.findByRole("tab", { name: "磁盘规格" })).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("tab", { name: "计算规格" }));
    expect(first.router.state.historyAction).toBe("REPLACE");
    expect(new URLSearchParams(first.router.state.location.search).get("runtimeProfileTab")).toBe("compute");
    expect(new URLSearchParams(first.router.state.location.search).get("keep")).toBe("1");
    await act(() => first.router.navigate("/w/a/settings?section=platform-sandbox&runtimeTab=development&runtimeProfileTab=disk&keep=1"));
    expect(screen.getByRole("tab", { name: "磁盘规格" }).getAttribute("aria-selected")).toBe("true");
    await act(() => first.router.navigate(-1));
    expect(screen.getByRole("tab", { name: "计算规格" }).getAttribute("aria-selected")).toBe("true");
    await act(() => first.router.navigate(1));
    expect(screen.getByRole("tab", { name: "磁盘规格" }).getAttribute("aria-selected")).toBe("true");
    const search = first.router.state.location.search.replace(/^.*runtimeTab=development&/, "");
    first.unmount();
    mount("development", false, false, search);
    expect((await screen.findByRole("tab", { name: "磁盘规格" })).getAttribute("aria-selected")).toBe("true");
  });
  it("镜像搜索输入与已应用URL分离，完整筛选快照在刷新和历史导航中恢复", async () => {
    const user = userEvent.setup();
    const first = mount("images", false, false, "imageSearch=Task&imageStatus=enabled&keep=1");
    const input = await screen.findByRole("textbox", { name: "搜索镜像" });
    expect((input as HTMLInputElement).value).toBe("Task");
    expect(within(screen.getByRole("table")).getAllByRole("row")).toHaveLength(3);
    await user.clear(input);
    await user.type(input, "Runtime v2");
    expect(new URLSearchParams(first.router.state.location.search).get("imageSearch")).toBe("Task");
    expect(within(screen.getByRole("table")).getAllByRole("row")).toHaveLength(3);
    await user.keyboard("{Enter}");
    expect(first.router.state.historyAction).toBe("REPLACE");
    expect(new URLSearchParams(first.router.state.location.search).get("imageSearch")).toBe("Runtime v2");
    expect(within(screen.getByRole("table")).getAllByRole("row")).toHaveLength(2);
    await user.type(input, " unapplied");
    await act(() => first.router.navigate("/w/a/settings?section=platform-sandbox&runtimeTab=images&imageSearch=Ubuntu&imageStatus=disabled&keep=1"));
    expect((screen.getByRole("textbox", { name: "搜索镜像" }) as HTMLInputElement).value).toBe("Ubuntu");
    expect(screen.getByText("没有匹配的镜像")).toBeTruthy();
    await act(() => first.router.navigate(-1));
    expect((screen.getByRole("textbox", { name: "搜索镜像" }) as HTMLInputElement).value).toBe("Runtime v2");
    expect(screen.getByRole("combobox", { name: "镜像状态" }).textContent).toContain("已启用");
    expect(within(screen.getByRole("table")).getAllByRole("row")).toHaveLength(2);
    await act(() => first.router.navigate(1));
    expect(screen.getByRole("combobox", { name: "镜像状态" }).textContent).toContain("已禁用");
    const search = first.router.state.location.search.replace(/^.*runtimeTab=images&/, "");
    first.unmount();
    mount("images", false, false, search);
    expect((await screen.findByRole("textbox", { name: "搜索镜像" }) as HTMLInputElement).value).toBe("Ubuntu");
    expect(screen.getByRole("combobox", { name: "镜像状态" }).textContent).toContain("已禁用");
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    const restored = new URLSearchParams(screen.getByTestId("location").textContent ?? "");
    expect(restored.has("imageSearch")).toBe(false);
    expect(restored.has("imageStatus")).toBe(false);
    expect(restored.get("keep")).toBe("1");
  });
  it("平台真实组合只出现一个 Sandbox Image 标题，无内部重复保存", async () => {
    mount("images", false, true);
    await screen.findByRole("table", { name: "镜像列表" });
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getByRole("heading", { level: 1 }).textContent).toBe("Sandbox Image");
    expect(screen.queryByRole("button", { name: "保存配置" })).toBeNull();
  });
  it("未确认持久能力的集群不能加入 SkyBot", async () => {
    vi.mocked(api.listSandboxProviderInstances).mockResolvedValue([
      local,
      { ...planned, supportsPersistentWorkspace: undefined },
    ]);
    const user = userEvent.setup();
    mount("development");
    await user.click(await screen.findByRole("button", { name: "添加集群" }));
    const picker = screen.getByRole("dialog", { name: "添加SkyBot集群" });
    expect(
      within(picker).queryByRole("checkbox", { name: "选择备用集群" }),
    ).toBeNull();
    expect(api.saveSandboxRuntime).not.toHaveBeenCalled();
  });
  it("详情与编辑在同一抽屉，保留 Token 且以集群 revision 保存预算", async () => {
    vi.mocked(api.saveSandboxProviderInstance).mockResolvedValue({
      ...external,
      cpuBudgetMillis: 96000,
      revision: 4,
    });
    const user = userEvent.setup();
    mount("clusters");
    await user.click(
      await screen.findByRole("button", { name: "外部任务集群" }),
    );
    const drawer = screen.getByRole("dialog", { name: "外部任务集群" });
    await user.click(within(drawer).getByRole("button", { name: "编辑" }));
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(
      (screen.getByLabelText("连接 Token") as HTMLInputElement).value,
    ).toBe("");
    expect(screen.queryByLabelText("区域")).toBeNull();
    expect(screen.queryByLabelText("凭据引用")).toBeNull();
    const cpu = screen.getByLabelText("总 CPU（核）");
    await user.clear(cpu);
    await user.type(cpu, "96");
    await user.click(screen.getByRole("button", { name: "保存集群" }));
    await waitFor(() =>
      expect(api.saveSandboxProviderInstance).toHaveBeenCalledWith(
        expect.objectContaining({
          expectedRevision: 3,
          connectionToken: undefined,
          instance: expect.objectContaining({
            id: external.id,
            name: external.name,
            cpuBudgetMillis: 96000,
            protocolVersions: external.protocolVersions,
          }),
        }),
      ),
    );
  });
  it("集群冲突保留输入，读取失败不丢草稿，读取最新后使用新 revision 保存", async () => {
    vi.mocked(api.saveSandboxProviderInstance)
      .mockRejectedValueOnce(Object.assign(new Error("revision 冲突"), {status:409, code:"provider.revision_conflict"}))
      .mockResolvedValueOnce({
        ...external,
        cpuBudgetMillis: 128000,
        revision: 8,
      });
    const user = userEvent.setup();
    mount("clusters");
    await user.click(
      await screen.findByRole("button", { name: "外部任务集群" }),
    );
    await user.click(
      within(screen.getByRole("dialog")).getByRole("button", { name: "编辑" }),
    );
    await user.clear(screen.getByLabelText("总 CPU（核）"));
    await user.type(screen.getByLabelText("总 CPU（核）"), "96");
    await user.type(screen.getByLabelText("连接 Token"), "draft-token");
    await user.click(screen.getByRole("button", { name: "保存集群" }));
    expect((await screen.findByRole("alert")).textContent).toContain(
      "资源已更新",
    );
    vi.mocked(api.listSandboxProviderInstances).mockRejectedValueOnce(
      Object.assign(new Error("暂时离线"), {status:503, code:"provider.unavailable"}),
    );
    await user.click(
      screen.getByRole("button", { name: "放弃输入并读取最新集群" }),
    );
    expect(await screen.findByText(/读取失败：服务暂不可用/)).toBeTruthy();
    expect(
      (screen.getByLabelText("连接 Token") as HTMLInputElement).value,
    ).toBe("draft-token");
    expect(
      (screen.getByLabelText("总 CPU（核）") as HTMLInputElement).value,
    ).toBe("96");
    vi.mocked(api.listSandboxProviderInstances).mockResolvedValueOnce([
      local,
      planned,
      { ...external, cpuBudgetMillis: 112000, revision: 7 },
    ]);
    await user.click(
      screen.getByRole("button", { name: "放弃输入并读取最新集群" }),
    );
    await waitFor(() => expect(screen.getByText("修订 7")).toBeTruthy());
    expect(screen.queryByRole("alert")).toBeNull();
    expect(
      (screen.getByLabelText("连接 Token") as HTMLInputElement).value,
    ).toBe("");
    expect(
      (screen.getByLabelText("总 CPU（核）") as HTMLInputElement).value,
    ).toBe("112");
    await user.clear(screen.getByLabelText("总 CPU（核）"));
    await user.type(screen.getByLabelText("总 CPU（核）"), "128");
    await user.click(screen.getByRole("button", { name: "保存集群" }));
    await waitFor(() =>
      expect(api.saveSandboxProviderInstance).toHaveBeenLastCalledWith(
        expect.objectContaining({
          expectedRevision: 7,
          connectionToken: undefined,
          instance: expect.objectContaining({ cpuBudgetMillis: 128000 }),
        }),
      ),
    );
  });
  it("新集群 ID 由服务端生成，连接 Token 不落到浏览器存储", async () => {
    vi.mocked(api.saveSandboxProviderInstance).mockResolvedValue({
      ...external,
      id: "c123456",
      name: "新集群",
      revision: 1,
    });
    const user = userEvent.setup();
    mount("clusters");
    await user.click(await screen.findByRole("button", { name: "接入集群" }));
    expect(
      (screen.getByLabelText("集群 ID") as HTMLInputElement).readOnly,
    ).toBe(true);
    await user.type(screen.getByLabelText("集群名称"), "新集群");
    await user.click(screen.getByRole("combobox", { name: "Provider" }));
    await user.click(screen.getByRole("option", { name: "E2B Sandbox" }));
    await user.type(screen.getByLabelText("连接地址"), "unix:///run/new.sock");
    await user.type(
      screen.getByLabelText("连接 Token"),
      "test-connection-token",
    );
    await user.type(screen.getByLabelText("总 CPU（核）"), "32");
    await user.type(screen.getByLabelText("总内存（GiB）"), "64");
    await user.click(
      within(screen.getByRole("dialog")).getByRole("button", {
        name: /^接入集群$/,
      }),
    );
    await waitFor(() =>
      expect(api.saveSandboxProviderInstance).toHaveBeenCalledWith(
        expect.objectContaining({
          expectedRevision: 0,
          connectionToken: "test-connection-token",
          instance: expect.objectContaining({
            id: "",
            name: "新集群",
            cpuBudgetMillis: 32000,
            memoryBudgetMiB: 65536,
          }),
        }),
      ),
    );
    expect(
      JSON.stringify({ ...localStorage, ...sessionStorage }),
    ).not.toContain("test-connection-token");
    await waitFor(() =>
      expect(screen.queryByLabelText("连接 Token")).toBeNull(),
    );
  });
  it("多集群目录分页只展示当前页，搜索重置页码", async () => {
    vi.mocked(api.listSandboxProviderInstances).mockResolvedValue(
      Array.from({ length: 26 }, (_, index) => ({
        ...local,
        id: `cluster-${index}`,
        name: `集群 ${index}`,
      })),
    );
    const user = userEvent.setup();
    mount("clusters");
    expect(await screen.findByText("1–10 / 26 个集群")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "下一页集群" }));
    expect(screen.getByText("11–20 / 26 个集群")).toBeTruthy();
    await user.type(screen.getByLabelText("搜索集群名称或 ID"), "cluster-25");
    expect(screen.getByText("1–1 / 1 个集群")).toBeTruthy();
    expect(screen.getByRole("button", { name: "集群 25" })).toBeTruthy();
  });
  it("目录读取失败不显示成功空列表，非管理员不发起配置查询", async () => {
    vi.mocked(api.listSandboxProviderInstances).mockRejectedValueOnce(
      new Error("unavailable"),
    );
    mount("clusters");
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      expect.stringContaining("无法读取完整"),
    );
    expect(screen.queryByText("尚未接入 Provider 集群")).toBeNull();
    cleanup();
    vi.clearAllMocks();
    vi.mocked(api.getCurrentIdentity).mockResolvedValue({
      userId: "user",
      displayName: "User",
      isAdmin: false,
      workspaceMemberships: [],
    });
    mount("clusters");
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      expect.stringContaining("仅平台管理员"),
    );
    expect(api.getSandboxRuntime).not.toHaveBeenCalled();
  });
  it("Task Flow 与 Automations 仅允许标准 E2B 集群且屏蔽 agent-sandbox，SkyBot 仍禁止标准 E2B", async () => {
    const e2bFeatures = ["bootstrap", "lifecycle", "runner-access"].map((name) => ({ name, version: 1 }));
    const e2bDefinition: SandboxProviderDefinition = {
      id: "e2b",
      name: "Standard E2B Sandbox",
      protocolVersions: ["fusion.provider/v1"],
      features: e2bFeatures,
      artifactKinds: ["oci-image"],
      platforms: ["linux/arm64"],
      revision: 1,
    };
    const e2bPrimary: SandboxProviderInstance = {
      ...local,
      id: "e2b-task-pool",
      name: "默认 E2B 集群",
      providerId: "e2b",
      endpoint: "http://sandbox-manager.sandbox-system.svc.cluster.local:8080",
      features: e2bFeatures,
      runnerAccessModes: ["direct"],
      supportsPersistentWorkspace: false,
      connectionTokenConfigured: true,
    };
    const e2bInstance: SandboxProviderInstance = {
      ...planned,
      id: "e2b-cube-pool",
      name: "Cube E2B 网关",
      providerId: "e2b",
      endpoint: "http://cube-e2b.sandbox-system.svc.cluster.local:8080",
      features: e2bFeatures,
      runnerAccessModes: ["direct"],
      supportsPersistentWorkspace: false,
      connectionTokenConfigured: true,
    };
    vi.mocked(api.listSandboxProviderDefinitions).mockResolvedValue([definition, e2bDefinition]);
    vi.mocked(api.listSandboxProviderInstances).mockResolvedValue([local, e2bPrimary, e2bInstance]);
    vi.mocked(api.getSandboxRuntime).mockResolvedValue({
      ...catalog,
      workflow: { ...catalog.workflow, clusterIds: [local.id, e2bPrimary.id], clusterId: e2bPrimary.id },
      agents: { ...catalog.agents!, clusterIds: [e2bPrimary.id], clusterId: e2bPrimary.id },
    });

    const user = userEvent.setup();
    const first = mount("workflow");
    expect(await screen.findByText("仅支持标准 E2B 沙箱集群")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "编辑配置" }));
    expect(
      (screen.getByRole("button", { name: "将内建集群设为默认" }) as HTMLButtonElement).disabled,
    ).toBe(true);
    await user.click(screen.getAllByRole("button", { name: "添加集群" })[0]);
    const workflowPicker = screen.getByRole("dialog", { name: "添加Task Flow集群" });
    expect(within(workflowPicker).queryByRole("checkbox", { name: "选择内建集群" })).toBeNull();
    await user.click(within(workflowPicker).getByRole("checkbox", { name: "选择Cube E2B 网关" }));
    await user.click(within(workflowPicker).getByRole("button", { name: "添加选中集群" }));
    await user.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() =>
      expect(api.saveSandboxRuntime).toHaveBeenCalledWith(
        expect.objectContaining({
          catalog: expect.objectContaining({
            workflow: expect.objectContaining({
              clusterIds: ["local-a", "e2b-task-pool", "e2b-cube-pool"],
            }),
          }),
        }),
      ),
    );
    first.unmount();

    const second = mount("agents");
    await user.click(await screen.findByRole("button", { name: "添加集群" }));
    const agentsPicker = screen.getByRole("dialog", { name: "添加Automations集群" });
    expect(within(agentsPicker).queryByRole("checkbox", { name: "选择内建集群" })).toBeNull();
    expect(within(agentsPicker).getByRole("checkbox", { name: "选择Cube E2B 网关" })).toBeTruthy();
    second.unmount();

    mount("development");
    await user.click(await screen.findByRole("button", { name: "添加集群" }));
    const devPicker = screen.getByRole("dialog", { name: "添加SkyBot集群" });
    expect(within(devPicker).queryByRole("checkbox", { name: "选择Cube E2B 网关" })).toBeNull();
  });
  it("接入 Standard E2B Sandbox 支持 http 地址、direct 访问模式和 E2B 专属配置并展示详情", async () => {
    const e2bFeatures = ["bootstrap", "lifecycle", "runner-access"].map((name) => ({ name, version: 1 }));
    const e2bDefinition: SandboxProviderDefinition = {
      id: "e2b",
      name: "Standard E2B Sandbox",
      protocolVersions: ["fusion.provider/v1"],
      features: e2bFeatures,
      artifactKinds: ["oci-image"],
      platforms: ["linux/arm64"],
      revision: 1,
    };
    vi.mocked(api.listSandboxProviderDefinitions).mockResolvedValue([definition, e2bDefinition]);
    vi.mocked(api.saveSandboxProviderInstance).mockImplementation(async (input) => ({
      ...input.instance,
      id: "c-e2b-new",
      connectionTokenConfigured: true,
      connectionStatus: "registered",
      supportsPersistentWorkspace: false,
      revision: 1,
    }));

    const user = userEvent.setup();
    mount("clusters");
    await user.click(await screen.findByRole("button", { name: "接入集群" }));
    await user.type(screen.getByLabelText("集群名称"), "Cube E2B 网关");
    await user.click(screen.getByRole("combobox", { name: "Provider" }));
    await user.click(screen.getByRole("option", { name: "Standard E2B Sandbox" }));
    await user.type(screen.getByLabelText("连接地址"), "http://cube-e2b.sandbox-system.svc.cluster.local:8080");
    await user.type(screen.getByLabelText("连接 Token"), "e2b-api-token");
    await user.type(screen.getByLabelText("总 CPU（核）"), "32");
    await user.type(screen.getByLabelText("总内存（GiB）"), "64");
    await user.type(screen.getByLabelText("Sandbox 域名"), "cube.local");
    await user.type(screen.getByLabelText("envd 数据代理地址"), "cube-gw.sandbox-system.svc:7788");
    await user.click(screen.getByRole("combobox", { name: "数据面协议" }));
    await user.click(screen.getByRole("option", { name: "HTTP" }));
    await user.type(screen.getByLabelText("默认模板 ID"), "fusion-cube-e2b");
    await user.type(screen.getByLabelText("隔离运行时"), "kata");
    await user.click(screen.getByRole("checkbox", { name: "支持沙箱挂起与恢复" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: /^接入集群$/ }));

    await waitFor(() =>
      expect(api.saveSandboxProviderInstance).toHaveBeenCalledWith(
        expect.objectContaining({
          expectedRevision: 0,
          connectionToken: "e2b-api-token",
          instance: expect.objectContaining({
            providerId: "e2b",
            endpoint: "http://cube-e2b.sandbox-system.svc.cluster.local:8080",
            runnerAccessModes: ["direct"],
            e2bConfig: {
              sandboxDomain: "cube.local",
              dataProxyAddr: "cube-gw.sandbox-system.svc:7788",
              dataScheme: "http",
              defaultTemplate: "fusion-cube-e2b",
              isolationRuntime: "kata",
              supportsPauseResume: true,
            },
          }),
        }),
      ),
    );
    expect(await screen.findByText("cube.local")).toBeTruthy();
    expect(screen.getByText("cube-gw.sandbox-system.svc:7788")).toBeTruthy();
    expect(screen.getByText("fusion-cube-e2b")).toBeTruthy();
    expect(screen.getByText("kata")).toBeTruthy();
    expect(screen.getByText("支持沙箱挂起与恢复")).toBeTruthy();
  });
});
it("未知分配与已记录的零分配不同，超配数值不截断", () => {
  const first = render(
    <ResourceWatermarks
      cluster={{
        ...local,
        allocationStatus: "unknown",
        allocatedCpuMillis: 0,
        allocatedMemoryMiB: 0,
      }}
    />,
  );
  expect(screen.queryAllByRole("meter")).toHaveLength(0);
  expect(screen.getByText("— / 64 核")).toBeTruthy();
  first.unmount();
  render(
    <ResourceWatermarks
      cluster={{ ...local, allocatedCpuMillis: 128000, allocatedMemoryMiB: 0 }}
    />,
  );
  const cpu = screen.getByRole("meter", { name: "内建集群CPU分配水位" });
  expect(cpu.getAttribute("aria-valuenow")).toBe("100");
  expect(cpu.getAttribute("aria-valuetext")).toContain("200%");
  expect(screen.getByText("0 / 128 GiB")).toBeTruthy();
});
it("compact 水位条横向双列并排，集群行编辑操作使用图标加文字", async () => {
  const { container } = render(<ResourceWatermarks cluster={local} compact />);
  const grid = container.firstElementChild as HTMLElement;
  expect(grid.className).toContain("grid-cols-2");
  expect(grid.querySelectorAll('[data-slot="resource-watermark"]')).toHaveLength(2);
  cleanup();

  const user = userEvent.setup();
  mount("clusters");
  const editButton = await screen.findByRole("button", { name: "编辑外部任务集群" });
  expect(editButton.hasAttribute("data-table-action")).toBe(true);
  expect(editButton.textContent).toBe("编辑");
  expect(editButton.querySelector("svg")).toBeTruthy();
  await user.click(editButton);
  expect(await screen.findByRole("dialog", { name: "外部任务集群" })).toBeTruthy();
});
function Location() {
  return <output data-testid="location">{useLocation().search}</output>;
}
function mount(tab: string, preferences = false, platform = false, search = "") {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createMemoryRouter(
    [
      {
        path: "/w/:workspaceId/settings",
        element: (
          <>
            {platform ? <PlatformSettingsSectionPage section="sandbox" workspaceId="a" identity={{ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true, workspaceMemberships: [] }} organizations={[]} /> : <RuntimeSettingsPage workspaceId="a" />}
            <Location />
          </>
        ),
      },
    ],
    {
      initialEntries: [
        `/w/a/settings?section=platform-sandbox&runtimeTab=${tab}${search ? `&${search}` : ""}`,
      ],
    },
  );
  return {
    router,
    client,
    ...render(
      <QueryClientProvider client={client}>
        {preferences ? <ConsolePreferencesProvider><RouterProvider router={router} /></ConsolePreferencesProvider> : <RouterProvider router={router} />}
      </QueryClientProvider>,
    ),
  };
}
