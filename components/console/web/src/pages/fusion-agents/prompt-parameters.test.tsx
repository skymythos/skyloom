// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { bindStep, flowInputs } from "../../lib/fusion-agents/flow-rules";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { FusionAgentsRoutes } from "./routes";

beforeAll(() => Promise.all([import("./flow-editor-page"), import("./flow-run-page")]), 30_000);

vi.mock("../../lib/http-api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/http-api")>(),
  listGitConnectors: vi.fn(async () => []),
  getUserGitCredentials: vi.fn(async () => []),
}));

afterEach(cleanup);
function setup(api: MockFusionAgentsApi, id = "weekly") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/w1/agents/flows/${id}`]}><Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes></MemoryRouter></QueryClientProvider>);
}

it("derives a read-only deduplicated parameter list from Prompt without insertion controls", async () => {
  const api = new MockFusionAgentsApi();
  const original = await api.getFlow("weekly");
  const save = vi.spyOn(api, "saveFlow");
  setup(api);
  const prompt = await screen.findByLabelText("Prompt") as HTMLTextAreaElement;
  const agentPicker = screen.getByRole("button", { name: "更换 Agent" });
  expect(agentPicker.compareDocumentPosition(prompt) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(screen.queryByText("无需参数")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "展开编辑" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt" }), { target: { value: "汇总 {{topic}} 的 {{limit}} 条资料，主题 {{ topic }}" } });
  await userEvent.click(screen.getByRole("button", { name: "关闭编辑 Prompt" }));
  expect(screen.getByLabelText("Prompt")).toBe(prompt);
  const parameters = within(screen.getByRole("list", { name: "参数" }));
  expect(parameters.getAllByRole("listitem").map((item) => item.textContent)).toEqual(["topic", "limit"]);
  expect(parameters.queryByRole("textbox")).toBeNull();
  expect(parameters.queryByRole("button")).toBeNull();
  expect(screen.queryByRole("button", { name: "添加参数" })).toBeNull();
  expect(screen.queryByRole("checkbox", { name: /必填/ })).toBeNull();
  expect(screen.queryByRole("tab", { name: "JSON" })).toBeNull();
  expect(prompt.value).toBe("汇总 {{topic}} 的 {{limit}} 条资料，主题 {{ topic }}");
  expect(save).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  const saved = await api.getFlow("weekly");
  expect(flowInputs(saved)).toEqual(["topic", "limit"].map((name) => ({ name, type: "string", required: false, source: `task:${name}` })));
  expect(saved.steps[0].agentRef).toEqual(original.steps[0].agentRef);
});

it("renames and removes parameters only when their Prompt references change", async () => {
  const api = new MockFusionAgentsApi();
  setup(api, "daily-release");
  const prompt = await screen.findByLabelText("Prompt");
  fireEvent.change(prompt, { target: { value: "处理 {{renamed}}" } });
  expect(within(screen.getByRole("list", { name: "参数" })).getAllByRole("listitem").map((item) => item.textContent)).toEqual(["renamed"]);
  await userEvent.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("daily-release")).steps[0].inputs).toEqual([{ name: "renamed", type: "string", required: false, source: "task:renamed" }]));
  fireEvent.change(prompt, { target: { value: "固定任务" } });
  expect(screen.queryByRole("list", { name: "参数" })).toBeNull();
  expect(screen.queryByText("无需参数")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("daily-release")).steps[0].inputs).toEqual([]));
});

it("runs the saved Prompt parameters as text without type or optionality controls", async () => {
  const api = new MockFusionAgentsApi();
  setup(api);
  const user = userEvent.setup();
  fireEvent.change(await screen.findByLabelText("Prompt"), { target: { value: "汇总 {{topic}}，最多 {{count}} 条" } });
  await user.click(screen.getByRole("button", { name: "保存并启用" }));
  await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认保存并启用" }));
  await waitFor(async () => {
    const saved = await api.getFlow("weekly");
    expect(saved.changed).toBe(false);
    expect(saved.publishedRevision).toBe(saved.draftRevision);
    expect(flowInputs(saved)).toEqual(["topic", "count"].map(name => ({ name, type: "string", required: false, source: `task:${name}` })));
  });
  expect(screen.queryByRole("button", { name: "发布" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "运行" }));
  expect(await screen.findByLabelText("topic", { exact: true })).toBeTruthy();
  expect(screen.getByLabelText("count", { exact: true }).tagName).toBe("TEXTAREA");
  expect(screen.queryByRole("checkbox")).toBeNull();
  expect(screen.queryByText("必填")).toBeNull();
  expect(screen.getAllByRole("columnheader").map((cell) => cell.textContent)).toEqual(["参数", "值"]);
});

it("keeps upstream-result insertion separate from parameters and adds the dependency", async () => {
  const api = new MockFusionAgentsApi();
  const original = await api.getFlow("alert-fix");
  const [source, target] = original.steps;
  await api.saveFlow({ ...original, steps: [source, { ...target, task: "处理 {{ticket}}", dependsOn: [] }] });
  setup(api, "alert-fix");
  const user = userEvent.setup();
  const canvas = await waitFor(() => { const element = document.querySelector('[data-slot="flow-canvas"]'); expect(element).toBeTruthy(); return element as HTMLElement; });
  fireEvent.click(within(canvas).getByText(target.name));
  const sheet = await screen.findByRole("dialog", { name: `步骤：${target.name}` });
  const prompt = within(sheet).getByLabelText("Prompt") as HTMLTextAreaElement;
  prompt.focus(); prompt.setSelectionRange(0, 0); fireEvent.select(prompt);
  await user.click(within(sheet).getByRole("button", { name: "展开编辑" }));
  const editor = screen.getByRole("dialog", { name: "编辑 Prompt" });
  await user.click(within(editor).getByRole("button", { name: "插入步骤结果" }));
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(within(editor).getByRole("textbox", { name: "Prompt" })));
  await user.click(within(editor).getByRole("button", { name: "插入步骤结果" }));
  await user.click(screen.getByRole("menuitem", { name: source.name }));
  expect(screen.getByRole("dialog", { name: "编辑 Prompt" })).toBe(editor);
  expect(prompt.value).toBe(`{{${source.name}}}处理 {{ticket}}`);
  await waitFor(() => expect(document.activeElement).toBe(within(editor).getByRole("textbox", { name: "Prompt" })));
  await user.keyboard("{Escape}");
  expect(screen.getAllByRole("dialog")).toEqual([sheet]);
  expect(within(sheet).getByRole("list", { name: "参数" }).textContent).toBe("ticket");
  await waitFor(() => expect(document.activeElement).toBe(within(sheet).getByRole("button", { name: "展开编辑" })));
  await user.click(within(sheet).getByRole("button", { name: /关闭/ }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("alert-fix")).steps[1].dependsOn).toContain(source.id));
  expect((await api.getFlow("alert-fix")).steps[0]).toEqual({ ...source, inputs: bindStep(source, original.steps) });
});

it("keeps Prompt and derived parameters after save failure and retries the same draft", async () => {
  const api = new MockFusionAgentsApi();
  const save = vi.spyOn(api, "saveFlow").mockRejectedValueOnce(new Error("temporarily unavailable"));
  setup(api);
  await screen.findByLabelText("Prompt");
  await userEvent.click(screen.getByRole("button", { name: "展开编辑" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Prompt" }), { target: { value: "处理 {{topic}}" } });
  await userEvent.keyboard("{Escape}");
  expect((screen.getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe("处理 {{topic}}");
  await userEvent.click(screen.getByRole("button", { name: "保存草稿" }));
  const retry = await within(document.querySelector('[data-slot="save-status"]') as HTMLElement).findByRole("button", { name: "重试" });
  expect(screen.getByRole("list", { name: "参数" }).textContent).toBe("topic");
  await userEvent.click(retry);
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
  expect(save.mock.calls[1][0].steps).toEqual(save.mock.calls[0][0].steps);
});

it("keeps Agent configuration and the task when viewing Agent details", async () => {
  setup(new MockFusionAgentsApi());
  const user = userEvent.setup();
  const prompt = await screen.findByLabelText("Prompt") as HTMLTextAreaElement;
  const original = prompt.value;
  await waitFor(() => expect(screen.getByRole("button", { name: "详情" }).hasAttribute("disabled")).toBe(false));
  await user.click(screen.getByRole("button", { name: "详情" }));
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByText("基础 Prompt")).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "关闭" }));
  expect(prompt.value).toBe(original);
});
