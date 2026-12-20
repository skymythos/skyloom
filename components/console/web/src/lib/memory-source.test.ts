import { expect,it } from "vitest";
import { memorySourceHref } from "./memory-source";
it("来源按原 Workspace 回到会话或任务，不把引用作为任意 URL",()=>{
 expect(memorySourceHref("ws","conversation:c/turn:t")).toBe("/w/ws/chat?conversation=c&turn=t");
 expect(memorySourceHref("ws","task:task-1/worknode:check/attempt:2")).toBe("/w/ws/tasks/task-1");
 expect(memorySourceHref("ws","https://example.com")).toBeUndefined();
 expect(memorySourceHref("","task:t")).toBeUndefined();
});
