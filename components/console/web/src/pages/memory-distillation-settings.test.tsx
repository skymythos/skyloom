// @vitest-environment jsdom

import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import { MemoryDistillationSettings } from "./memory-distillation-settings";
import { getMemoryDistillation, saveMemoryDistillation, type MemoryDistillationOverview } from "../lib/memory-distillation-api";

vi.mock("../lib/memory-distillation-api", () => ({
  getMemoryDistillation: vi.fn(),
  saveMemoryDistillation: vi.fn(),
}));

const overview = {
  enabled: true,
  revision: 4,
  source: "native" as const,
  status: "ready" as const,
};

function renderSettings(pollIntervalMs?: number, inline = false) {
  const client = createQueryClient({ notify });
  return { client, ...render(<QueryClientProvider client={client}><MemoryDistillationSettings pollIntervalMs={pollIntervalMs} inline={inline} /></QueryClientProvider>) };
}

afterEach(() => {
  vi.useRealTimers();
  vi.clearAllMocks();
  cleanup();
  vi.mocked(getMemoryDistillation).mockReset();
  vi.mocked(saveMemoryDistillation).mockReset();
});

describe("MemoryDistillationSettings", () => {
  it("原生记忆引擎只控制启停，保存时不提交平台模型", async () => {
    vi.mocked(getMemoryDistillation).mockResolvedValue({
      ...overview,
      source: "native",
    });
    vi.mocked(saveMemoryDistillation).mockResolvedValue({
      ...overview,
      source: "native",
      revision: 5,
    });
    const user = userEvent.setup();
    renderSettings();

    await user.click(await screen.findByRole("button", { name: "配置提炼" }));
    expect(screen.queryByText(/Mem0/)).toBeNull();
    expect(screen.queryByRole("combobox", { name: "Memory 提炼模型" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "保存设置" }));

    await waitFor(() =>
      expect(saveMemoryDistillation).toHaveBeenCalledWith({
        enabled: true,
        expectedRevision: 4,
      }),
    );
  });

  it("关闭时允许不选择模型，并展示已保存的处理状态", async () => {
    vi.mocked(getMemoryDistillation).mockResolvedValue({ ...overview, enabled: false, status: "disabled" });
    vi.mocked(saveMemoryDistillation).mockResolvedValue({ ...overview, enabled: false, revision: 5, status: "disabled" });
    const user = userEvent.setup();
    renderSettings();

    expect(await screen.findByText("已关闭")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "配置提炼" }));
    expect(screen.queryByText("等待")).toBeNull();
    expect(screen.queryByText("任务内容暂时无法解析")).toBeNull();
    await user.click(
      screen.getByRole("switch", { name: "启用 Memory 自动提炼" }),
    );
    await user.click(
      screen.getByRole("switch", { name: "启用 Memory 自动提炼" }),
    );
    await user.click(screen.getByRole("button", { name: "保存设置" }));

    await waitFor(() =>
      expect(saveMemoryDistillation).toHaveBeenCalledWith({
        enabled: false,
        expectedRevision: 4,
      }),
    );
  });

  it("保存冲突保留草稿，并允许显式重新加载", async () => {
    vi.mocked(getMemoryDistillation).mockResolvedValue(overview);
    vi.mocked(saveMemoryDistillation).mockRejectedValue(new ApiClientError(409, "memory_distillation.revision_conflict", "revision conflict", undefined));
    const user = userEvent.setup();
    renderSettings();

    await user.click(await screen.findByRole("button", { name: "配置提炼" }));
    const toggle = screen.getByRole("switch", { name: "启用 Memory 自动提炼" });
    await user.click(toggle);
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    expect(await screen.findByText("保存失败：配置已被其他管理员更新。")).toBeTruthy();
    expect(notify.success).not.toHaveBeenCalled();
    expect(notify.error).not.toHaveBeenCalled();
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    await user.click(screen.getByRole("button", { name: "重新加载" }));
    await waitFor(() => expect(vi.mocked(getMemoryDistillation).mock.calls.length).toBeGreaterThanOrEqual(2));
    expect(toggle.getAttribute("data-state")).toBe("checked");
  });

  it("轮询到新 revision 时仍以载入草稿时的 revision 保存", async () => {
    vi.mocked(getMemoryDistillation)
      .mockResolvedValueOnce(overview)
      .mockResolvedValue({ ...overview, revision: 5, status: "disabled" });
    vi.mocked(saveMemoryDistillation).mockResolvedValue({ ...overview, revision: 6 });
    const user = userEvent.setup();
    renderSettings(1);

    await user.click(await screen.findByRole("button", { name: "配置提炼" }));
    await waitFor(() => expect(vi.mocked(getMemoryDistillation).mock.calls.length).toBeGreaterThanOrEqual(2));
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(saveMemoryDistillation).toHaveBeenCalledWith({ enabled: true, expectedRevision: 4 }));
  });

  it("内联首屏直接显示编辑控件，组件重绘保留草稿", async () => {
    vi.mocked(getMemoryDistillation).mockResolvedValue(overview);
    const user = userEvent.setup();
    const client = createQueryClient({ notify });
    const view = render(<QueryClientProvider client={client}><MemoryDistillationSettings inline /></QueryClientProvider>);

    const toggle = await screen.findByRole("switch", { name: "启用 Memory 自动提炼" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("button", { name: "配置提炼" })).toBeNull();
    await user.click(toggle);
    view.rerender(<QueryClientProvider client={client}><MemoryDistillationSettings inline /></QueryClientProvider>);
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    expect(screen.getByRole("button", { name: "保存设置" })).toBeTruthy();
  });

  it("内联轮询不覆盖编辑起点和草稿", async () => {
    vi.mocked(getMemoryDistillation)
      .mockResolvedValueOnce(overview)
      .mockResolvedValue({ ...overview, enabled: false, revision: 5, status: "disabled" });
    vi.mocked(saveMemoryDistillation).mockResolvedValue({ ...overview, enabled: false, revision: 6 });
    const user = userEvent.setup();
    const { client } = renderSettings(60_000, true);

    const toggle = await screen.findByRole("switch", { name: "启用 Memory 自动提炼" });
    await user.click(toggle);
    await client.refetchQueries({ queryKey: ["admin", "memory-distillation"] });
    expect(getMemoryDistillation).toHaveBeenCalledTimes(2);
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(saveMemoryDistillation).toHaveBeenCalledWith({ enabled: false, expectedRevision: 4 }));
  });

  it("内联保存失败保留输入；冲突后显式重载才替换草稿与 revision", async () => {
    vi.mocked(getMemoryDistillation)
      .mockResolvedValueOnce(overview)
      .mockResolvedValue({ ...overview, enabled: false, revision: 5 });
    vi.mocked(saveMemoryDistillation)
      .mockRejectedValueOnce(new ApiClientError(409, "memory_distillation.revision_conflict", "revision conflict", undefined))
      .mockResolvedValue({ ...overview, enabled: true, revision: 6 });
    const user = userEvent.setup();
    renderSettings(60_000, true);

    const toggle = await screen.findByRole("switch", { name: "启用 Memory 自动提炼" });
    await user.click(toggle);
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    expect(await screen.findByText("保存失败：配置已被其他管理员更新。")).toBeTruthy();
    expect(notify.success).not.toHaveBeenCalled();
    expect(notify.error).not.toHaveBeenCalled();
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    await user.click(screen.getByRole("button", { name: "重新加载" }));
    await waitFor(() => expect(screen.queryByText("保存失败：配置已被其他管理员更新。")).toBeNull());
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    await user.click(toggle);
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(saveMemoryDistillation).toHaveBeenLastCalledWith({ enabled: true, expectedRevision: 5 }));
  });

  it("内联取消恢复启停草稿，不提交或改变加载时的 revision", async () => {
    vi.mocked(getMemoryDistillation).mockResolvedValue(overview);
    const user = userEvent.setup();
    renderSettings(60_000, true);
    const toggle = await screen.findByRole("switch", {
      name: "启用 Memory 自动提炼",
    });
    await waitFor(() => expect(toggle.hasAttribute("disabled")).toBe(false));
    expect(screen.queryByText(/Mem0/)).toBeNull();
    expect(screen.queryByRole("combobox")).toBeNull();
    await user.click(toggle);
    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(toggle.getAttribute("data-state")).toBe("checked");
    expect(screen.getByRole("button", { name: "保存设置" }).hasAttribute("disabled")).toBe(true);
    expect(saveMemoryDistillation).not.toHaveBeenCalled();
  });

  it("内联保存成功后保持编辑页，并用新 revision 保存下一次修改", async () => {
    vi.mocked(getMemoryDistillation).mockResolvedValue(overview);
    let finishSave: (value: MemoryDistillationOverview) => void = () => {};
    vi.mocked(saveMemoryDistillation)
      .mockImplementationOnce(() => new Promise<MemoryDistillationOverview>((resolve) => { finishSave = resolve; }))
      .mockResolvedValue({ ...overview, enabled: true, revision: 6 });
    const user = userEvent.setup();
    renderSettings(60_000, true);

    const toggle = await screen.findByRole("switch", { name: "启用 Memory 自动提炼" });
    await waitFor(() => expect(toggle.hasAttribute("disabled")).toBe(false));
    const saveButton = screen.getByRole("button", { name: "保存设置" });
    const saveStatus = screen.getByText("无未保存的修改");
    expect(saveStatus.getAttribute("role")).toBe("status");
    expect(saveButton.hasAttribute("disabled")).toBe(true);
    await user.click(toggle);
    expect(saveStatus.textContent).toBe("有未保存的修改");
    await user.click(saveButton);
    expect(saveButton.getAttribute("aria-busy")).toBe("true");
    expect(saveButton.textContent).toBe("正在保存…");
    expect(notify.success).not.toHaveBeenCalled();
    expect(saveButton.hasAttribute("disabled")).toBe(true);
    finishSave({ ...overview, enabled: false, revision: 5 });
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(saveStatus.textContent).toBe("无未保存的修改");
    expect(saveButton.getAttribute("aria-busy")).toBe("false");
    expect(saveButton.hasAttribute("disabled")).toBe(true);
    expect(screen.queryByRole("dialog")).toBeNull();
    await user.click(toggle);
    expect(saveStatus.textContent).toBe("有未保存的修改");
    await user.click(saveButton);
    await waitFor(() => expect(saveMemoryDistillation).toHaveBeenLastCalledWith({ enabled: true, expectedRevision: 5 }));
  });
});
