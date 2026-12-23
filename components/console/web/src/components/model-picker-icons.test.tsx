// @vitest-environment jsdom
import { AgentRuntimeSelect } from "./agent-runtime-select";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ChatAvailableModels, ModelRef } from "../lib/types";
import { ChatModelPicker } from "./chat-model-picker";
import { ChatModelOptions } from "./chat-model-options";
import { NativeModelPicker, useNativeThinking } from "./native-model-picker";

afterEach(cleanup);
it.each([
  ["pi", "Pi", "Pi"],
  ["codex", "Codex CLI", "Codex"],
  ["claude", "Claude Code", "Claude"],
])("固定 %s 只显示名称，保留不可更换说明且不提供伪选择入口", (runtimeId, displayName, label) => {
  const onChange = vi.fn();
  render(<AgentRuntimeSelect variant="compact" runtimeId={runtimeId} runtimes={[{ runtimeId, displayName }]} frozen loading={false} failed={false} onChange={onChange} onRetry={vi.fn()} />);
  const runtime = screen.getByLabelText("已冻结运行时");
  expect(runtime.textContent).toBe(label);
  expect(runtime.title).toBe("会话创建后运行时不可更改");
  expect(runtime.querySelector(runtimeId === "pi" ? '[data-slot="runtime-icon"]' : '[data-slot="model-icon"]')).toBeTruthy();
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(onChange).not.toHaveBeenCalled();
});
const catalog: ChatAvailableModels = { models: [
  { modelRef: { gatewayId: "apigo", model: "writer" }, modelId: "anthropic/claude-sonnet-4-5", displayName: "写作模型" },
  { modelRef: { gatewayId: "apigo", model: "coder" }, modelId: "gpt-6-sol", displayName: "编码模型" },
  { modelRef: { gatewayId: "custom-gateway", model: "custom" }, modelId: "private-001", iconBrand: "qwen", displayName: "指定图标模型" },
  { modelRef: { gatewayId: "apigo", model: "gpt-4" }, displayName: "未声明原生模型" },
  { modelRef: { gatewayId: "apigo", model: "private" }, modelId: "private-model", displayName: "私有模型" },
] };
const brand = (element: Element) => element.querySelector('[data-slot="model-icon"]')?.getAttribute("data-brand");

function Picker({ native = false }: { native?: boolean }) {
  return <QueryClientProvider client={new QueryClient()}><ControlledPicker native={native} /></QueryClientProvider>;
}

function ControlledPicker({ native }: { native: boolean }) {
  const [model, setModel] = useState<ModelRef>(catalog.models[0].modelRef);
  const thinking = useNativeThinking({ workspaceId: "test", conversationId: "", enabled: false });
  const props = { catalog, model, onChange: setModel, loading: false, failed: false, onRetry: vi.fn() };
  return native ? <NativeModelPicker {...props} thinking={thinking} /> : <ChatModelPicker {...props} assistant={false} />;
}

describe("模型选择器品牌图标", () => {
  it("同一网关按原生模型 ID 展示图标，搜索别名和切换后图标同步", async () => {
    const user = userEvent.setup();
    render(<Picker />);
    const trigger = screen.getByRole("button", { name: "选择会话模型" });
    expect(brand(trigger)).toBe("claude");
    await user.click(trigger);
    expect(brand(screen.getByRole("radio", { name: /^编码模型/ }))).toBe("openai");
    expect(brand(screen.getByRole("radio", { name: /^私有模型/ }))).toBe("generic");
    expect(brand(screen.getByRole("radio", { name: /^未声明原生模型/ }))).toBe("generic");
    expect(brand(screen.getByRole("radio", { name: /^指定图标模型/ }))).toBe("qwen");
    expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "搜索模型" }));
    await user.keyboard("gpt-6");
    await user.click(screen.getByRole("radio", { name: /^编码模型/ }));
    expect(trigger.textContent).toContain("编码模型");
    expect(brand(trigger)).toBe("openai");
    expect(document.activeElement).toBe(trigger);
  });

  it("原生设置的触发器与单选候选共用品牌图标，未知模型仍可选择", async () => {
    const user = userEvent.setup();
    render(<Picker native />);
    const trigger = screen.getByRole("button", { name: "模型设置" });
    expect(brand(trigger)).toBe("claude");
    await user.click(trigger);
    const option = screen.getByRole("radio", { name: /^私有模型/ });
    expect(brand(option)).toBe("generic");
    await user.click(option);
    await user.keyboard("{Escape}");
    expect(trigger.textContent).toContain("私有模型");
    expect(brand(trigger)).toBe("generic");
  });

  it("模型平铺呈现，保留品牌关键词搜索和重新打开时的完整列表", async () => {
    const user = userEvent.setup();
    render(<Picker />);
    const trigger = screen.getByRole("button", { name: "选择会话模型" });
    await user.click(trigger);
    expect(screen.queryByRole("combobox", { name: "模型品牌" })).toBeNull();
    expect(screen.queryByText("OpenAI")).toBeNull();
    expect(screen.getAllByRole("radio").map(item => item.textContent)).toEqual(catalog.models.map(item => item.displayName));
    expect(screen.getAllByRole("radio").map(item => item.getAttribute("data-state"))).toEqual(["checked", "unchecked", "unchecked", "unchecked", "unchecked"]);
    await user.keyboard("qwen");
    expect(screen.getByRole("radio", { name: "指定图标模型" })).toBeTruthy();
    expect(screen.queryByRole("radio", { name: "编码模型" })).toBeNull();
    await user.keyboard("{Escape}");
    expect(document.activeElement).toBe(trigger);
    await user.click(trigger);
    expect(screen.getByRole("textbox", { name: "搜索模型" })).toHaveProperty("value", "");
    expect(screen.getAllByRole("radio")).toHaveLength(catalog.models.length);
  });

  it("同名模型保留身份以便区分，并提交完整模型引用", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const models = [catalog.models[0], { ...catalog.models[0], modelRef: { gatewayId: "backup", model: "writer-2" } }];
    render(<ChatModelOptions models={models} model={models[0].modelRef} onChange={onChange} />);
    expect(screen.getByRole("radio", { name: "写作模型 · apigo · writer" }).getAttribute("aria-checked")).toBe("true");
    await user.click(screen.getByRole("radio", { name: "写作模型 · backup · writer-2" }));
    expect(onChange).toHaveBeenCalledExactlyOnceWith(models[1].modelRef);
  });

  it("搜索无结果时保留输入，清空后可用键盘选择", async () => {
    const user = userEvent.setup();
    render(<Picker />);
    const trigger = screen.getByRole("button", { name: "选择会话模型" });
    await user.click(trigger);
    await user.keyboard("no-such-model");
    expect(screen.getByRole("status").textContent).toBe("没有可用的匹配模型");
    expect(screen.queryByRole("radio")).toBeNull();
    await user.clear(screen.getByRole("textbox", { name: "搜索模型" }));
    screen.getByRole("radio", { name: "写作模型" }).focus();
    await user.keyboard("{ArrowDown>}");
    await waitFor(() => expect(trigger.textContent).toContain("编码模型"));
    await user.keyboard("{/ArrowDown}");
    expect(document.activeElement).toBe(trigger);
  });

  it("只读模型列表不能搜索或切换", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<ChatModelOptions models={catalog.models} model={catalog.models[0].modelRef} disabled onChange={onChange} />);
    expect(screen.getByRole("textbox", { name: "搜索模型" })).toHaveProperty("disabled", true);
    for (const option of screen.getAllByRole("radio")) expect(option).toHaveProperty("disabled", true);
    await user.click(screen.getByRole("radio", { name: "编码模型" }));
    expect(onChange).not.toHaveBeenCalled();
  });

  it("固定助手有模型时显示图标，加载或未配置时保持现有提示", () => {
    const props = { catalog, model: catalog.models[0].modelRef, assistant: true, loading: false, failed: false, onChange: vi.fn(), onRetry: vi.fn() };
    const { container, rerender } = render(<ChatModelPicker {...props} />);
    expect(brand(container)).toBe("claude");
    rerender(<ChatModelPicker {...props} loading />);
    expect(brand(container)).toBeUndefined();
    rerender(<ChatModelPicker {...props} catalog={{ models: [] }} />);
    expect(brand(container)).toBeUndefined();
  });
});
