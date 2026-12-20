// @vitest-environment jsdom
import { cleanup, render, screen, fireEvent } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { HTTPClientError } from "../lib/http-error";
import { TaskChatComposer, type TaskChatComposerProps } from "./task-chat-composer";
const api=vi.hoisted(()=>({read:vi.fn(),send:vi.fn(),control:vi.fn()}));
vi.mock("../lib/http-api",async importOriginal=>({...await importOriginal<object>(),readTaskComposer:api.read,sendTaskComposer:api.send,controlTaskQueue:api.control,listChatModels:async()=>({models:[{displayName:"Native GPT",modelId:"native",modelRef:{gatewayId:"g",model:"coding"}}]}),listCapabilities:async()=>[],listMarketplaceAssets:async()=>[],getChatActionModeSettings:async()=>({requestedMode:"smart_approval",workspaceMaximum:{mode:"automatic",revision:1},userDefault:{mode:"smart_approval",revision:1}})}));
const props:TaskChatComposerProps={workspaceId:"ws",taskId:"task",workNodeId:"code",sessionId:"s1",attempt:1,runtimeId:"codex",currentModel:{gatewayId:"g",gatewayRevision:1,profile:"coding",providerId:"openai",modelId:"native"},offeredModels:["native"],modelSwitchSupported:true,canSend:true,running:true,sending:false,placeholder:"继续输入",onSend:async()=>{}};
function mount(overrides:Partial<TaskChatComposerProps>={}){const client=new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});const view=render(<QueryClientProvider client={client}><TaskChatComposer {...props} {...overrides}/></QueryClientProvider>);return {...view,client};}
beforeEach(()=>{vi.clearAllMocks();api.read.mockImplementation(async input=>input.kind==="queue"?{sessionId:input.sessionId,revision:1,paused:false,items:[]}:{workModes:[{id:"default",name:"默认模式"}],thinking:{configId:"native_effort",name:"Reasoning effort",defaultValue:"medium",currentValue:"medium",options:[{value:"low",name:"Low"},{value:"medium",name:"Medium"},{value:"high",name:"High"}]}});api.send.mockResolvedValue({sessionId:"s1",revision:2,paused:false,items:[]});});
afterEach(cleanup);
it("旧 Runtime 的空队列 items 为 null 时仍可展示输入框并暂停",async()=>{
 const read=api.read.getMockImplementation()!;
 let paused=false;
 api.read.mockImplementation(async input=>input.kind==="queue"?{sessionId:input.sessionId,revision:paused?2:1,paused,items:null}:read(input));
 api.control.mockImplementation(async()=>{paused=true;return {sessionId:"s1",revision:2,paused:true,items:null};});
 mount();
 await userEvent.click(await screen.findByRole("button",{name:"停止"}));
 await vi.waitFor(()=>expect(api.control).toHaveBeenCalledTimes(1));
 expect(await screen.findByRole("button",{name:"继续队列"})).toBeTruthy();
 expect(screen.getByRole("textbox",{name:"发送 Agent Session 消息"})).toBeTruthy();
});
it("模型与原生思考深度立即生效；发送等待时新草稿仍可输入",async()=>{
 const user=userEvent.setup();let release!:(v:unknown)=>void;api.send.mockImplementation(()=>new Promise(resolve=>{release=resolve}));mount();
 const picker=screen.getByRole("button",{name:"模型设置"});
 expect(picker.textContent).toContain("Codex");
 await user.click(picker);
 expect(screen.getByLabelText("已冻结运行时").textContent).toContain("会话开始后不可更换");
 expect(screen.getByRole("button",{name:"Codex"})).toHaveProperty("disabled",true);
 const slider=await screen.findByRole("slider",{name:"思考深度"});slider.focus();await user.keyboard("{End}");
 expect(screen.queryByRole("button",{name:"完成"})).toBeNull();await user.keyboard("{Escape}");
 const input=screen.getByRole("textbox",{name:"发送 Agent Session 消息"});fireEvent.change(input,{target:{value:"第一条"}});fireEvent.keyDown(input,{key:"Enter",code:"Enter"});
 await vi.waitFor(()=>expect(api.send).toHaveBeenCalled());
 expect(api.send.mock.calls[0][0]).toMatchObject({sessionId:"s1",message:"第一条",composer:{thinking:{configId:"native_effort",value:"high"}},modelRef:{gatewayId:"g",model:"coding"}});
 fireEvent.change(input,{target:{value:"仍可补充"}});release({sessionId:"s1",revision:2,paused:false,items:[]});await vi.waitFor(()=>expect((input as HTMLTextAreaElement).value).toBe("仍可补充"));
});
it("晚到的失败只能恢复原会话草稿，不能覆盖新的 Node 草稿",async()=>{
 let reject!:(v:unknown)=>void;api.send.mockImplementation(()=>new Promise((_resolve,no)=>{reject=no}));const view=mount();const input=screen.getByRole("textbox",{name:"发送 Agent Session 消息"});fireEvent.change(input,{target:{value:"原草稿"}});fireEvent.keyDown(input,{key:"Enter"});await vi.waitFor(()=>expect(api.send).toHaveBeenCalled());
 view.rerender(<QueryClientProvider client={view.client}><TaskChatComposer {...props} workNodeId="review" sessionId="s2"/></QueryClientProvider>);fireEvent.change(input,{target:{value:"新 Node 草稿"}});reject(new Error("late"));await vi.waitFor(()=>expect((input as HTMLTextAreaElement).value).toBe("新 Node 草稿"));expect(screen.queryByRole("alert")).toBeNull();
});
it("中文组词与 Shift+Enter 不提交，停止只暂停当前会话队列",async()=>{
 api.control.mockResolvedValue({sessionId:"s1",revision:2,paused:true,items:[]});mount();const input=screen.getByRole("textbox",{name:"发送 Agent Session 消息"});fireEvent.change(input,{target:{value:"中文"}});fireEvent.keyDown(input,{key:"Enter",keyCode:229});fireEvent.keyDown(input,{key:"Enter",shiftKey:true});expect(api.send).not.toHaveBeenCalled();await userEvent.click(await screen.findByRole("button",{name:"停止"}));await vi.waitFor(()=>expect(api.control.mock.calls[0]?.[0]).toMatchObject({action:"pause",expectedSessionId:"s1",expectedCurrentSessionId:"s1",expectedAttempt:1}));
});

it("独立 Composer 通过 assistant-ui 表单发送，失败后只恢复原作用域草稿",async()=>{
 api.send.mockRejectedValueOnce(new Error("offline"));
 const view=mount();
 const input=screen.getByRole("textbox",{name:"发送 Agent Session 消息"}) as HTMLTextAreaElement;
 const form=input.closest("form")!;
 fireEvent.change(input,{target:{value:"请检查失败路径"}});
 form.requestSubmit();
 await vi.waitFor(()=>expect(api.send).toHaveBeenCalledTimes(1));
 expect(api.send.mock.calls[0][0]).toMatchObject({message:"请检查失败路径",expectedAttempt:1,expectedExecutionGeneration:1,expectedRuntimeGeneration:1});
 await vi.waitFor(()=>expect(input.value).toBe("请检查失败路径"));
 view.rerender(<QueryClientProvider client={view.client}><TaskChatComposer {...props} runtimeGeneration={2}/></QueryClientProvider>);
 const newInput=screen.getByRole("textbox",{name:"发送 Agent Session 消息"}) as HTMLTextAreaElement;
 expect(newInput.value).toBe("");
 fireEvent.change(newInput,{target:{value:"新 Runtime 草稿"}});
 expect(newInput.value).toBe("新 Runtime 草稿");
});

it("E2B 运行时不支持 session/composer 时静默降级展示当前只读模型且不误报红字",async()=>{
 const user=userEvent.setup();
 api.read.mockImplementation(async()=> {
  throw new HTTPClientError(409,"session.continuation_unavailable","The current runtime or session does not support native composer configuration or queue management.");
 });
 mount({
  runtimeId:"pi",
  runtimeName:"Pi",
  currentModel:{gatewayId:"managed-maas",gatewayRevision:5,profile:"gpt-6.1-terra",providerId:"openai",modelId:"gpt-6.1-terra"},
  offeredModels:[],
  modelSwitchSupported:false,
  running:false,
  canSend:true,
 });
 const picker=await screen.findByRole("button",{name:"模型设置"});
 await vi.waitFor(()=>expect((picker as HTMLButtonElement).disabled).toBe(false));
 expect(picker.textContent).toContain("Pi");
 expect(picker.textContent).toContain("gpt-6.1-terra");
 expect(picker.textContent).not.toContain("不可用");
 await user.click(picker);
 expect(await screen.findByText("当前 CLI 未提供可调思考档位")).toBeTruthy();
 expect(screen.queryByRole("alert")).toBeNull();
 expect(screen.getAllByText("gpt-6.1-terra")).toHaveLength(2);
 expect(screen.queryByText("没有可用的匹配模型")).toBeNull();
 expect(screen.getByRole("button",{name:"Pi"})).toHaveProperty("disabled",true);
});

it("session/composer 返回真实故障时仍保留配置读取失败提示",async()=>{
 const user=userEvent.setup();
 api.read.mockImplementation(async()=> {
  throw new HTTPClientError(503,"session.unavailable","temporarily unavailable");
 });
 mount({
  runtimeId:"pi",
  runtimeName:"Pi",
  currentModel:{gatewayId:"managed-maas",gatewayRevision:5,profile:"gpt-6.1-terra",providerId:"openai",modelId:"gpt-6.1-terra"},
  offeredModels:[],
  modelSwitchSupported:false,
  running:false,
  canSend:true,
 });
 const picker=await screen.findByRole("button",{name:"模型设置"});
 await vi.waitFor(()=>expect((picker as HTMLButtonElement).disabled).toBe(false));
 await user.click(picker);
 await vi.waitFor(()=>expect(screen.getAllByRole("alert").some(el=>el.textContent?.includes("配置读取失败"))).toBe(true));
});
