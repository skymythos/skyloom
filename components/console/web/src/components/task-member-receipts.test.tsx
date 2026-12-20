// @vitest-environment jsdom
import { render, screen, cleanup } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { TaskMemberReceipts } from "./task-member-receipts";
afterEach(cleanup);
it("成员回执按姓名显示状态，键盘展开产出并打开原会话", async () => {
  const user = userEvent.setup();
  render(<TaskMemberReceipts workspaceId="ws" event={{seq:1,taskId:"task",type:"session.members.completed",at:"2026-10-14T00:00:00Z",data:{members:{status:"ready",members:[{name:"代码审查",status:"ready",text:"审查产出",conversationId:"member-chat",sessionId:"s1"},{name:"设计助手",status:"failed",text:"暂时不可用",sessionId:"s2"}]}}}}/>);
  const disclosure = screen.getByRole("button", { name: /代码审查/ });
  disclosure.focus(); await user.keyboard("{Enter}");
  expect(screen.getByText("审查产出")).toBeTruthy();
  expect(screen.getByRole("link", {name:"查看成员会话"}).getAttribute("href")).toBe("/w/ws/chat?conversation=member-chat");
  expect(screen.getByRole("button", {name:/设计助手.*未完成/})).toBeTruthy();
});
