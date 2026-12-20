// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { Dialog } from "./dialog";
import { MultiSelect } from "./multi-select";

afterEach(cleanup);
it.each(["default", "nested"] as const)("%s 弹窗中的多选列表允许滚轮，关闭后恢复父层滚动锁", async (layer) => {
  function Controlled() {
    const [open, setOpen] = useState(true);
    const [value, setValue] = useState<string[]>([]);
    return <Dialog open={open} title="项目设置" layer={layer} onClose={() => setOpen(false)}>
      <MultiSelect label="代码仓库" placeholder="选择仓库" options={options} value={value} onValueChange={setValue} searchable />
    </Dialog>;
  }
  render(<Controlled />);
  const user = userEvent.setup();
  const trigger = screen.getByRole("button", { name: "代码仓库" });
  await user.click(trigger);
  const list = screen.getByRole("group", { name: "代码仓库" });
  // jsdom 没有布局引擎；只模拟长列表尺寸，滚动锁仍运行真实的 Radix 行为。
  Object.defineProperties(list, { clientHeight: { value: 200 }, scrollHeight: { value: 800 } });
  list.style.overflowY = "auto";
  const wheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  screen.getByRole("checkbox", { name: "开发" }).dispatchEvent(wheel);
  expect(wheel.defaultPrevented).toBe(false);
  const backgroundWheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  document.body.dispatchEvent(backgroundWheel);
  expect(backgroundWheel.defaultPrevented).toBe(true);
  await user.click(screen.getByRole("button", { name: "完成选择" }));
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  await user.click(trigger);
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(screen.getByRole("dialog", { name: "项目设置" })).toBeTruthy();
  const parentLockWheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  document.body.dispatchEvent(parentLockWheel);
  expect(parentLockWheel.defaultPrevented).toBe(true);
  await user.click(screen.getByRole("button", { name: "关闭项目设置" }));
  const releasedWheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  document.body.dispatchEvent(releasedWheel);
  expect(releasedWheel.defaultPrevented).toBe(false);
});
it("标签模式显示已选值，移除后回收焦点，搜索多选不丢失标签", async () => {
  function Controlled() {
    const [value,setValue]=useState(["a"]);
    return <MultiSelect label="资源" placeholder="选择资源" options={options} value={value} onValueChange={setValue} searchable display="tags"/>;
  }
  render(<Controlled/>);
  const user=userEvent.setup();
  const trigger=screen.getByRole("button",{name:"资源"});
  expect(screen.getByRole("button",{name:"移除 开发"})).toBeTruthy();
  await user.click(trigger);
  await user.type(screen.getByRole("textbox",{name:"搜索资源"}),"测试");
  await user.click(screen.getByRole("checkbox",{name:"测试"}));
  await user.keyboard("{Escape}");
  await waitFor(()=>expect(document.activeElement).toBe(trigger));
  await user.click(screen.getByRole("button",{name:"移除 开发"}));
  expect(screen.queryByRole("button",{name:"移除 开发"})).toBeNull();
  expect(screen.getByRole("button",{name:"移除 测试"})).toBeTruthy();
  expect(document.activeElement).toBe(trigger);
  await user.keyboard("{Enter}");
  expect(screen.getByRole("checkbox",{name:"测试"}).getAttribute("aria-checked")).toBe("true");
});
const options = [
  { value: "a", label: "开发" },
  { value: "b", label: "测试" },
];
it("共享多选支持键盘连续勾选、取消勾选与 Escape 焦点回收", async () => {
  const change = vi.fn();
  function Controlled() {
    const [value, setValue] = useState<string[]>([]);
    return (
      <MultiSelect
        label="身份"
        placeholder="选择身份"
        options={options}
        value={value}
        onValueChange={(next) => {
          change(next);
          setValue(next);
        }}
      />
    );
  }
  render(<Controlled />);
  const user = userEvent.setup();
  const trigger = screen.getByRole("button", { name: "身份" });
  trigger.focus();
  await user.keyboard("{Enter}");
  await waitFor(() =>
    expect(document.activeElement).toBe(
      screen.getByRole("checkbox", { name: "开发" }),
    ),
  );
  await user.keyboard(" ");
  await user.tab();
  await user.keyboard(" ");
  expect(screen.getAllByRole("checkbox", { checked: true })).toHaveLength(2);
  expect(change).toHaveBeenLastCalledWith(["a", "b"]);
  await user.keyboard(" ");
  expect(change).toHaveBeenLastCalledWith(["a"]);
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(trigger.textContent).toContain("已选择 1 项");
});
it("受控值由调用方决定，禁用时不可打开", async () => {
  const change = vi.fn();
  const { rerender } = render(
    <MultiSelect
      label="身份"
      placeholder="选择身份"
      options={options}
      value={[]}
      onValueChange={change}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "身份" }));
  await user.click(screen.getByRole("checkbox", { name: "开发" }));
  expect(change).toHaveBeenCalledWith(["a"]);
  expect(
    screen.getByRole("checkbox", { name: "开发" }).getAttribute("aria-checked"),
  ).toBe("false");
  rerender(
    <MultiSelect
      label="身份"
      placeholder="选择身份"
      options={options}
      value={["a"]}
      onValueChange={change}
      disabled
    />,
  );
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(
    (screen.getByRole("button", { name: "身份" }) as HTMLButtonElement)
      .disabled,
  ).toBe(true);
});

it("搜索不会丢失已选项，清空结果和重新打开均可恢复候选", async () => {
  function Controlled() {
    const [value, setValue] = useState<string[]>([]);
    return <MultiSelect label="能力" placeholder="选择能力" options={options} value={value} onValueChange={setValue} searchable />;
  }
  render(<Controlled />);
  const user = userEvent.setup();
  const trigger = screen.getByRole("button", { name: "能力" });
  await user.click(trigger);
  const search = screen.getByRole("textbox", { name: "搜索能力" });
  await waitFor(() => expect(document.activeElement).toBe(search));
  await user.click(screen.getByRole("checkbox", { name: "开发" }));
  await user.type(search, "测试");
  expect(screen.queryByRole("checkbox", { name: "开发" })).toBeNull();
  await user.click(screen.getByRole("checkbox", { name: "测试" }));
  expect(screen.getByRole("status").textContent).toContain("已选择 2 项");
  await user.clear(search);
  expect(screen.getAllByRole("checkbox", { checked: true })).toHaveLength(2);
  await user.type(search, "无匹配");
  expect(screen.getByText("没有匹配的选项")).toBeTruthy();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  await user.click(trigger);
  expect((screen.getByRole("textbox", { name: "搜索能力" }) as HTMLInputElement).value).toBe("");
  expect(screen.getAllByRole("checkbox", { checked: true })).toHaveLength(2);
});
