// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createCompanionFilesAccess } from "../lib/companion-files-access";
import * as localConnectorApi from "../lib/local-connector-api";
import { buildLocalWorkbenchURL, CompanionLocalWorkspace } from "./companion-local-workspace";

vi.mock("./session-code-editor", () => ({
  SessionCodeEditor: ({ value }: { value: string }) => <pre data-testid="mock-code-editor">{value}</pre>,
}));

vi.mock("../lib/local-connector-api", async (original) => ({
  ...(await original<typeof localConnectorApi>()),
  getLocalConnectorStatus: vi.fn(),
  listLocalConnectorFiles: vi.fn(),
  readLocalConnectorFile: vi.fn(),
  mutateLocalConnectorFile: vi.fn(),
  getLocalConnectorGitChanges: vi.fn(),
  getLocalConnectorGitDiff: vi.fn(),
  listLocalConnectorJobs: vi.fn(),
  openLocalConnectorIDE: vi.fn(),
  openLocalConnectorBrowserURL: vi.fn(),
}));

function renderWorkspace(props: Partial<React.ComponentProps<typeof CompanionLocalWorkspace>> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <CompanionLocalWorkspace
        workspaceId="ws-1"
        conversationId="conv-1"
        active
        {...props}
      />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(localConnectorApi.getLocalConnectorStatus).mockResolvedValue({
    environmentTier: "companion",
    state: "online",
    paired: true,
    online: true,
    revision: 1,
    browserMode: "isolated",
    desktopVSCodeAvailable: false,
    vscodeWebAvailable: false,
    vscodeWebSource: "none",
    dispatchedDirectories: [
      { id: "dir-app", path: "/Users/alice/Github/App", label: "App", branch: "main" },
    ],
  });
  vi.mocked(localConnectorApi.listLocalConnectorFiles).mockResolvedValue({
    directoryId: "dir-app",
    path: "",
    truncated: false,
    files: [
      { path: "README.md", name: "README.md", kind: "file", size: 12, updatedAt: "2026-11-28T00:00:00Z" },
    ],
  });
  vi.mocked(localConnectorApi.readLocalConnectorFile).mockResolvedValue({
    directoryId: "dir-app",
    path: "README.md",
    size: 12,
    updatedAt: "2026-11-28T00:00:00Z",
    binary: false,
    editable: true,
    contentBase64: btoa("hello local"),
  });
  vi.mocked(localConnectorApi.getLocalConnectorGitChanges).mockResolvedValue({
    isGitRepository: true,
    branch: "main",
    head: "abcdef12",
    truncated: false,
    files: [{ path: "README.md", status: "modified" }],
  });
  vi.mocked(localConnectorApi.getLocalConnectorGitDiff).mockResolvedValue({
    path: "README.md",
    status: "modified",
    binary: false,
    original: "old",
    modified: "hello local",
    truncated: false,
  });
  vi.mocked(localConnectorApi.listLocalConnectorJobs).mockResolvedValue({
    jobs: [],
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("CompanionLocalWorkspace", () => {
  it("在线时直读本机目录文件，离线时展示重连引导而不触发文件请求", async () => {
    renderWorkspace();
    expect(await screen.findByText("README.md")).toBeTruthy();

    cleanup();
    vi.mocked(localConnectorApi.getLocalConnectorStatus).mockResolvedValue({
      environmentTier: "companion",
      state: "offline",
      paired: true,
      online: false,
      revision: 1,
      dispatchedDirectories: [],
    });
    vi.mocked(localConnectorApi.listLocalConnectorFiles).mockClear();
    renderWorkspace();
    expect(await screen.findByText("本机 Connector 未在线")).toBeTruthy();
    expect(localConnectorApi.listLocalConnectorFiles).not.toHaveBeenCalled();
  });

  it("检测到本机桌面版 VS Code 时主按钮直接拉起桌面版且不弹窗，更多菜单保留内置 Web IDE 与全屏工作台", async () => {
    const popup = { location: { href: "" }, close: vi.fn() };
    const openSpy = vi.fn().mockReturnValue(popup);
    vi.stubGlobal("open", openSpy);

    vi.mocked(localConnectorApi.getLocalConnectorStatus).mockResolvedValue({
      environmentTier: "companion",
      state: "online",
      paired: true,
      online: true,
      revision: 1,
      desktopVSCodeAvailable: true,
      vscodeWebAvailable: true,
      vscodeWebSource: "bundled_code_server",
      dispatchedDirectories: [{ id: "dir-app", path: "/Users/alice/Github/App", label: "App" }],
    });
    vi.mocked(localConnectorApi.openLocalConnectorIDE).mockImplementation(async (_dir, _install, target) => {
      if (target === "desktop") {
        return { supported: true, source: "desktop_vscode", openedTarget: "desktop" };
      }
      return {
        supported: true,
        source: "bundled_code_server",
        openedTarget: "web",
        url: "http://127.0.0.1:41234/?tkn=abc",
      };
    });

    renderWorkspace();
    const user = userEvent.setup();
    const openBtn = await screen.findByRole("button", { name: "用 VS Code 打开" });
    await user.click(openBtn);

    await waitFor(() => expect(localConnectorApi.openLocalConnectorIDE).toHaveBeenCalledWith("dir-app", false, "desktop"));
    expect(openSpy).not.toHaveBeenCalled();

    const moreBtn = screen.getByRole("button", { name: "更多打开方式" });
    await user.click(moreBtn);
    await user.click(await screen.findByRole("menuitem", { name: "用内置 Web IDE 打开" }));
    await waitFor(() => expect(localConnectorApi.openLocalConnectorIDE).toHaveBeenCalledWith("dir-app", false, "web"));
    expect(popup.location.href).toBe("http://127.0.0.1:41234/?tkn=abc");

    await user.click(moreBtn);
    await user.click(await screen.findByRole("menuitem", { name: "打开内置全屏工作台" }));
    expect(openSpy).toHaveBeenCalledWith(buildLocalWorkbenchURL("ws-1", "conv-1"), "_blank", "noopener,noreferrer");
  });

  it("未安装桌面版 VS Code 但具备内置 code-server 时主按钮直接打开内置 Web IDE", async () => {
    const popup = { location: { href: "" }, close: vi.fn() };
    const openSpy = vi.fn().mockReturnValue(popup);
    vi.stubGlobal("open", openSpy);

    vi.mocked(localConnectorApi.getLocalConnectorStatus).mockResolvedValue({
      environmentTier: "companion",
      state: "online",
      paired: true,
      online: true,
      revision: 1,
      desktopVSCodeAvailable: false,
      vscodeWebAvailable: true,
      vscodeWebSource: "bundled_code_server",
      dispatchedDirectories: [{ id: "dir-app", path: "/Users/alice/Github/App", label: "App" }],
    });
    vi.mocked(localConnectorApi.openLocalConnectorIDE).mockResolvedValue({
      supported: true,
      source: "bundled_code_server",
      openedTarget: "web",
      url: "http://127.0.0.1:42222/?tkn=def",
    });

    renderWorkspace();
    const user = userEvent.setup();
    const openBtn = await screen.findByRole("button", { name: "用内置 Web IDE 打开" });
    await user.click(openBtn);

    await waitFor(() => expect(localConnectorApi.openLocalConnectorIDE).toHaveBeenCalledWith("dir-app", false, "web"));
    expect(popup.location.href).toBe("http://127.0.0.1:42222/?tkn=def");
  });

  it("未安装 vscode 且无内置 code-server 时主按钮打开内置全屏工作台，更多菜单可确认按需下载或取消", async () => {
    const popup = { location: { href: "" }, close: vi.fn() };
    const openSpy = vi.fn().mockReturnValue(popup);
    vi.stubGlobal("open", openSpy);
    vi.mocked(localConnectorApi.openLocalConnectorIDE).mockResolvedValue({
      supported: true,
      source: "cached_cli",
      openedTarget: "web",
      url: "http://127.0.0.1:45555/?tkn=xyz",
    });

    renderWorkspace();
    const user = userEvent.setup();
    const primary = await screen.findByRole("button", { name: "在新标签页打开" });
    await user.click(primary);
    expect(openSpy).toHaveBeenCalledWith(buildLocalWorkbenchURL("ws-1", "conv-1"), "_blank", "noopener,noreferrer");

    const moreBtn = screen.getByRole("button", { name: "更多打开方式" });
    await user.click(moreBtn);
    await user.click(await screen.findByRole("menuitem", { name: "用 VS Code Web 打开" }));
    expect(await screen.findByText(/需要下载独立的 VS Code Web 组件/)).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "下载并打开" }));
    await waitFor(() => expect(localConnectorApi.openLocalConnectorIDE).toHaveBeenCalledWith("dir-app", true, "web"));
    expect(popup.location.href).toBe("http://127.0.0.1:45555/?tkn=xyz");
  });

  it("通过更多菜单打开本机浏览器预览地址并支持退出全屏工作台", async () => {
    vi.mocked(localConnectorApi.openLocalConnectorBrowserURL).mockResolvedValue({ opened: true });
    const onClose = vi.fn();
    renderWorkspace({ fullscreen: true, onClose });
    const user = userEvent.setup();

    await waitFor(() => expect(screen.getByRole("button", { name: "退出全屏工作台" })).toBeTruthy());
    await user.click(screen.getByRole("button", { name: "更多打开方式" }));
    await user.click(await screen.findByRole("menuitem", { name: "用本机浏览器预览" }));

    const input = await screen.findByRole("textbox", { name: "在用户本机浏览器打开预览" });
    await user.clear(input);
    await user.type(input, "http://127.0.0.1:5173");
    await user.click(screen.getByRole("button", { name: "在默认浏览器打开" }));
    await waitFor(() => expect(localConnectorApi.openLocalConnectorBrowserURL).toHaveBeenCalledWith("http://127.0.0.1:5173"));

    await user.click(screen.getByRole("button", { name: "退出全屏工作台" }));
    expect(onClose).toHaveBeenCalled();
  });

  it("createCompanionFilesAccess 正确映射文件读写、变更操作与 Git Diff", async () => {
    const onMutated = vi.fn();
    vi.mocked(localConnectorApi.mutateLocalConnectorFile).mockResolvedValue({
      ok: true,
      path: "src/app.ts",
      updatedAt: "2026-11-28T01:00:00Z",
    });

    const access = createCompanionFilesAccess({
      workspaceId: "ws-1",
      conversationId: "conv-1",
      directoryId: "dir-app",
      directoryLabel: "App",
      onMutated,
    });

    const list = await access.list("ws-1", "conv-1", "repositories");
    expect(list.files[0]?.path).toBe("README.md");

    const chunk = await access.read("ws-1", "conv-1", "repositories", "README.md", 0, 1024);
    expect(chunk.eof).toBe(true);
    expect(chunk.file.text).toBe(true);
    expect(chunk.contentBase64).toBe(btoa("hello local"));

    const editRes = await access.commands.execute({
      workspaceId: "ws-1",
      conversationId: "conv-1",
      scope: "repositories",
      action: "write",
      path: "src/app.ts",
      contentBase64: btoa("export const ok = true;"),
    });
    expect(editRes.phase).toBe("completed");
    expect(onMutated).toHaveBeenCalledTimes(1);

    const repos = await access.repository!.list("ws-1", "conv-1");
    expect(repos.repositories[0]?.name).toBe("App");
    const changes = await access.repository!.changes("ws-1", "conv-1", "App");
    expect(changes.files[0]?.path).toBe("README.md");
    const diff = await access.repository!.diff("ws-1", "conv-1", "App", "README.md");
    expect(diff.modified).toBe("hello local");
  });

  it("切换到命令页签后展示运行中与历史本机命令输出及退出码", async () => {
    vi.mocked(localConnectorApi.listLocalConnectorJobs).mockResolvedValue({
      jobs: [
        {
          jobId: "job-running-1",
          workspaceId: "ws-1",
          conversationId: "conv-1",
          turnId: "turn-1",
          command: "go",
          args: ["test", "-v", "./cmd/agentflow"],
          directoryId: "dir-app",
          state: "running",
          exitCode: 0,
          stdoutTail: "=== RUN   TestLocalConnectorSmoke\n",
          stderrTail: "",
          errorMessage: "",
          createdAt: "2026-11-29T10:00:00Z",
          updatedAt: "2026-11-29T10:00:02Z",
        },
        {
          jobId: "job-done-2",
          workspaceId: "ws-1",
          conversationId: "conv-1",
          turnId: "turn-0",
          command: "make",
          args: ["build"],
          directoryId: "dir-app",
          state: "succeeded",
          exitCode: 0,
          stdoutTail: "built bin/agentflow",
          stderrTail: "note: cache hit",
          errorMessage: "",
          createdAt: "2026-11-29T09:58:00Z",
          updatedAt: "2026-11-29T09:58:05Z",
        },
      ],
    });

    renderWorkspace();
    const user = userEvent.setup();
    const commandsTab = await screen.findByRole("tab", { name: "命令" });
    await user.click(commandsTab);

    await waitFor(() => expect(localConnectorApi.listLocalConnectorJobs).toHaveBeenCalledWith({
      directoryId: "dir-app",
      limit: 30,
    }));

    expect(await screen.findByText("go test -v ./cmd/agentflow")).toBeTruthy();
    expect(screen.getByText("运行中")).toBeTruthy();
    expect(screen.getByText("=== RUN TestLocalConnectorSmoke")).toBeTruthy();

    const makeCardBtn = screen.getByRole("button", { name: "make build · 已完成" });
    expect(screen.getByText("退出码 0")).toBeTruthy();
    await user.click(makeCardBtn);
    expect(await screen.findByText("built bin/agentflow")).toBeTruthy();
    expect(screen.getByText("note: cache hit")).toBeTruthy();
  });

  it("连接器离线时仍可切换到命令页签查看已持久化的本机命令历史", async () => {
    vi.mocked(localConnectorApi.getLocalConnectorStatus).mockResolvedValue({
      environmentTier: "companion",
      state: "offline",
      paired: true,
      online: false,
      revision: 2,
      dispatchedDirectories: [],
    });
    vi.mocked(localConnectorApi.listLocalConnectorJobs).mockResolvedValue({
      jobs: [
        {
          jobId: "job-offline-history",
          workspaceId: "ws-1",
          conversationId: "conv-1",
          turnId: "turn-h1",
          command: "go",
          args: ["version"],
          directoryId: "dir-app",
          state: "succeeded",
          exitCode: 0,
          stdoutTail: "go version go1.25.0 darwin/arm64",
          stderrTail: "",
          errorMessage: "",
          createdAt: "2026-11-29T08:00:00Z",
          updatedAt: "2026-11-29T08:00:01Z",
        },
      ],
    });

    renderWorkspace();
    expect(await screen.findByText("本机 Connector 未在线")).toBeTruthy();

    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "命令" }));
    await waitFor(() => expect(localConnectorApi.listLocalConnectorJobs).toHaveBeenCalled());
    expect(await screen.findByText("go version")).toBeTruthy();
    expect(screen.getByText("go version go1.25.0 darwin/arm64")).toBeTruthy();
  });

  it("存在 running 作业自动轮询期间，手动刷新命令记录按钮仍可点击并重新拉取", async () => {
    vi.mocked(localConnectorApi.listLocalConnectorJobs).mockResolvedValue({
      jobs: [
        {
          jobId: "job-polling-1",
          workspaceId: "ws-1",
          conversationId: "conv-1",
          turnId: "turn-p1",
          command: "go",
          args: ["test", "./..."],
          directoryId: "dir-app",
          state: "running",
          exitCode: 0,
          stdoutTail: "running...",
          stderrTail: "",
          errorMessage: "",
          createdAt: "2026-11-29T10:00:00Z",
          updatedAt: "2026-11-29T10:00:01Z",
        },
      ],
    });

    renderWorkspace();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "命令" }));
    expect(await screen.findByText("go test ./...")).toBeTruthy();

    const callsBefore = vi.mocked(localConnectorApi.listLocalConnectorJobs).mock.calls.length;
    const refreshBtn = screen.getByRole("button", { name: "刷新命令记录" }) as HTMLButtonElement;
    expect(refreshBtn.disabled).toBe(false);
    await user.click(refreshBtn);
    await waitFor(() => expect(vi.mocked(localConnectorApi.listLocalConnectorJobs).mock.calls.length).toBeGreaterThan(callsBefore));
  });
});
