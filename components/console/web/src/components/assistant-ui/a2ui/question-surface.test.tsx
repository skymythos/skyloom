// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Component, useState, type ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MessageProcessor, type ActionPayload } from "@a2ui/web_core/v1_0";
import { questionCatalog } from "./catalog";
import { buildQuestionSurface, parseQuestionAction, QUESTION_CATALOG_ID } from "./model";
import { A2uiQuestionSurface } from "./question-surface";
import type { A2uiQuestionSurfaceProps } from "./types";

const labels = { accept: "提交回答", decline: "拒绝", cancel: "取消" };
const fields: A2uiQuestionSurfaceProps["fields"] = [
  { name: "plan/~name", field: { type: "string", title: "方案", enum: ["灰度", "全量"] } },
  { name: "replicas", field: { type: "integer", title: "副本数" } },
  { name: "note", field: { type: "string", title: "说明" } },
];

function baseProps(): A2uiQuestionSurfaceProps {
  return { scopeKey: "session-a", questionId: "question-a", fields, answers: {}, disabled: false, errors: {}, labels, onChange: vi.fn(), onAction: vi.fn() };
}

function ControlledQuestion({ onAction }: { onAction: A2uiQuestionSurfaceProps["onAction"] }) {
  const [answers, setAnswers] = useState<Record<string, unknown>>({});
  return <><h2 id="question-question-a">补充发布参数</h2><A2uiQuestionSurface {...baseProps()} answers={answers} onAction={onAction} onChange={(name, value) => {
    setAnswers((previous) => ({ ...previous, [name]: value }));
  }} /></>;
}

function payload(overrides: Partial<ActionPayload> = {}): ActionPayload {
  return { name: "accept", surfaceId: "surface-1", sourceComponentId: "root", timestamp: "2026-01-01T00:00:00Z", context: { answers: { note: "当前值" } }, ...overrides };
}

class ErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  render() { return this.state.failed ? <div>字段回退</div> : this.props.children; }
}

afterEach(cleanup);

describe("A2UI question contract", () => {
  it("构造 v1.0 surface 并转义字段 JSON Pointer", () => {
    const message = buildQuestionSurface(baseProps(), "surface-1");
    expect("createSurface" in message).toBe(true);
    if (!("createSurface" in message)) return;
    expect(message.createSurface.catalogId).toBe(QUESTION_CATALOG_ID);
    expect(message.createSurface.components).toEqual(expect.arrayContaining([
      expect.objectContaining({ id: "field_0", value: { "@path": "/answers/plan~1~0name" }, error: { "@path": "/errors/plan~1~0name" } }),
      expect.objectContaining({ id: "root", submit: { event: { name: "accept", context: { answers: { "@path": "/answers" } } } } }),
    ]));
    expect(() => buildQuestionSurface({ ...baseProps(), fields: [{ name: "constructor", field: {} }] }, "surface-1")).toThrow();
    expect(() => buildQuestionSurface({ ...baseProps(), fields: [{ name: "", field: {} }] }, "surface-1")).toThrow();
  });

  it("只接收正确 surface、动作来源和 answers 对象", () => {
    expect(parseQuestionAction(payload(), "surface-1", false)).toEqual({ action: "accept", answers: { note: "当前值" } });
    expect(parseQuestionAction(payload({ surfaceId: "other" }), "surface-1", false)).toBeUndefined();
    expect(parseQuestionAction(payload({ name: "decline" }), "surface-1", false)).toBeUndefined();
    expect(parseQuestionAction(payload({ name: "other" }), "surface-1", false)).toBeUndefined();
    expect(parseQuestionAction(payload({ context: { answers: [] } }), "surface-1", false)).toBeUndefined();
    expect(parseQuestionAction(payload({ context: { answers: {}, extra: true } }), "surface-1", false)).toBeUndefined();
    expect(parseQuestionAction(payload(), "surface-1", true)).toBeUndefined();
  });

  it("自定义 catalog 拒绝 functionCall 动作", () => {
    const message = buildQuestionSurface(baseProps(), "surface-1");
    if (!("createSurface" in message)) throw new Error("expected createSurface");
    const root = message.createSurface.components?.[0];
    if (!root) throw new Error("expected root component");
    root.submit = { functionCall: { "@call": "unsafe" } };
    const processor = new MessageProcessor([questionCatalog]);
    expect(() => processor.processMessages(message)).toThrow();
    processor.dispose();
  });
});

describe("A2uiQuestionSurface", () => {
  it("编辑通过字段 setter 更新当前值，只在确认时提交", async () => {
    const user = userEvent.setup();
    const onAction = vi.fn();
    render(<ControlledQuestion onAction={onAction} />);
    await user.click(await screen.findByRole("radio", { name: "灰度" }));
    expect(screen.getByRole("form", { name: "补充发布参数" })).toBeTruthy();
    await user.type(screen.getByRole("spinbutton", { name: "副本数" }), "2");
    await user.type(screen.getByRole("textbox", { name: "说明" }), "先观察");
    expect(onAction).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    await waitFor(() => expect(onAction).toHaveBeenCalledWith("accept", { "plan/~name": "灰度", replicas: 2, note: "先观察" }));
    expect(onAction).toHaveBeenCalledTimes(1);
  });

  it("清空数字字段后提交当前答案", async () => {
    const user = userEvent.setup();
    const onAction = vi.fn();
    render(<ControlledQuestion onAction={onAction} />);
    const input = await screen.findByRole("spinbutton", { name: "副本数" });
    await user.type(input, "2");
    await user.clear(input);
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    await waitFor(() => expect(onAction).toHaveBeenCalledWith("accept", {}));
  });

  it("同一问题轮询、错误和禁用更新保持输入节点和草稿", async () => {
    const user = userEvent.setup();
    const props = baseProps();
    const { rerender } = render(<A2uiQuestionSurface {...props} />);
    const input = await screen.findByRole("textbox", { name: "说明" }) as HTMLTextAreaElement;
    await user.type(input, "正在编辑");
    expect(props.onChange).toHaveBeenCalled();
    expect(props.answers).toEqual({});
    rerender(<A2uiQuestionSurface {...props} fields={fields.map((field) => ({ ...field }))} answers={{}} errors={{ note: "请检查说明" }} />);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("请检查说明"));
    expect(screen.getByRole("textbox", { name: "说明" })).toBe(input);
    expect(input.value).toBe("正在编辑");
    expect(document.activeElement).toBe(input);
    rerender(<A2uiQuestionSurface {...props} answers={{ note: "正在编辑" }} disabled />);
    await waitFor(() => expect(input.disabled).toBe(true));
    expect(screen.getByRole("textbox", { name: "说明" })).toBe(input);
    expect(input.value).toBe("正在编辑");
    await user.click(screen.getByRole("button", { name: "提交回答" }));
    fireEvent.submit(input.closest("form")!);
    expect(props.onAction).not.toHaveBeenCalled();
  });

  it("取消和拒绝各触发指定动作并携带当前答案", async () => {
    const user = userEvent.setup();
    const onAction = vi.fn();
    render(<ControlledQuestion onAction={onAction} />);
    await user.type(await screen.findByRole("textbox", { name: "说明" }), "当前草稿");
    await user.click(screen.getByRole("button", { name: "拒绝" }));
    await waitFor(() => expect(onAction).toHaveBeenCalledWith("decline", { note: "当前草稿" }));
    await user.click(screen.getByRole("button", { name: "取消" }));
    await waitFor(() => expect(onAction).toHaveBeenCalledWith("cancel", { note: "当前草稿" }));
  });

  it("输入和输入法组合不自动提交，原生表单提交只执行一次", async () => {
    const props = baseProps();
    render(<A2uiQuestionSurface {...props} />);
    const input = await screen.findByRole("textbox", { name: "说明" });
    fireEvent.compositionStart(input);
    fireEvent.keyDown(input, { key: "Enter", isComposing: true });
    fireEvent.compositionEnd(input);
    expect(props.onAction).not.toHaveBeenCalled();
    const form = input.closest("form");
    expect(form).not.toBeNull();
    fireEvent.submit(form!);
    await waitFor(() => expect(props.onAction).toHaveBeenCalledTimes(1));
    expect(props.onAction).toHaveBeenCalledWith("accept", {});
  });

  it("问题身份改变后隔离旧 surface，并在卸载后清理", async () => {
    const user = userEvent.setup();
    const dispose = vi.spyOn(MessageProcessor.prototype, "dispose");
    const props = baseProps();
    const { rerender, unmount } = render(<A2uiQuestionSurface {...props} />);
    const first = await screen.findByRole("textbox", { name: "说明" });
    await user.type(first, "旧草稿");
    rerender(<A2uiQuestionSurface {...props} scopeKey="session-b" questionId="question-b" answers={{ note: "新草稿" }} />);
    await waitFor(() => expect((screen.getByRole("textbox", { name: "说明" }) as HTMLTextAreaElement).value).toBe("新草稿"));
    expect(screen.getByRole("textbox", { name: "说明" })).not.toBe(first);
    unmount();
    expect(screen.queryByRole("textbox", { name: "说明" })).toBeNull();
    expect(dispose).toHaveBeenCalledTimes(2);
    dispose.mockRestore();
  });

  it("字段 schema 改变时重建 surface", async () => {
    const props = baseProps();
    const { rerender } = render(<A2uiQuestionSurface {...props} />);
    const first = await screen.findByRole("textbox", { name: "说明" });
    const nextFields = fields.map((item) => item.name === "note" ? { ...item, field: { type: "string", title: "新说明" } } : item);
    rerender(<A2uiQuestionSurface {...props} fields={nextFields} answers={{ note: "新值" }} />);
    const replacement = await screen.findByRole("textbox", { name: "新说明" }) as HTMLTextAreaElement;
    expect(replacement).not.toBe(first);
    expect(replacement.value).toBe("新值");
  });

  it("创建失败销毁 processor 且不暴露部分 surface", async () => {
    const dispose = vi.spyOn(MessageProcessor.prototype, "dispose");
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    const props = baseProps();
    const invalidFields = [{ name: "note", field: { type: 42 } }] as unknown as A2uiQuestionSurfaceProps["fields"];
    const { container } = render(<ErrorBoundary><A2uiQuestionSurface {...props} fields={invalidFields} /></ErrorBoundary>);
    expect(await screen.findByText("字段回退")).toBeTruthy();
    expect(container.querySelector('[data-slot="a2ui-question-surface"]')).toBeNull();
    expect(dispose).toHaveBeenCalled();
    dispose.mockRestore();
    consoleError.mockRestore();
  });
});
