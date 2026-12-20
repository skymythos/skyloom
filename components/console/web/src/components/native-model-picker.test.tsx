// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { NativeModelPicker, ThinkingDepth, useNativeThinking } from "./native-model-picker";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ThinkingSelection } from "../lib/composer-types";
afterEach(cleanup);
const configuration={configId:"pi_effort",name:"Thinking level",defaultValue:"medium",currentValue:"high",options:[{value:"off",name:"Off"},{value:"minimal",name:"Minimal"},{value:"medium",name:"Medium"},{value:"high",name:"High"}]};
function Settings(){const [value,onChange]=useState<ThinkingSelection>({configId:"pi_effort",value:"medium",default:true});return <><ThinkingDepth configuration={configuration} value={value} onChange={onChange}/><output data-testid="value">{JSON.stringify(value)}</output></>;}
function FixedLocalModel({disabled=false}:{disabled?:boolean}){
 const [open,setOpen]=useState(false);
 const [selected,onChange]=useState<ThinkingSelection>({configId:"pi_effort",value:"medium",default:true});
 const thinking={open,setOpen,selected,onChange,query:{data:{thinking:configuration},isError:false,isFetching:false}} as ReturnType<typeof useNativeThinking>;
 return <NativeModelPicker disabled={disabled} readOnly label="CLI 默认模型" loading={false} failed={false} onChange={vi.fn()} onRetry={vi.fn()} thinking={thinking}/>;
}
describe("CLI 原生思考深度合同",()=>{
 it("运行配置冻结时关闭已打开的模型和思考面板，解除后不自行重开",async()=>{
  const user=userEvent.setup();const {rerender}=render(<FixedLocalModel/>);
  await user.click(screen.getByRole("button",{name:"模型设置"}));expect(screen.getByRole("slider",{name:"思考深度"})).toBeTruthy();
  rerender(<FixedLocalModel disabled/>);expect(screen.queryByRole("slider")).toBeNull();expect(screen.getByRole("button",{name:"模型设置"})).toHaveProperty("disabled",true);
  rerender(<FixedLocalModel/>);expect(screen.queryByRole("slider")).toBeNull();
 });
 it("滑块即时更新 CLI 档位，关闭思考和恢复默认互相独立",async()=>{const user=userEvent.setup();render(<Settings/>);const slider=screen.getByRole("slider",{name:"思考深度"});slider.focus();await user.keyboard("{Home}");expect(screen.getByTestId("value").textContent).toBe(JSON.stringify({configId:"pi_effort",value:"off"}));await user.click(screen.getByRole("button",{name:"恢复默认思考深度"}));expect(screen.getByTestId("value").textContent).toBe(JSON.stringify({configId:"pi_effort",value:"medium",default:true}));expect(screen.queryByRole("button",{name:"完成"})).toBeNull();});
 it("单档能力没有伪造滑块或其他等级",()=>{render(<ThinkingDepth configuration={{...configuration,options:[{value:"medium",name:"Native only"}]}} onChange={vi.fn()}/>);expect(screen.queryByRole("slider")).toBeNull();expect(screen.getByText("Thinking level · Native only")).toBeTruthy();expect(screen.queryByText("Extra high")).toBeNull();});
 it("本机固定模型保留即时思考设置，没有空的模型搜索列表",async()=>{
  const user=userEvent.setup();render(<FixedLocalModel/>);
  await user.click(screen.getByRole("button",{name:"模型设置"}));
  expect(screen.queryByRole("textbox")).toBeNull();expect(screen.queryByRole("radiogroup")).toBeNull();
  screen.getByRole("slider",{name:"思考深度"}).focus();await user.keyboard("{End}");
  expect(screen.getByRole("button",{name:"模型设置"}).textContent).toContain("High");
  await user.keyboard("{Escape}");expect(screen.queryByRole("slider")).toBeNull();
 });
});

it("保留同模型已保存 effort；不同模型隔离，并在新能力返回后重验", async()=>{
 const user=userEvent.setup(),reader=vi.fn(async()=>({workModes:[],currentWorkMode:"default",thinking:{...configuration,options:[configuration.options[2]]}}));
 function Harness(){const [model,setModel]=useState("a");const thinking=useNativeThinking({workspaceId:"w",conversationId:"c",runtimeId:"pi",model:{gatewayId:"g",model},enabled:true,previous:model==="a"?{configId:"pi_effort",value:"high"}:undefined,reader});return <><output data-testid="selected">{thinking.selected?.value??"unknown"}</output><button onClick={()=>thinking.onChange({configId:"pi_effort",value:"off"})}>选关闭</button><button onClick={()=>setModel(model==="a"?"b":"a")}>切模型</button><button onClick={()=>thinking.setOpen(true)}>读能力</button></>;}
 const client=new QueryClient({defaultOptions:{queries:{retry:false}}});render(<QueryClientProvider client={client}><Harness/></QueryClientProvider>);
 expect(screen.getByTestId("selected").textContent).toBe("high");expect(reader).not.toHaveBeenCalled();
 await user.click(screen.getByRole("button",{name:"选关闭"}));await user.click(screen.getByRole("button",{name:"切模型"}));expect(screen.getByTestId("selected").textContent).toBe("unknown");
 await user.click(screen.getByRole("button",{name:"切模型"}));expect(screen.getByTestId("selected").textContent).toBe("off");
 await user.click(screen.getByRole("button",{name:"读能力"}));await waitFor(()=>expect(screen.getByTestId("selected").textContent).toBe("medium"));client.clear();
});


it("能力明确不支持 thinking 后移除历史 effort，加载前仍保留", async () => {
 const user = userEvent.setup();
 const reader = vi.fn(async () => ({ workModes: [], currentWorkMode: "default" }));
 function Harness() {
  const thinking = useNativeThinking({ workspaceId: "w", conversationId: "no-thinking", runtimeId: "pi", model: { gatewayId: "g", model: "a" }, enabled: true, previous: { configId: "pi_effort", value: "high" }, reader });
  return <><output data-testid="effort">{thinking.selected?.value ?? "none"}</output><button onClick={() => thinking.setOpen(true)}>加载能力</button></>;
 }
 const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 render(<QueryClientProvider client={client}><Harness /></QueryClientProvider>);
 expect(screen.getByTestId("effort").textContent).toBe("high");
 await user.click(screen.getByRole("button", { name: "加载能力" }));
 await waitFor(() => expect(screen.getByTestId("effort").textContent).toBe("none"));
 client.clear();
});

it("统一弹层支持切换执行引擎且不关闭面板，展示状态点、默认标记及冻结锁定", async () => {
 const user = userEvent.setup();
 const onRuntimeChange = vi.fn();
 const onModelChange = vi.fn();
 const onRuntimeRetry = vi.fn();
 const catalog = {
  defaultModelRef: { gatewayId: "g", model: "claude-sonnet" },
  models: [
   { modelRef: { gatewayId: "g", model: "claude-sonnet" }, modelId: "claude-sonnet-4-5", displayName: "claude-sonnet-4-5" },
   { modelRef: { gatewayId: "g", model: "claude-opus" }, modelId: "claude-opus-4-6", displayName: "claude-opus-4-6" },
  ],
 };
 function Harness({ frozen = false, failed = false }: { frozen?: boolean; failed?: boolean }) {
  const [runtimeId, setRuntimeId] = useState("claude");
  const [open, setOpen] = useState(false);
  const [selected, onChange] = useState<ThinkingSelection>({ configId: "pi_effort", value: "high" });
  const thinking = { open, setOpen, selected, onChange, refreshesCatalog: false, query: { data: { thinking: configuration }, isError: false, isFetching: false, refetch: vi.fn() } } as unknown as ReturnType<typeof useNativeThinking>;
  return <NativeModelPicker
   catalog={catalog}
   model={catalog.models[0].modelRef}
   loading={false}
   failed={false}
   thinking={thinking}
   runtime={{
    runtimes: [{ runtimeId: "claude", displayName: "Claude Code" }, { runtimeId: "codex", displayName: "Codex CLI" }, { runtimeId: "gemini", displayName: "Gemini CLI" }],
    runtimeId,
    frozen,
    failed,
    availability: { claude: true, codex: true, gemini: false },
    onChange: (next) => { setRuntimeId(next); onRuntimeChange(next); },
    onRetry: onRuntimeRetry,
   }}
   onChange={onModelChange}
   onRetry={vi.fn()}
  />;
 }
 const { rerender } = render(<Harness />);
 const trigger = screen.getByRole("button", { name: "模型设置" });
 expect(trigger.textContent).toContain("Claude");
 expect(trigger.textContent).toContain("claude-sonnet-4-5");
 await user.click(trigger);

 expect(screen.getByText("执行引擎 (CLI)")).toBeTruthy();
 expect(screen.getByText("Claude 模型")).toBeTruthy();
 expect(screen.getByText("默认")).toBeTruthy();
 const claudeBtn = screen.getByRole("button", { name: "Claude" });
 const codexBtn = screen.getByRole("button", { name: "Codex" });
 const geminiBtn = screen.getByRole("button", { name: "Gemini" });
 expect(claudeBtn.getAttribute("aria-pressed")).toBe("true");
 expect(geminiBtn.querySelector('[data-slot="runtime-status-dot"]')?.getAttribute("data-available")).toBe("false");

 await user.click(codexBtn);
 expect(onRuntimeChange).toHaveBeenCalledExactlyOnceWith("codex");
 expect(screen.getByText("Codex 模型")).toBeTruthy();
 expect(screen.getByRole("button", { name: "Codex" }).getAttribute("aria-pressed")).toBe("true");

 rerender(<Harness frozen />);
 expect(screen.getByLabelText("已冻结运行时").textContent).toContain("会话开始后不可更换");
 expect(screen.getByRole("button", { name: "Claude" })).toHaveProperty("disabled", true);
 expect(screen.getByRole("button", { name: "Gemini" })).toHaveProperty("disabled", true);
 await user.click(screen.getByRole("button", { name: "Claude" }));
 expect(onRuntimeChange).toHaveBeenCalledTimes(1);

 rerender(<Harness failed />);
 await user.click(screen.getByRole("button", { name: "运行时读取失败，重试" }));
 expect(onRuntimeRetry).toHaveBeenCalledTimes(1);
});

it("只读且兼容模型目录为空时不标为不可用，并干净展示当前模型", async () => {
 const user = userEvent.setup();
 function Harness() {
  const [open, setOpen] = useState(false);
  const thinking = {
   open,
   setOpen,
   selected: undefined,
   onChange: vi.fn(),
   refreshesCatalog: false,
   query: { data: { workModes: [{ id: "default", name: "默认模式" }] }, isError: false, isFetching: false, refetch: vi.fn() },
  } as unknown as ReturnType<typeof useNativeThinking>;
  return <NativeModelPicker
   catalog={{ models: [] }}
   model={{ gatewayId: "managed-maas", model: "gpt-6.1-terra" }}
   readOnly
   label="gpt-6.1-terra"
   loading={false}
   failed={false}
   thinking={thinking}
   runtime={{ runtimes: [{ runtimeId: "pi", displayName: "Pi" }], runtimeId: "pi", frozen: true }}
   onChange={vi.fn()}
   onRetry={vi.fn()}
  />;
 }
 render(<Harness />);
 const trigger = screen.getByRole("button", { name: "模型设置" });
 expect(trigger.textContent).toContain("Pi");
 expect(trigger.textContent).toContain("gpt-6.1-terra");
 expect(trigger.textContent).not.toContain("不可用");
 await user.click(trigger);
 expect(screen.getAllByText("gpt-6.1-terra")).toHaveLength(2);
 expect(screen.queryByText("没有可用的匹配模型")).toBeNull();
});
