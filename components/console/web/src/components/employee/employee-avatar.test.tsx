// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatMemberAvatar } from "../chat-member-avatar";
import { StaffNavigation } from "../my-ai-navigation";
import { MyAiPage } from "../../pages/my-ai/my-ai-page";
import type { ColleagueApi, Employee } from "../../store/colleague-store";
import {
  EmployeeAvatar,
  employeeAvatarDefinitions,
  employeeAvatarPreset,
  employeeAvatarPresets,
  formatEmployeeAvatarPreset,
  isEmployeeAvatarPreset,
  parseEmployeeAvatarPreset,
  randomEmployeeAvatar,
} from "./employee-avatar";
import { employeeAvatarShapeNames } from "./employee-avatar-presets";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const employee: Employee = {
  id: "release",
  name: "发布检查员工",
  kind: "specialist",
  responsibility: "检查发布",
  revision: 1,
  lifecycle: "active",
  status: "ready",
  reasons: [],
  canTrain: true,
};

function setup(saveError = false, initialOverride?: Partial<Employee>) {
  let saved = { ...employee, ...initialOverride };
  const api = {
    get: vi.fn(async () => saved),
    list: vi.fn(async () => ({ items: [saved], total: 1, page: 1, size: 50 })),
    records: vi.fn(async () => ({ items: [], total: 0 })),
    roleVersions: vi.fn(async () => []),
    experience: vi.fn(async () => ({ items: [], total: 0 })),
    setAvatar: vi.fn(async (input: { avatarPreset: string }) => {
      if (saveError) throw new Error("conflict");
      saved = { ...saved, avatarPreset: input.avatarPreset, revision: saved.revision + 1 };
    }),
  } as unknown as ColleagueApi;
  function Surface() {
    const { search } = useLocation();
    return (
      <>
        <StaffNavigation ownerId="alice" workspaceId="ws" search={search} api={api} />
        <MyAiPage ownerId="alice" workspaceId="ws" api={api} onStartCollaboration={vi.fn()} />
      </>
    );
  }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={["/w/ws/my-ai?section=employees&employee=release"]}>
        <Surface />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return {
    api,
    client,
    updateEmployee: (patch: Partial<Employee>) => {
      saved = { ...saved, ...patch };
    },
    user: userEvent.setup(),
  };
}

describe("员工头像", () => {
  it("支持10款现代原创形体、历史形体兼容与4种材质预设，默认种子稳定且随机候选从不包含SkyBot", () => {
    const renamed = { ...employee, name: "重命名" };
    expect(employeeAvatarPreset(employee)).toBe(employeeAvatarPreset(renamed));
    expect(employeeAvatarPreset({ ...employee, avatarPreset: "cloud-rose" })).toBe("cloud-rose");
    expect(employeeAvatarPreset({ ...employee, avatarPreset: "spark-violet-plush" })).toBe("spark-violet-plush");
    for (let i = 0; i < 20; i++) expect(employeeAvatarPresets).toContain(randomEmployeeAvatar());
    expect(randomEmployeeAvatar("cloud-rose")).not.toBe("cloud-rose");
    expect(employeeAvatarShapeNames).toEqual([
      "spark",
      "mochi",
      "bloom",
      "clover",
      "cloud",
      "shield",
      "dome",
      "hexagon",
      "pebble",
      "squircle",
    ]);
    expect(employeeAvatarDefinitions).toHaveLength(60);
    expect(new Set(employeeAvatarDefinitions.map(({ shape }) => shape)).size).toBe(10);
    expect(new Set(employeeAvatarDefinitions.map(({ bodyColor }) => bodyColor)).size).toBe(6);
    for (const def of employeeAvatarDefinitions) {
      expect(def.bodyColor).toMatch(/^#[0-9a-f]{6}$/i);
      expect(def.eyeColor).toMatch(/^#[0-9a-f]{6}$/i);
    }
    expect(parseEmployeeAvatarPreset("cube-rose")).toEqual({ shape: "cube", color: "rose", material: "flat" });
    expect(parseEmployeeAvatarPreset("spark-violet-plush")).toEqual({ shape: "spark", color: "violet", material: "plush" });
    expect(formatEmployeeAvatarPreset("shield", "blue", "flat")).toBe("shield-blue");
    expect(formatEmployeeAvatarPreset("shield", "blue", "sticker")).toBe("shield-blue-sticker");
    expect(isEmployeeAvatarPreset("grok-bot")).toBe(false);
    expect(isEmployeeAvatarPreset("spark-violet-glass")).toBe(false);

    for (let i = 0; i < 20; i++) {
      const next = randomEmployeeAvatar("cube-rose").split("-");
      expect(next[0]).not.toBe("cube");
      expect(next[1]).not.toBe("rose");
    }
    const view = render(<EmployeeAvatar employee={{ ...employee, kind: "root", avatarPreset: "cloud-rose" }} />);
    expect(view.container.querySelector('[data-avatar-identity="agent"]')).toBeTruthy();
    expect(view.container.querySelector("[data-avatar-preset]")).toBeNull();
  });

  it("旧雇员缺少头像时继承定义的稳定种子，保存值优先，会话流同步员工运行状态动画", () => {
    const definition = { id: "template" };
    const hired = { id: "different-instance", templateId: definition.id };
    expect(employeeAvatarPreset(hired)).toBe("cloud-cyan");
    expect(employeeAvatarPreset(hired)).toBe(employeeAvatarPreset(definition));
    expect(employeeAvatarPreset({ ...hired, avatarPreset: "diamond-blue" })).toBe("diamond-blue");

    const chatView = render(<ChatMemberAvatar name="架构员工" preset="spark-violet-plush" state="thinking" size={20} />);
    const slot = chatView.container.querySelector('[data-slot="employee-avatar"]');
    expect(slot?.getAttribute("data-avatar-preset")).toBe("spark-violet-plush");
    expect(slot?.getAttribute("data-avatar-material")).toBe("plush");
    expect(slot?.getAttribute("data-state")).toBe("thinking");
    expect(slot?.getAttribute("data-animation")).toBe("thinking");
  });

  it("真实详情自定义材质、形体与配色，保存CAS后同步侧栏和详情，关闭回焦", async () => {
    const { api, client, user } = setup();
    client.setQueryData(["marketplace-assets", "workspace", "ws", "agent"], []);
    const trigger = await screen.findByRole("button", { name: "更多操作" });
    await user.click(trigger);
    await user.click(screen.getByRole("menuitem", { name: "更换头像" }));
    const dialog = screen.getByRole("dialog", { name: "更换头像" });

    await user.click(within(dialog).getByRole("radio", { name: "毛绒" }));
    await user.click(within(dialog).getByRole("radio", { name: "灵感星" }));
    await user.click(within(dialog).getByRole("radio", { name: "紫罗兰" }));

    const selected = dialog.querySelector("[data-avatar-preset]")!.getAttribute("data-avatar-preset");
    expect(selected).toBe("spark-violet-plush");

    await user.click(within(dialog).getByRole("button", { name: "保存头像" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(api.setAvatar).toHaveBeenCalledWith({
      employeeId: "release",
      expectedRevision: 1,
      avatarPreset: "spark-violet-plush",
      idempotencyKey: expect.any(String),
    });
    await waitFor(() => expect(document.querySelectorAll('[data-avatar-preset="spark-violet-plush"]')).toHaveLength(2));
    expect(document.activeElement).toBe(trigger);
    expect(client.getQueryState(["marketplace-assets", "workspace", "ws", "agent"])?.isInvalidated).toBe(true);
  });

  it("只读员工支持从更多操作打开IM机器人头像弹窗并下载PNG", async () => {
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    const { user } = setup(false, { canTrain: false, avatarPreset: "shield-blue-sticker" });
    const trigger = await screen.findByRole("button", { name: "更多操作" });
    await user.click(trigger);
    await user.click(screen.getByRole("menuitem", { name: "下载 IM 头像" }));
    const dialog = screen.getByRole("dialog", { name: "下载 IM 头像" });
    expect(dialog.querySelector('[data-avatar-preset="shield-blue-sticker"]')).toBeTruthy();
    await user.click(within(dialog).getByRole("radio", { name: "深色底" }));
    await user.click(within(dialog).getByRole("button", { name: "下载 PNG" }));
    await waitFor(() => expect(clickSpy).toHaveBeenCalled());
    await user.click(within(dialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("打开的草稿固定原版本，后台刷新不能借用新版本覆盖其他修改", async () => {
    const { api, client, updateEmployee, user } = setup(true);
    await user.click(await screen.findByRole("button", { name: "更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "更换头像" }));
    await user.click(screen.getByRole("button", { name: "随机选择" }));
    const selected = screen.getByRole("dialog").querySelector("[data-avatar-preset]")!.getAttribute("data-avatar-preset");
    updateEmployee({ revision: 2, avatarPreset: "cloud-blue" });
    await act(async () => {
      await client.invalidateQueries();
    });
    await user.click(screen.getByRole("button", { name: "保存头像" }));
    await screen.findByRole("alert");
    expect(api.setAvatar).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 1, avatarPreset: selected }));
    await user.click(screen.getByRole("button", { name: "取消" }));
    await user.click(screen.getByRole("button", { name: "更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "更换头像" }));
    expect(screen.getByRole("dialog").querySelector("[data-avatar-preset]")?.getAttribute("data-avatar-preset")).toBe("cloud-blue");
  });

  it("失败保留选择，重试沿用幂等键，取消不发送写入", async () => {
    const { api, user } = setup(true);
    await user.click(await screen.findByRole("button", { name: "更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "更换头像" }));
    await user.click(screen.getByRole("button", { name: "随机选择" }));
    const selected = screen.getByRole("dialog").querySelector("[data-avatar-preset]")!.getAttribute("data-avatar-preset");
    await user.click(screen.getByRole("button", { name: "保存头像" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByRole("dialog").querySelector("[data-avatar-preset]")?.getAttribute("data-avatar-preset")).toBe(selected);
    await user.click(screen.getByRole("button", { name: "保存头像" }));
    await waitFor(() => expect(api.setAvatar).toHaveBeenCalledTimes(2));
    expect(vi.mocked(api.setAvatar!).mock.calls[0]).toEqual(vi.mocked(api.setAvatar!).mock.calls[1]);
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
