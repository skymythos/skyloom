// @vitest-environment jsdom
import { createRef, useState } from "react";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, useNavigate } from "react-router-dom";
import { afterEach, describe, expect, it } from "vitest";
import { AssistantAuthoringProvider, useAssistantAuthoring, type AuthoringTask } from "./assistant-authoring-context";
import { AssistantTextarea } from "./assistant-textarea";
import { AssistantAuthoringTask } from "./assistant-authoring-task";

afterEach(cleanup);
let task: AuthoringTask | undefined;
const ref = createRef<HTMLTextAreaElement>();
function Harness({ readOnly = false, maxCharacters, instructions = false }: { readOnly?: boolean; maxCharacters?: number; instructions?: boolean }) {
  const [value, setValue] = useState("原始职责");
  const [visible, setVisible] = useState(true);
  const [disabled, setDisabled] = useState(false);
  const [fieldsetDisabled, setFieldsetDisabled] = useState(false);
  const authoring = useAssistantAuthoring();
  const navigate = useNavigate();
  task = authoring?.task;
  return <><button onClick={() => navigate("/next")}>离开</button><button onClick={() => navigate(-1)}>返回</button>
    <button onClick={() => setVisible(false)}>卸载字段</button><button onClick={() => setDisabled(true)}>禁用字段</button><button onClick={() => setFieldsetDisabled(true)}>禁用字段组</button>
    <fieldset disabled={fieldsetDisabled}>{visible && <AssistantTextarea ref={ref} id="goal" aria-label="职责" value={value} onValueChange={setValue} assistanceLabel="职责" purpose={instructions ? "instructions" : "responsibility"} maxLength={10} maxCharacters={maxCharacters} disabled={disabled} readOnly={readOnly} />}</fieldset>
    {task && <AssistantAuthoringTask key={task.id} task={task} candidate="清楚的职责" onDismiss={() => authoring?.dismiss()} />}
  </>;
}
function show(readOnly = false, maxCharacters?: number) {
  return render(<MemoryRouter><AssistantAuthoringProvider><Harness readOnly={readOnly} maxCharacters={maxCharacters} /></AssistantAuthoringProvider></MemoryRouter>);
}
describe("AssistantTextarea", () => {
  it("Prompt 展开后沿用同一草稿和 AI 润色回填", async () => {
    render(<MemoryRouter><AssistantAuthoringProvider><Harness instructions /></AssistantAuthoringProvider></MemoryRouter>);
    const user = userEvent.setup();
    const field = ref.current;
    await user.click(screen.getByRole("button", { name: "展开编辑" }));
    await user.click(screen.getByRole("button", { name: "AI 润色：职责" }));
    expect(task).toMatchObject({ value: "原始职责", purpose: "instructions" });
    act(() => { expect(task?.apply("清楚的职责")).toBe("applied"); });
    expect(ref.current).not.toBe(field);
    expect(ref.current?.value).toBe("清楚的职责");
    await user.click(screen.getByRole("button", { name: "关闭编辑 职责" }));
    expect(ref.current).toBe(field);
    expect(field?.value).toBe("清楚的职责");
    expect(task).toBeUndefined();
  });
  it("透传语义与 ref，按钮不提交表单，明确采用才回填", async () => {
    show(); const user = userEvent.setup();
    expect(ref.current).toBe(screen.getByRole("textbox", { name: "职责" }));
    const polish = screen.getByRole("button", { name: "AI 润色：职责" });
    expect(polish.getAttribute("type")).toBe("button");
    await user.click(polish);
    expect(ref.current?.value).toBe("原始职责");
    expect(task).toMatchObject({ value: "原始职责", purpose: "responsibility", maxLength: 10 });
    await user.click(screen.getByRole("button", { name: "采用建议" }));
    expect(ref.current?.value).toBe("清楚的职责"); expect(task).toBeUndefined();
  });
  it("空白提供起草入口，保留连续编辑与焦点", async () => {
    show(); const user = userEvent.setup(); const field = screen.getByRole("textbox", { name: "职责" });
    await user.clear(field); await user.type(field, "新职责"); expect(document.activeElement).toBe(field);
    await user.clear(field); await user.click(screen.getByRole("button", { name: "帮我起草：职责" }));
    expect(task?.value).toBe("");
  });
  it("原文变化拒绝覆盖并提供可恢复提示", async () => {
    show(); const user = userEvent.setup(); await user.click(screen.getByRole("button", { name: "AI 润色：职责" }));
    fireEvent.change(ref.current!, { target: { value: "新输入" } });
    await user.click(screen.getByRole("button", { name: "采用建议" }));
    expect(ref.current?.value).toBe("新输入"); expect(screen.getByRole("alert").textContent).toContain("原文已改动");
  });
  it("过长候选、旧请求、卸载与禁用后均不回填", async () => {
    show(); const user = userEvent.setup(); const button = screen.getByRole("button", { name: "AI 润色：职责" });
    await user.click(button); const first = task!;
    expect(first.apply("超".repeat(11))).toBe("too_long");
    await user.click(button); expect(first.apply("旧建议")).toBe("unavailable");
    const second = task!; await user.click(screen.getByRole("button", { name: "禁用字段" }));
    expect(second.apply("新建议")).toBe("unavailable");
    expect(button.hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("button", { name: "卸载字段" })); expect(second.apply("建议")).toBe("unavailable");
  });
  it("按 Unicode 字符数限制候选，Emoji 在边界内可完整回填", async () => {
    show(false, 2); const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "AI 润色：职责" }));
    const current = task!;
    expect(current.maxCharacters).toBe(2);
    expect(current.apply("😀😀😀")).toBe("too_long");
    expect(ref.current?.value).toBe("原始职责");
    let result = "";
    act(() => { result = current.apply("😀😀"); });
    expect(result).toBe("applied");
    expect(ref.current?.value).toBe("😀😀");
  });
  it("祖先 fieldset 在发起后禁用时不能采用旧候选", async () => {
    show(); const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "AI 润色：职责" }));
    const current = task!;
    await user.click(screen.getByRole("button", { name: "禁用字段组" }));
    expect(ref.current?.matches(":disabled")).toBe(true);
    expect(current.apply("新职责")).toBe("unavailable");
    expect(ref.current?.value).toBe("原始职责");
  });
  it("离开后失效，返回同一页面也不恢复旧操作", async () => {
    show(); const user = userEvent.setup(); await user.click(screen.getByRole("button", { name: "AI 润色：职责" }));
    const old = task!;
    await user.click(screen.getByRole("button", { name: "离开" })); expect(task).toBeUndefined();
    expect(old.apply("旧建议")).toBe("unavailable");
    await user.click(screen.getByRole("button", { name: "返回" })); expect(task).toBeUndefined();
    expect(old.apply("旧建议")).toBe("unavailable");
    expect(ref.current?.value).toBe("原始职责");
  });
  it("只读字段没有助手动作", () => {
    show(true); expect(screen.queryByRole("button", { name: "AI 润色：职责" })).toBeNull();
  });
});
