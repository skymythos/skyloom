// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { StageSnapshot } from "../lib/types";
import { StageResumeDialog } from "./stage-resume-dialog";

afterEach(async () => {
  cleanup();
  // Radix 在卸载后的下一轮回收焦点，须在当前 jsdom 环境销毁前完成。
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)); });
});

const worknodes: StageSnapshot[] = [
  { id: "understand", title: "理解需求", status: "completed" },
  { id: "code", title: "实现代码", status: "running", dependsOn: ["understand"] },
  { id: "review", title: "独立审查", status: "pending", dependsOn: ["code"] },
  { id: "deliver", title: "整理交付", status: "pending", dependsOn: ["review"] },
  { id: "docs", title: "文档整理", status: "completed" },
];

function renderDialog(overrides: Partial<Parameters<typeof StageResumeDialog>[0]> = {}) {
  const onSubmit = vi.fn().mockResolvedValue(undefined);
  render(<StageResumeDialog open stage={worknodes[1]} worknodes={worknodes} executionGeneration={2} hasSideEffects submitting={false} onClose={vi.fn()} onSubmit={onSubmit} {...overrides} />);
  return { onSubmit };
}

describe("StageResumeDialog", () => {
  it("uses the shared Dialog and explicit Tailwind typography instead of removed legacy CSS hooks", () => {
    renderDialog({ hasSideEffects: false });

    const dialog = screen.getByRole("dialog");
    expect(dialog.getAttribute("data-slot")).toBe("dialog-content");
    expect(dialog.className).toContain("font-ui");
    expect(screen.getByRole("heading", { name: "SkyMythos Resume" }).className).toContain("text-base");
    expect(screen.getByLabelText("重跑范围").className).toContain("grid-cols-2");
    expect(screen.getByLabelText("纠正说明 可选").className).toContain("text-sm");
    expect(document.querySelector(".resume-impact, .resume-field, .resume-file-field")).toBeNull();
  });

  it("explains the new-attempt boundary and requires side-effect confirmation", async () => {
    const { onSubmit } = renderDialog();

    expect(screen.getByText("Execution Generation 3")).toBeTruthy();
    expect(screen.getByText("独立审查、整理交付")).toBeTruthy();
    expect(screen.getByText(/无依赖关系的已完成分支会复用现有结果/)).toBeTruthy();
    expect(screen.queryByText("将创建新的 Attempt")).toBeNull();
    expect(screen.getByRole("button", { name: "创建新 Attempt" }).hasAttribute("disabled")).toBe(true);

    fireEvent.change(screen.getByLabelText("纠正说明 可选"), { target: { value: "补齐竞态测试" } });
    fireEvent.click(screen.getByRole("checkbox", { name: /我已确认外部副作用/ }));
    fireEvent.click(screen.getByRole("button", { name: "创建新 Attempt" }));

    await vi.waitFor(() => expect(onSubmit).toHaveBeenCalledWith({ workNodeId: "code", text: "补齐竞态测试", markdown: "", filename: "", confirmSideEffects: true }));
  });

  it("allows a no-correction Resume when no external side effect exists", async () => {
    const { onSubmit } = renderDialog({ hasSideEffects: false });
    fireEvent.click(screen.getByRole("button", { name: "创建新 Attempt" }));
    await vi.waitFor(() => expect(onSubmit).toHaveBeenCalledWith({ workNodeId: "code", text: "", markdown: "", filename: "", confirmSideEffects: false }));
  });

  it("prefills the Composer prompt and allows choosing another started WorkNode", async () => {
    const { onSubmit } = renderDialog({ initialText: "继续修正这个问题" });

    expect((screen.getByLabelText("纠正说明 可选") as HTMLTextAreaElement).value).toBe("继续修正这个问题");
    fireEvent.click(screen.getByRole("combobox", { name: "Resume 起点 WorkNode" }));
    fireEvent.click(await screen.findByRole("option", { name: "理解需求" }));
    fireEvent.click(screen.getByRole("checkbox", { name: /我已确认外部副作用/ }));
    fireEvent.click(screen.getByRole("button", { name: "创建新 Attempt" }));

    await vi.waitFor(() => expect(onSubmit).toHaveBeenCalledWith({ workNodeId: "understand", text: "继续修正这个问题", markdown: "", filename: "", confirmSideEffects: true }));
  });

  it("closes with Escape unless a submission is in progress", () => {
    const onClose = vi.fn();
    const view = renderDialog({ onClose });
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledOnce();
    view.onSubmit.mockClear();
    cleanup();
    renderDialog({ onClose, submitting: true });
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledOnce();
    expect(screen.getByRole("dialog").getAttribute("aria-busy")).toBe("true");
  });
});
