// @vitest-environment jsdom
import { act } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { StageSnapshot } from "../lib/types";
import { TaskWorkspacePanel } from "./task-workspace-panel";

const mocks = vi.hoisted(() => ({ resolve: vi.fn(), request: vi.fn(), access: vi.fn(), addReference: vi.fn() }));
vi.mock("../lib/task-workspace-api", () => ({ resolveTaskWorkspace: mocks.resolve, taskWorkspaceRequest: mocks.request, taskWorkspaceAccess: mocks.access }));
vi.mock("../lib/task-workspace-references", () => ({ addTaskWorkspaceReference: mocks.addReference }));
vi.mock("./session-files-panel", () => ({ SessionFilesPanel: ({ scope }: { scope: string }) => <div data-testid="native-files">native:{scope}</div> }));
vi.mock("./task-workspace-ide", () => ({ TaskIDEWorkspace: () => <div data-testid="ide">VS Code</div> }));
vi.mock("./task-workspace-changes", () => ({ TaskWorkspaceChanges: () => <div>changes</div> }));

const target = { workspaceId: "w1", taskId: "t1", workNodeId: "review", attempt: 7, executionGeneration: 4, runtimeGeneration: 3, sessionId: "session-7" };
const stage: StageSnapshot = { id: "review", title: "Review", status: "completed", attempt: 7, dependsOn: [] };
const commands = { release: vi.fn() };
const access = { commands, list: vi.fn(), read: vi.fn() };

beforeEach(() => {
  vi.clearAllMocks();
  mocks.resolve.mockResolvedValue(target);
  mocks.request.mockResolvedValue({ target, area: "code", payload: {} });
  mocks.access.mockReturnValue(access);
  commands.release.mockResolvedValue(undefined);
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

function renderPanel() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><TaskWorkspacePanel workspaceId="w1" taskId="t1" runtimeGeneration={3} executionGeneration={4} stage={stage} /></QueryClientProvider>);
}
function activeNativeFiles(container: HTMLElement) {
  return container.querySelector('[role="tabpanel"][data-state="active"] [data-testid="native-files"]');
}

describe("TaskWorkspacePanel native workspace", () => {
  it("resolves the stage first and defaults to native files without acquiring IDE access", async () => {
    renderPanel();
    expect(await screen.findByTestId("native-files")).toHaveProperty("textContent", "native:project");
    expect(mocks.resolve).toHaveBeenCalledWith("w1", "t1", "review");
    expect(mocks.access).toHaveBeenCalledWith(target, "code");
    expect(screen.queryByTestId("ide")).toBeNull();
    expect(mocks.request).not.toHaveBeenCalled();
  });

  it.each([["用户材料", "inputs", "inputs"], ["当前产物", "artifacts", "project"]])("binds %s to its own scoped native access", async (label, area, panelScope) => {
    const { container } = renderPanel();
    await screen.findByTestId("native-files");
    await userEvent.setup().click(screen.getByRole("tab", { name: label }));
    await waitFor(() => expect(mocks.access).toHaveBeenCalledWith(target, area));
    await waitFor(() => expect(activeNativeFiles(container)?.textContent).toBe(`native:${panelScope}`));
  });

  it("starts the IDE after an explicit click and closes that runtime before returning to native files", async () => {
    const { container } = renderPanel();
    await screen.findByTestId("native-files");
    expect(screen.queryByTestId("ide")).toBeNull();
    await userEvent.setup().click(screen.getByRole("button", { name: "使用 VS Code 打开" }));
    await waitFor(() => expect(screen.getByTestId("ide")).toBeTruthy());
    expect(mocks.access).toHaveBeenCalledWith(target, "code");

    await userEvent.setup().click(screen.getByRole("button", { name: /返回原生工作区/ }));
    await waitFor(() => expect(activeNativeFiles(container)).toBeTruthy());
    expect(mocks.request).toHaveBeenCalledWith(target, "code", "close_ide", {});
  });

  it("changes area without releasing an editing grant", async () => {
    const { container } = renderPanel();
    await screen.findByTestId("native-files");
    await userEvent.setup().click(screen.getByRole("tab", { name: "用户材料" }));
    expect(commands.release).not.toHaveBeenCalled();
    await waitFor(() => expect(mocks.access).toHaveBeenCalledWith(target, "inputs"));
    await waitFor(() => expect(activeNativeFiles(container)?.textContent).toBe("native:inputs"));
  });

  it("closes an already running IDE only after the user requests it", async () => {
    renderPanel();
    await screen.findByTestId("native-files");
    expect(mocks.request).not.toHaveBeenCalled();
    await userEvent.setup().click(screen.getByRole("button", { name: "关闭运行中的 VS Code" }));
    await waitFor(() => expect(mocks.request).toHaveBeenCalledWith(target, "code", "close_ide", {}));
    expect(screen.getByTestId("native-files")).toBeTruthy();
  });
});

it("切换stage时晚到解析不能绑定到当前stage面板", async () => {
 const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 let finish!: (value: typeof target) => void;
 mocks.resolve.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
 const next = { ...target, workNodeId: "build", attempt: 1, sessionId: "build-s1" };
 const panel = (selected: StageSnapshot) => <QueryClientProvider client={client}><TaskWorkspacePanel workspaceId="w1" taskId="t1" runtimeGeneration={3} executionGeneration={4} stage={selected} /></QueryClientProvider>;
 const view = render(panel(stage));
 mocks.resolve.mockResolvedValue(next);
 view.rerender(panel({ ...stage, id: "build", title: "Build", attempt: 1 }));
 await screen.findByTestId("native-files");
 expect(mocks.access).toHaveBeenLastCalledWith(next, "code");
 await act(async () => { finish(target); });
 expect(mocks.access).toHaveBeenLastCalledWith(next, "code");
 expect(screen.getByText(/Build/)).toBeTruthy();
});
