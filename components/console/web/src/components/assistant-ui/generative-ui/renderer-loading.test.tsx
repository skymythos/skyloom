// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { MessageContentRenderer } from "../message-content-renderer";
import { GenerativeUiArtifact } from "./message-part";
import type { UiArtifactBinding, UiRenderView } from "./contract";
import type { GenerativeRenderer } from "./renderer-loader";
import { generativePartLoader } from "./part-loader";

beforeAll(async () => { await generativePartLoader.load(); });

const loader = vi.hoisted(() => ({ ready: vi.fn(), load: vi.fn() }));
vi.mock("./renderer-loader", () => ({ generativeRendererLoader: loader }));

const binding: UiArtifactBinding = { artifactId: "card", contentRevision: 1, source: { scopeKey: "scope-a", workspaceId: "ws", messageId: "message" } };
const candidate = (summary: string) => ({ schemaVersion: "fusion.ui/1", catalogVersion: "fusion.console/1", summary, spec: { root: [{ component: "Summary", key: "s", props: { title: "卡片", text: summary } }] } });
const Renderer: GenerativeRenderer = ({ artifact }: { artifact: UiRenderView }) => <p>{`${artifact.source.scopeKey}:${artifact.contentRevision}:${artifact.summary}`}</p>;

function pendingRenderer() {
  let resolve!: (renderer: GenerativeRenderer) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<GenerativeRenderer>((accept, fail) => { resolve = accept; reject = fail; });
  loader.load.mockReturnValue(promise);
  return { resolve, reject };
}

beforeEach(() => { vi.resetAllMocks(); });
afterEach(cleanup);

it("普通正文、未知格式与非法候选不加载重型 renderer", () => {
  render(<MessageContentRenderer text="普通正文" content={[{ type: "text", text: "普通正文" }, { type: "ui", id: "bad", format: "fusion.ui/1", candidate: {} }, { type: "ui", id: "future", format: "future/1", candidate: {} }]} source={binding.source} renderText={text => <p>{text}</p>} />);
  expect(screen.getByText("普通正文")).toBeTruthy();
  expect(screen.getAllByTestId("generative-ui-fallback")).toHaveLength(2);
  expect(loader.load).not.toHaveBeenCalled();
});

it("冷加载保留合法摘要；迟到模块只渲染当前作用域与最新合法修订", async () => {
  const pending = pendingRenderer();
  const view = render(<GenerativeUiArtifact candidate={candidate("第一版")} binding={binding} mode="persisted" />);
  expect(screen.getByRole("status").textContent).toContain("正在加载");
  expect(screen.getByText("第一版")).toBeTruthy();
  view.rerender(<GenerativeUiArtifact candidate={candidate("新作用域")} binding={{ ...binding, contentRevision: 2, source: { ...binding.source, scopeKey: "scope-b" } }} mode="persisted" />);
  await act(async () => pending.resolve(Renderer));
  expect(screen.getByText("scope-b:2:新作用域")).toBeTruthy();
  expect(screen.queryByText("第一版")).toBeNull();
  expect(loader.load).toHaveBeenCalledOnce();
});

it("网络失败可局部重试，保留草稿节点，完成后将重试焦点交给当前卡片", async () => {
  const diagnostic = vi.fn();
  loader.load.mockRejectedValueOnce(new TypeError("network unavailable")).mockResolvedValueOnce(Renderer);
  render(<><input aria-label="草稿" defaultValue="保留输入" /><GenerativeUiArtifact candidate={candidate("合法摘要")} binding={binding} mode="persisted" onDiagnostic={diagnostic} /></>);
  const draft = screen.getByRole("textbox", { name: "草稿" });
  await screen.findByRole("alert");
  expect(screen.getByText("合法摘要")).toBeTruthy();
  expect(diagnostic).toHaveBeenCalledWith(expect.objectContaining({ code: "render_error" }));
  expect(screen.getByRole("button", { name: "重新加载页面" })).toBeTruthy();
  const retry = screen.getByRole("button", { name: "重试" });
  retry.focus(); fireEvent.click(retry);
  await screen.findByText("scope-a:1:合法摘要");
  expect(loader.load).toHaveBeenCalledTimes(2);
  expect(screen.getByRole("textbox", { name: "草稿" })).toBe(draft);
  expect((draft as HTMLInputElement).value).toBe("保留输入");
  expect(document.activeElement).toBe(document.querySelector('[data-slot="generative-ui-renderer"]'));
});

it("用户重试后已转向其他输入时，模块完成不能抢焦点", async () => {
  let resolve!: (renderer: GenerativeRenderer) => void;
  loader.load.mockRejectedValueOnce(new Error("offline")).mockImplementationOnce(() => new Promise<GenerativeRenderer>(accept => { resolve = accept; }));
  render(<><input aria-label="其他输入" /><GenerativeUiArtifact candidate={candidate("摘要")} binding={binding} mode="persisted" /></>);
  const retry = await screen.findByRole("button", { name: "重试" });
  retry.focus(); fireEvent.click(retry);
  const input = screen.getByRole("textbox", { name: "其他输入" }); input.focus();
  await act(async () => resolve(Renderer));
  expect(screen.getByText("scope-a:1:摘要")).toBeTruthy();
  expect(document.activeElement).toBe(input);
});

it("卸载后迟到的模块失败不会发布诊断或恢复旧 artifact", async () => {
  const pending = pendingRenderer(), diagnostic = vi.fn();
  const view = render(<GenerativeUiArtifact candidate={candidate("旧摘要")} binding={binding} mode="persisted" onDiagnostic={diagnostic} />);
  view.unmount();
  await act(async () => pending.reject(new Error("late failure")));
  await waitFor(() => expect(diagnostic).not.toHaveBeenCalled());
  expect(screen.queryByTestId("generative-ui-artifact")).toBeNull();
});
