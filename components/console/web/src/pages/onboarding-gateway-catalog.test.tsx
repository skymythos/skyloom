// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { gatewayModelSeries, OnboardingGatewayCatalog, type OnboardingCatalogItem } from "./onboarding-gateway-catalog";

afterEach(cleanup);

const initial: OnboardingCatalogItem[] = [
  { modelId: "deepseek-chat", selected: false, protocols: ["openai-chat-completions"] },
  { modelId: "deepseek-reasoner", selected: true, protocols: ["openai-chat-completions"] },
  { modelId: "openai/gpt-5", selected: false, protocols: ["openai-responses"] },
  { modelId: "anthropic/claude-sonnet", selected: false, protocols: ["anthropic-messages"] },
  { modelId: "team-custom", selected: false, protocols: [] },
];
function Catalog() {
  const [items, setItems] = useState(initial);
  const [search, setSearch] = useState("");
  const [open, setOpen] = useState<string | null>(null);
  return <OnboardingGatewayCatalog items={items} search={search} onSearch={setSearch} disabled={false} loading={false} discovered openModel={open} onOpenModel={setOpen}
    onToggle={id => setItems(current => current.map(item => item.modelId === id ? { ...item, selected: !item.selected } : item))}
    renderFields={id => <p>{id} 配置字段</p>} manual={<input aria-label="手动模型 ID" />} />;
}

describe("初始化模型目录", () => {
  it.each([
    { loading: false, discovered: false, message: "填写 API Key 并点击“读取模型”，或手动添加模型。" },
    { loading: true, discovered: false, message: "正在查询可用模型…" },
    { loading: false, discovered: true, message: "未查询到可用模型，请手动添加模型信息。" },
  ])("空目录状态 loading=$loading discovered=$discovered 给出对应下一步", ({ loading, discovered, message }) => {
    render(<OnboardingGatewayCatalog items={[]} search="" onSearch={() => {}} disabled={false} loading={loading} discovered={discovered} openModel={null} onOpenModel={() => {}} onToggle={() => {}} renderFields={() => null} manual={null} />);
    expect(screen.getByRole("status").textContent).toBe(message);
    expect(screen.queryByRole("region")).toBeNull();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.getByRole("button", { name: /手动添加模型/ })).toBeTruthy();
  });

  it.each([
    ["deepseek-chat", "DeepSeek"], ["openai/gpt-5", "GPT"],
    ["anthropic/claude-sonnet", "Claude"], ["team-custom", "other"],
  ])("按真实模型 ID 将 %s 归入 %s", (id, series) => {
    expect(gatewayModelSeries(id)).toBe(series);
  });

  it("分组展示且已选模型在组内优先，勾选后按需展开配置", async () => {
    const user = userEvent.setup();
    render(<Catalog />);
    for (const series of ["DeepSeek", "GPT", "Claude", "其他"]) expect(screen.getByRole("button", { name: new RegExp(series) })).toBeTruthy();
    const region = screen.getByRole("region");
    const boxes = within(region).getAllByRole("checkbox");
    expect(boxes[1].getAttribute("aria-label")).toContain("deepseek-reasoner");
    await user.click(screen.getByRole("checkbox", { name: "选择候选模型 deepseek-chat" }));
    expect(screen.queryByText("deepseek-chat 配置字段")).toBeNull();
    await user.click(screen.getByRole("button", { name: "编辑模型 deepseek-chat" }));
    expect(screen.getByText("deepseek-chat 配置字段")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "编辑模型 deepseek-chat" }));
    expect(screen.queryByText("deepseek-chat 配置字段")).toBeNull();
  });

  it("完整展示超过旧目录分页上限的模型，缺少协议时就地提示", () => {
    const items: OnboardingCatalogItem[] = Array.from({ length: 24 }, (_, index) => ({ modelId: `deepseek-test-${index}`, selected: index === 0, protocols: [] }));
    render(<OnboardingGatewayCatalog items={items} search="" onSearch={() => {}} disabled={false} loading={false} discovered openModel={null} onOpenModel={() => {}} onToggle={() => {}} renderFields={() => null} manual={null} />);
    expect(within(screen.getByRole("region")).getAllByRole("checkbox")).toHaveLength(24);
    expect(screen.getByRole("checkbox", { name: "选择候选模型 deepseek-test-0" }).parentElement?.textContent).toContain("协议");
  });

  it("键盘折叠后仍可跨系列搜索，清空搜索保留勾选和折叠状态", async () => {
    const user = userEvent.setup();
    render(<Catalog />);
    const group = screen.getByRole("button", { name: /DeepSeek/ });
    group.focus();
    await user.keyboard("{Enter}");
    expect(screen.queryByRole("checkbox", { name: "选择候选模型 deepseek-chat" })).toBeNull();
    const search = screen.getByRole("textbox");
    await user.type(search, "deepseek");
    expect(screen.getByRole("checkbox", { name: "选择候选模型 deepseek-reasoner" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.queryByRole("checkbox", { name: /gpt-5/ })).toBeNull();
    await user.clear(search);
    expect(screen.queryByRole("checkbox", { name: "选择候选模型 deepseek-reasoner" })).toBeNull();
    await user.click(group);
    expect(screen.getByRole("checkbox", { name: "选择候选模型 deepseek-reasoner" }).getAttribute("aria-checked")).toBe("true");
    await user.type(search, "no-such-model");
    expect(within(screen.getByRole("region")).getByRole("status")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: /手动添加模型/ }));
    expect(screen.getByRole("textbox", { name: "手动模型 ID" })).toBeTruthy();
  });
});
