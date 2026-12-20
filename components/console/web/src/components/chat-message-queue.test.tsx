// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatMessageQueue } from "./chat-message-queue";
import { ConversationComposer } from "./ui/conversation-composer";
import { Textarea } from "./ui/textarea";
afterEach(cleanup);
const items=[{id:"one",text:"第一条"},{id:"two",text:"第二条"},{id:"three",text:"第三条"}];
function callbacks(){return {onEdit:vi.fn(),onSave:vi.fn(),onCancelEdit:vi.fn(),onRemove:vi.fn(),onInsert:vi.fn()};}
describe("共享消息队列合同",()=>{
 it("默认只展示首条，展开后操作对应消息身份",async()=>{
  const actions=callbacks();render(<ChatMessageQueue items={items} {...actions} />);const user=userEvent.setup();
  expect(screen.queryByText("第二条")).toBeNull();expect(screen.getByText("另 2 条")).toBeTruthy();
  await user.click(screen.getByRole("button",{name:"提前插入第 1 条消息"}));expect(actions.onInsert).toHaveBeenCalledWith("one");
  await user.click(screen.getByRole("button",{name:"展开消息队列"}));expect(screen.getByText("第三条")).toBeTruthy();
  await user.click(screen.getByRole("button",{name:"撤销第 2 条消息"}));expect(actions.onRemove).toHaveBeenCalledWith("two");
  await user.click(screen.getByRole("button",{name:"第 3 条消息的更多操作"}));await user.click(screen.getByRole("menuitem",{name:"编辑消息"}));expect(actions.onEdit).toHaveBeenCalledWith("three");
 });
 it("队列编辑不嵌套表单，保留主草稿并尊重 IME 与 Shift+Enter",()=>{
  const actions=callbacks();const change=vi.fn();const view=render(<ConversationComposer queue={<ChatMessageQueue {...actions} items={items} editing={{id:"one",text:"重新编辑",onChange:change}} />}><Textarea aria-label="主输入" defaultValue="下一条草稿" /></ConversationComposer>);
  expect(view.container.querySelector("form form")).toBeNull();const editor=screen.getByRole("textbox",{name:"排队消息内容"});expect(document.activeElement).toBe(editor);
  fireEvent.keyDown(editor,{key:"Enter",isComposing:true});fireEvent.keyDown(editor,{key:"Enter",keyCode:229});fireEvent.keyDown(editor,{key:"Enter",shiftKey:true});expect(actions.onSave).not.toHaveBeenCalled();
  fireEvent.keyDown(editor,{key:"Enter"});expect(actions.onSave).toHaveBeenCalledWith("one");fireEvent.keyDown(editor,{key:"Escape"});expect(actions.onCancelEdit).toHaveBeenCalledOnce();
  expect((screen.getByRole("textbox",{name:"主输入"}) as HTMLTextAreaElement).value).toBe("下一条草稿");
 });
 it("提交与保存中禁用重复操作",()=>{const actions=callbacks();render(<ChatMessageQueue {...actions} disabled items={[{id:"one",text:"待处理",submitting:true}]} />);expect(screen.getByRole("button",{name:"提前插入第 1 条消息"}).hasAttribute("disabled")).toBe(true);expect(screen.getByRole("button",{name:"撤销第 1 条消息"}).hasAttribute("disabled")).toBe(true);});
});
