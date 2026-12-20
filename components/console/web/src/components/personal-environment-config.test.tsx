// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import * as rpc from "../lib/http-api";
import type { SandboxRuntimeCatalog } from "../lib/types";
import { PersonalEnvironmentConfigDialog, defaultPersonalDiskCapacityGiB, defaultPersonalEnvironmentConfig, resolvePersonalEnvironmentConfig, validatePersonalEnvironmentConfig } from "./personal-environment-config";

vi.mock("../lib/http-api", async () => {
  const actual = await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api");
  return { ...actual, getSandboxRuntimeOptions: vi.fn() };
});

const catalog: SandboxRuntimeCatalog = {
  revision: 1,
  development: {
    images: [{ id: "ubuntu", name: "Ubuntu", operatingSystem: "Linux", image: "registry.example/ubuntu" }],
    sizes: [{ id: "small", name: "小型", cpuRequestMillis: 1000, memoryRequestMiB: 2048, cpuLimitMillis: 2000, memoryLimitMiB: 4096 }],
    defaultImageId: "ubuntu", defaultSizeId: "small",
  },
  workflow: { image: "registry.example/workflow", resources: { id: "workflow", name: "工作流", cpuRequestMillis: 250, memoryRequestMiB: 512, cpuLimitMillis: 1000, memoryLimitMiB: 1024 }, maxRetentionSeconds: 3600 },
  serverless: { image: "registry.example/serverless", sizes: [], defaultSizeId: "", maxRetentionSeconds: 3600 },
  updatedAt: "2026-09-24T00:00:00Z",
};

function renderDialog(onApply = vi.fn(), value = defaultPersonalEnvironmentConfig()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><PersonalEnvironmentConfigDialog value={value} onApply={onApply} onClose={vi.fn()} /></QueryClientProvider>);
  return onApply;
}

let changeTestLanguage = () => {};
function LanguageSwitch() {
  const { setLanguage } = useConsolePreferences();
  changeTestLanguage = () => setLanguage("en");
  return null;
}

beforeEach(() => {
  window.localStorage.removeItem("fusion-language");
  vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue(catalog);
});
afterEach(() => { cleanup(); vi.clearAllMocks(); window.localStorage.removeItem("fusion-language"); });

describe("PersonalEnvironmentConfigDialog", () => {
  it("提交等待时禁用应用，失败后保留草稿并可重试", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const onApply = vi.fn();
    const user = userEvent.setup();
    const dialog = (pending = false, error?: string) => <QueryClientProvider client={client}><PersonalEnvironmentConfigDialog value={defaultPersonalEnvironmentConfig()} onApply={onApply} onClose={vi.fn()} pending={pending} error={error} /></QueryClientProvider>;
    const view = render(dialog());
    const input = await screen.findByRole("textbox", { name: "环境名称" });
    await user.clear(input);
    await user.type(input, "保留的配置");
    await waitFor(() => expect(screen.getByRole("button", { name: "应用配置" })).toHaveProperty("disabled", false));
    await user.click(screen.getByRole("button", { name: "应用配置" }));
    view.rerender(dialog(true));
    const saving = screen.getByRole("button", { name: "正在保存…" });
    expect(saving).toHaveProperty("disabled", true);
    expect(saving.getAttribute("aria-busy")).toBe("true");
    expect(saving.querySelector("svg")).toBeTruthy();
    view.rerender(dialog(false, "保存失败，请重试"));
    expect(screen.getByRole("alert").textContent).toContain("保存失败");
    expect(input).toHaveProperty("value", "保留的配置");
    await user.click(screen.getByRole("button", { name: "应用配置" }));
    expect(onApply).toHaveBeenCalledTimes(2);
    expect(onApply).toHaveBeenLastCalledWith(expect.objectContaining({ name: "保留的配置" }));
  });

  it("切换语言更新校验和操作文案，并保留用户草稿和目录请求", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const user = userEvent.setup();
    const onApply = vi.fn();
    render(<ConsolePreferencesProvider><QueryClientProvider client={client}><LanguageSwitch /><PersonalEnvironmentConfigDialog value={defaultPersonalEnvironmentConfig()} onApply={onApply} onClose={vi.fn()} /></QueryClientProvider></ConsolePreferencesProvider>);
    const name = await screen.findByRole("textbox", { name: "环境名称" });
    await user.clear(name);
    await user.type(name, "my draft");
    act(() => changeTestLanguage());
    expect(screen.getByRole("textbox", { name: "Environment name" })).toBe(name);
    expect((name as HTMLInputElement).value).toBe("my draft");
    expect(screen.getByRole("button", { name: "Apply configuration" })).toBeTruthy();
    expect(rpc.getSandboxRuntimeOptions).toHaveBeenCalledTimes(1);
    await user.clear(name);
    await user.tab();
    expect(screen.getByRole("alert").textContent).toBe("Enter an environment name.");
    expect(onApply).not.toHaveBeenCalled();
  });

  it("只从真实目录解析默认项，显式旧选择失效时拒绝应用", () => {
    const resolved = resolvePersonalEnvironmentConfig(defaultPersonalEnvironmentConfig(), catalog);
    expect(resolved).toMatchObject({ imageTemplateId: "ubuntu", size: "small" });
    expect(resolvePersonalEnvironmentConfig({ ...defaultPersonalEnvironmentConfig(), imageTemplateId: "removed" }, catalog)).toBeNull();
    expect(resolvePersonalEnvironmentConfig(defaultPersonalEnvironmentConfig(), { ...catalog, development: { ...catalog.development, defaultSizeId: "removed" } })).toMatchObject({ size: "" });
    expect(validatePersonalEnvironmentConfig({ ...defaultPersonalEnvironmentConfig(), imageTemplateId: "ubuntu", size: "" }, catalog)).toBe("请选择可用的运行规格。");
  });

  it("不展示开发机 SSH 公钥选项，并能应用独立草稿", async () => {
    const user = userEvent.setup();
    const onApply = renderDialog();
    expect(screen.queryByRole("combobox", { name: "托管 SSH 公钥" })).toBeNull();
    await user.clear(screen.getByRole("textbox", { name: "环境名称" }));
    await user.type(screen.getByRole("textbox", { name: "环境名称" }), " 我的开发机 ");
    await user.click(screen.getByRole("button", { name: "应用配置" }));
    expect(onApply).toHaveBeenCalledWith({ name: "我的开发机", imageTemplateId: "ubuntu", size: "small", idleTimeoutMinutes: 60 });
    expect(defaultPersonalEnvironmentConfig().name).toBe("我的云电脑");
  });

  it("资源规格选项展示上限规格而不是调度预留量", async () => {
    const user = userEvent.setup();
    renderDialog();
    const sizeSelect = await screen.findByRole("combobox", { name: "运行规格" });
    await waitFor(() => expect(sizeSelect.hasAttribute("disabled")).toBe(false));
    await user.click(sizeSelect);
    expect(await screen.findByRole("option", { name: "小型 · 2 vCPU / 4 GiB" })).toBeTruthy();
    expect(screen.queryByRole("option", { name: /1 vCPU \/ 2 GiB/ })).toBeNull();
  });

  it("运行目录读取失败时显示独立重试且阻止应用", async () => {
    vi.mocked(rpc.getSandboxRuntimeOptions).mockRejectedValue(new Error("offline"));
    const onApply = renderDialog();
    expect(await screen.findByText(/无法读取运行配置/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "应用配置" }).hasAttribute("disabled")).toBe(true);
    expect(onApply).not.toHaveBeenCalled();
    vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue(catalog);
    await userEvent.setup().click(screen.getByRole("button", { name: "重试读取运行配置" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "应用配置" }).hasAttribute("disabled")).toBe(false));
  });

  it("按默认磁盘配置解析持久卷容量，并在目录缺失或读盘失败时不伪造 50 GiB", async () => {
    expect(defaultPersonalDiskCapacityGiB(undefined)).toBeUndefined();
    expect(defaultPersonalDiskCapacityGiB({
      ...catalog,
      development: {
        ...catalog.development,
        sizes: [{ ...catalog.development.sizes[0], diskGiB: 20 }],
        disks: [{ id: "disk-100", name: "大盘", capacityGiB: 100 }],
        defaultDiskId: "disk-100",
      },
    })).toBe(100);
    expect(defaultPersonalDiskCapacityGiB({
      ...catalog,
      development: {
        ...catalog.development,
        disks: [{ id: "disk-100", name: "大盘", capacityGiB: 100 }],
        defaultDiskId: "missing",
      },
    })).toBeUndefined();
    expect(defaultPersonalDiskCapacityGiB({
      ...catalog,
      development: {
        ...catalog.development,
        sizes: [{ ...catalog.development.sizes[0], diskGiB: 80 }],
      },
    })).toBe(80);
    expect(defaultPersonalDiskCapacityGiB(catalog)).toBe(50);

    vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue({
      ...catalog,
      development: {
        ...catalog.development,
        disks: [{ id: "disk-100", name: "大盘", capacityGiB: 100 }],
        defaultDiskId: "disk-100",
      },
    });
    const view = render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <PersonalEnvironmentConfigDialog value={defaultPersonalEnvironmentConfig()} onApply={vi.fn()} onClose={vi.fn()} />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("100 GiB 持久卷")).toBeTruthy();
    expect(screen.queryByText("50 GiB 持久卷")).toBeNull();
    view.unmount();

    vi.mocked(rpc.getSandboxRuntimeOptions).mockRejectedValue(new Error("offline"));
    renderDialog();
    expect(await screen.findByText(/无法读取运行配置/)).toBeTruthy();
    expect(screen.getByText("持久卷")).toBeTruthy();
    expect(screen.queryByText("50 GiB 持久卷")).toBeNull();
  });

  it("弹窗内支持双形态单选、运行规格双向联动及按 tier 解析默认规格", async () => {
    const dualTierCatalog: SandboxRuntimeCatalog = {
      ...catalog,
      development: {
        images: [{ id: "ubuntu", name: "Ubuntu", operatingSystem: "Linux", image: "registry.example/ubuntu" }],
        sizes: [
          { id: "companion-slim", name: "轻量协调型", tier: "companion", diskGiB: 10, cpuRequestMillis: 250, memoryRequestMiB: 768, cpuLimitMillis: 1000, memoryLimitMiB: 2048 },
          { id: "small", name: "标准型", tier: "workstation", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 },
        ],
        disks: [{ id: "disk-100", name: "大盘", capacityGiB: 100 }],
        defaultDiskId: "disk-100",
        defaultImageId: "ubuntu",
        defaultSizeId: "small",
      },
    };
    expect(resolvePersonalEnvironmentConfig({ ...defaultPersonalEnvironmentConfig(), tier: "companion" }, dualTierCatalog)).toMatchObject({
      size: "companion-slim",
      tier: "companion",
    });

    vi.mocked(rpc.getSandboxRuntimeOptions).mockResolvedValue(dualTierCatalog);
    const user = userEvent.setup();
    const onApply = renderDialog();

    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByRole("radiogroup", { name: "选择云电脑形态" })).toBeTruthy();
    expect(within(dialog).getByText("100 GiB 持久卷")).toBeTruthy();

    await user.click(within(dialog).getByRole("radio", { name: /轻量云电脑 \+ local-connector/ }));
    expect(within(dialog).getByText("10 GiB 持久卷")).toBeTruthy();

    await user.click(within(dialog).getByRole("combobox", { name: "运行规格" }));
    await user.click(await screen.findByRole("option", { name: "标准型 · 2 vCPU / 4 GiB" }));
    expect(within(dialog).getByText("100 GiB 持久卷")).toBeTruthy();

    await user.click(within(dialog).getByRole("button", { name: "应用配置" }));
    expect(onApply).toHaveBeenCalledWith({
      name: "我的云电脑",
      imageTemplateId: "ubuntu",
      size: "small",
      tier: "workstation",
      idleTimeoutMinutes: 60,
    });
  });
});
