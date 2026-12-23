// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { RootMemoryPanel } from "./root-memory-panel";
import { listPersonalMemories, changePersonalMemoryState, removePersonalMemory } from "../../lib/http-api";
import type { PersonalMemory } from "../../lib/types";
vi.mock("../../lib/http-api", () => ({listPersonalMemories:vi.fn(),changePersonalMemoryState:vi.fn(),removePersonalMemory:vi.fn(),getPersonalMemory:vi.fn(),savePersonalMemory:vi.fn(),listPersonalMemoryHistory:vi.fn(),restorePersonalMemory:vi.fn()}));
const memory:PersonalMemory = {id:"memory1",category:"preference",title:"中文交付",content:"使用中文",enabled:true,source:{kind:"user",label:"本人填写"},revision:2,createdAt:"2026-10-01",updatedAt:"2026-10-02"};
const cursor="00000000-0000-0000-0000-000000000020";
beforeEach(()=>vi.mocked(listPersonalMemories).mockResolvedValue({items:[memory],nextCursor:""}));
afterEach(()=>{cleanup();vi.resetAllMocks();});
function surface(ownerId="alice",path="/") {return <QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}><MemoryRouter initialEntries={[path]}><RootMemoryPanel scope={{ownerId,workspaceId:"ws1"}} /></MemoryRouter></QueryClientProvider>;}
it("以原生游标翻页，返回和更改筛选时不带旧游标",async()=>{
 vi.mocked(listPersonalMemories).mockImplementation(async q=>q.cursor?{items:[{...memory,id:"late",title:"后续记忆"}],nextCursor:""}:{items:[memory],nextCursor:cursor});
 render(surface()); const user=userEvent.setup();await screen.findByText(memory.title);
 await user.click(screen.getByRole("button",{name:"下一页"}));await screen.findByText("后续记忆");
 expect(listPersonalMemories).toHaveBeenLastCalledWith(expect.objectContaining({cursor,size:20}),expect.any(AbortSignal));
 await user.click(screen.getByRole("button",{name:"上一页"}));await screen.findByText(memory.title);
 await user.type(screen.getByRole("textbox",{name:"搜索本人通用记忆"}),"交付");
 await waitFor(()=>expect(listPersonalMemories).toHaveBeenLastCalledWith(expect.objectContaining({query:"交付",cursor:""}),expect.any(AbortSignal)));
});
it("深链由服务端精确定位，不局限于第一屏",async()=>{
 render(surface("alice","/?memoryId=memory1"));await screen.findByText("使用中文");
 expect(listPersonalMemories).toHaveBeenCalledWith(expect.objectContaining({id:"memory1"}),expect.any(AbortSignal));
});
it("启停和删除提交当前原生版本",async()=>{
 render(surface());const user=userEvent.setup();await screen.findByText(memory.title);
 expect(screen.getByText(memory.content)).toBeTruthy();
 expect(screen.queryByRole("button",{name:"停用"})).toBeNull();
 await user.click(screen.getByRole("button",{name:`更多 ${memory.title}`}));
 await user.click(screen.getByRole("menuitem",{name:"暂停使用"}));await waitFor(()=>expect(changePersonalMemoryState).toHaveBeenCalledWith(memory));
 await user.click(screen.getByRole("button",{name:`忘记 ${memory.title}`}));expect(removePersonalMemory).not.toHaveBeenCalled();
 await user.click(screen.getByRole("button",{name:"确认忘记"}));await waitFor(()=>expect(removePersonalMemory).toHaveBeenCalledWith(memory));
});
it("分页读取失败明确报错，不将上一页内容当作成功结果",async()=>{
 vi.mocked(listPersonalMemories).mockImplementation(async q=>{if(q.cursor)throw new Error("unavailable");return {items:[memory],nextCursor:cursor};});
 render(surface());const user=userEvent.setup();await screen.findByText(memory.title);await user.click(screen.getByRole("button",{name:"下一页"}));
 await screen.findByRole("alert");expect(screen.queryByText(memory.title)).toBeNull();
});
it("身份切换取消并丢弃原身份查询",async()=>{
 let aborted=false;vi.mocked(listPersonalMemories).mockImplementationOnce((_q,signal)=>new Promise((_resolve,reject)=>signal?.addEventListener("abort",()=>{aborted=true;reject(new Error("aborted"));}))).mockResolvedValue({items:[],nextCursor:""});
 const view=render(surface());view.rerender(surface("bob"));await waitFor(()=>expect(aborted).toBe(true));expect(screen.queryByText(memory.title)).toBeNull();
});

it("背景事实随 main 合入统一记忆入口，查询不排除 identity_goal",async()=>{
 const fact={...memory,id:"fact",category:"identity_goal" as const,title:"本人事实"};
 vi.mocked(listPersonalMemories).mockResolvedValue({items:[fact,memory],nextCursor:""});
 render(surface());await screen.findByText(fact.title);
 expect(screen.getByText(memory.title)).toBeTruthy();
 expect(listPersonalMemories).toHaveBeenCalledWith(expect.not.objectContaining({category:expect.any(String)}),expect.any(AbortSignal));
 expect(screen.getByRole("button",{name:`修改 ${fact.title}`})).toBeTruthy();
});
