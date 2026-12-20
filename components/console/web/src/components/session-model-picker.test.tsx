// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SessionTimeline } from "./session-timeline";
import type { StageSnapshot, TaskEvent, TaskSnapshot } from "../lib/types";
vi.mock("../lib/http-api", async importOriginal => ({ ...await importOriginal<object>(),controlTaskQueue:vi.fn(),readTaskComposer:vi.fn(),sendTaskComposer:vi.fn(),listCapabilities:async()=>[],listMarketplaceAssets:async()=>[],getChatActionModeSettings:async()=>({requestedMode:"smart_approval",workspaceMaximum:{mode:"automatic",revision:1},userDefault:{mode:"smart_approval",revision:1}}),listChatModels: vi.fn().mockResolvedValue({ models: [
 {modelRef:{gatewayId:"g",model:"coding"},modelId:"native-a",displayName:"编码模型"},
 {modelRef:{gatewayId:"g",model:"review"},modelId:"native-b",displayName:"审核模型"},
 {modelRef:{gatewayId:"other",model:"review"},modelId:"native-b",displayName:"其他网关"},
 {modelRef:{gatewayId:"g",model:"missing"},modelId:"native-missing",displayName:"CLI 不支持"},
] }) }));
afterEach(cleanup);
describe("WorkNode 模型控制",()=>{
 it("固定 CLI，仅列出同网关与 CLI 兼容模型，失败保留所选模型和草稿",async()=>{
  const stage={id:"code",title:"实现",status:"running",attempt:1,agent:{runtime:{id:"codex"}}} as StageSnapshot;
  const model={gatewayId:"g",profile:"coding",modelId:"native-a"} as TaskSnapshot["model"];
  const events:TaskEvent[]=[{seq:1,type:"session.started",taskId:"task",workNodeId:"code",attempt:1,sessionId:"s1",at:"2026-09-27T00:00:00Z",data:{modelSwitchSupported:true,modelOptions:["native-a","native-b"]}},{seq:2,type:"session.context.updated",taskId:"task",workNodeId:"code",attempt:1,sessionId:"s1",at:"2026-09-27T00:00:00Z",data:{used:50000,size:200000}}];
  const onSend=vi.fn().mockRejectedValue(new Error("模型不可用"));
  render(<QueryClientProvider client={new QueryClient()}><SessionTimeline workspaceId="w" taskModel={model} stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={onSend}/></QueryClientProvider>);
  expect(screen.queryByRole("combobox",{name:"选择 Agent 运行时"})).toBeNull();
  expect(screen.getByRole("button",{name:"上下文使用详情"}).textContent).toContain("25%");
  const picker=await screen.findByRole("button",{name:"模型设置"});
  expect(picker.textContent).toContain("Codex");
  await vi.waitFor(()=>expect((picker as HTMLButtonElement).disabled).toBe(false));
  await userEvent.click(picker);
  expect(screen.getByLabelText("已冻结运行时").textContent).toContain("会话开始后不可更换");
  expect(screen.getByRole("button",{name:"Codex"})).toHaveProperty("disabled",true);
  await userEvent.click(await screen.findByRole("radio",{name:/^审核模型/}));
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByText("其他网关")).toBeNull();
  expect(screen.queryByText("CLI 不支持")).toBeNull();
  const input=screen.getByRole("textbox",{name:"发送 Agent Session 消息"}) as HTMLTextAreaElement;
  fireEvent.change(input,{target:{value:"补齐测试"}});
  fireEvent.click(screen.getByRole("button",{name:"加入队列"}));
  await vi.waitFor(()=>expect(onSend).toHaveBeenCalledWith("补齐测试",false,{modelRef:{gatewayId:"g",model:"review"},sessionId:"s1"}));
  expect(input.value).toBe("补齐测试");
  expect(picker.textContent).toContain("审核模型");
 });
 it("已完成 WorkNode 续聊显示并授权当前会话模型，不切回 Task 初始模型",async()=>{
  const stage={id:"code",title:"实现",status:"completed",attempt:1,agent:{runtime:{id:"codex"}}} as StageSnapshot;
  const model={gatewayId:"g",profile:"coding",modelId:"native-a"} as TaskSnapshot["model"];
  const events:TaskEvent[]=[{seq:1,type:"session.started",taskId:"task",workNodeId:"code",sessionId:"s1",at:"2026-09-27T00:00:00Z",data:{modelSwitchSupported:true,modelOptions:["native-a","native-b"]}},{seq:2,type:"session.turn.started",taskId:"task",workNodeId:"code",sessionId:"s1",at:"2026-09-27T00:00:00Z",data:{model:{gatewayId:"g",profile:"review",modelId:"native-b"}}}];
  const onSend=vi.fn().mockResolvedValue(undefined);
  render(<QueryClientProvider client={new QueryClient()}><SessionTimeline workspaceId="w" taskModel={model} stage={stage} activeStages={[]} events={events} connected followsActiveStage sending={false} onSelectStage={vi.fn()} onFollowActive={vi.fn()} onLoadEventContent={vi.fn()} onSend={onSend} onResume={vi.fn()}/></QueryClientProvider>);
  expect(screen.queryByRole("combobox",{name:"选择会话模型"})).toBeNull();
  const picker = await screen.findByRole("button",{name:"模型设置"});
  await vi.waitFor(()=>expect(picker.textContent).toContain("审核模型"));
  await userEvent.click(picker);
  expect(await screen.findByRole("radio",{name:/^编码模型/})).toHaveProperty("disabled",true);
  await userEvent.keyboard("{Escape}");
  fireEvent.change(screen.getByRole("textbox",{name:"发送 Agent Session 消息"}),{target:{value:"继续解释"}});
  fireEvent.click(screen.getByRole("button",{name:"发送消息"}));
  await vi.waitFor(()=>expect(onSend).toHaveBeenCalledWith("继续解释",false,{sessionId:"s1",modelRef:{gatewayId:"g",model:"review"}}));

 });

});
