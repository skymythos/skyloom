// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { listStageFiles, readStageFile } from "../lib/http-api";
import { monacoLanguageForFile, StageFileBrowser } from "./worknode-file-browser";

vi.mock("../lib/http-api", () => ({
  listStageFiles: vi.fn(),
  readStageFile: vi.fn(),
}));
vi.mock("./monaco-file-viewer", () => ({
  MonacoFileViewer: ({
    path,
    language,
    value,
    theme,
  }: {
    path: string;
    language: string;
    value: string;
    theme: string;
  }) => (
    <div
      data-testid="monaco-file-viewer"
      data-path={path}
      data-language={language}
      data-theme={theme}
    >
      {value}
    </div>
  ),
}));
afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

function renderBrowser(
  scope: "code" | "artifact" = "code",
  onBack?: () => void,
  initialPath?: string,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <StageFileBrowser
        workspaceId="payments"
        taskId="task-files"
        workNodeId="code"
        scope={scope}
        onBack={onBack}
        initialPath={initialPath}
      />
    </QueryClientProvider>,
  );
}

describe("StageFileBrowser", () => {
  it("shows frozen revision metadata in a read-only Monaco viewer", async () => {
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      revision: "a".repeat(40),
      files: [
        {
          path: "src/main.go",
          name: "main.go",
          size: 13,
          digest: "b".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/x-go",
          text: true,
        },
      ],
    });
    vi.mocked(readStageFile).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      revision: "a".repeat(40),
      path: "src/main.go",
      name: "main.go",
      size: 13,
      digest: "b".repeat(40),
      digestAlgorithm: "git-object",
      mediaType: "text/x-go",
      text: true,
      offset: 0,
      nextOffset: 13,
      dataBase64: "cGFja2FnZSBtYWluCg==",
      done: true,
    });
    const { container } = renderBrowser();

    expect(await screen.findByText("aaaaaaaaaa")).toBeTruthy();
    expect(await screen.findByText("package main")).toBeTruthy();
    expect(screen.getByTestId("monaco-file-viewer").dataset.language).toBe(
      "go",
    );
    expect(screen.getByTestId("monaco-file-viewer").dataset.path).toBe(
      "src/main.go",
    );
    expect(screen.getByText("只读")).toBeTruthy();
    expect(screen.getAllByTitle("src/main.go")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "下载原始文件" })).toBeTruthy();
    expect(readStageFile).toHaveBeenCalledWith(
      "payments",
      "task-files",
      "code",
      "code",
      "src/main.go",
      0,
    );

    const browser = container.querySelector<HTMLElement>(
      '[data-slot="worknode-file-browser"]',
    );
    const workspace = container.querySelector<HTMLElement>(
      '[data-slot="file-browser-workspace"]',
    );
    const tree = screen.getByRole("tree", { name: "WorkNode 文件目录" });
    expect(browser?.className).toContain("grid-rows-[auto_minmax(0,1fr)]");
    expect(browser?.className).toContain("overflow-hidden");
    expect(workspace?.className).toContain("h-full");
    expect(tree.parentElement?.className).toContain(
      "grid-rows-[auto_minmax(0,1fr)]",
    );
    expect(tree.className).toContain("min-h-0");
    expect(
      container.querySelector('[data-slot="file-browser-summary"]'),
    ).toBeTruthy();
    expect(
      container.querySelector('[data-slot="file-reader-header"]')?.className,
    ).toContain("flex");
    expect(
      container.querySelector('[data-slot="file-integrity"]')?.className,
    ).toContain("flex");
    expect(container.querySelector(".file-reader-title")).toBeNull();
    expect(container.querySelector(".file-integrity")).toBeNull();
  });

  it("browses nested files through a collapsible directory tree", async () => {
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      revision: "a".repeat(40),
      files: [
        {
          path: "README.md",
          name: "README.md",
          size: 8,
          digest: "1".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/markdown",
          text: true,
        },
        {
          path: "src/main.go",
          name: "main.go",
          size: 13,
          digest: "2".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/x-go",
          text: true,
        },
        {
          path: "src/components/view.tsx",
          name: "view.tsx",
          size: 21,
          digest: "3".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/tsx",
          text: true,
        },
      ],
    });
    vi.mocked(readStageFile).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      revision: "a".repeat(40),
      path: "README.md",
      name: "README.md",
      size: 8,
      digest: "1".repeat(40),
      digestAlgorithm: "git-object",
      mediaType: "text/markdown",
      text: true,
      offset: 0,
      nextOffset: 8,
      dataBase64: "IyBSRUFETUUK",
      done: true,
    });
    renderBrowser();

    const tree = await screen.findByRole("tree", { name: "WorkNode 文件目录" });
    expect(tree).toBeTruthy();
    expect(
      screen
        .getByRole("treeitem", { name: "src" })
        .getAttribute("aria-expanded"),
    ).toBe("true");
    const components = screen.getByRole("treeitem", { name: "components" });
    expect(components.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("treeitem", { name: "view.tsx" })).toBeNull();

    fireEvent.click(components);
    fireEvent.click(await screen.findByRole("treeitem", { name: "view.tsx" }));
    await waitFor(() =>
      expect(readStageFile).toHaveBeenCalledWith(
        "payments",
        "task-files",
        "code",
        "code",
        "src/components/view.tsx",
        0,
      ),
    );

    fireEvent.click(screen.getByRole("treeitem", { name: "src" }));
    expect(screen.queryByRole("treeitem", { name: "components" })).toBeNull();
    expect(screen.getByRole("treeitem", { name: "README.md" })).toBeTruthy();
  });

  it("opens an explicitly requested WorkNode file and expands its ancestors", async () => {
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "artifact",
      files: [
        {
          path: "README.md",
          name: "README.md",
          size: 8,
          digest: "1".repeat(40),
          digestAlgorithm: "sha256",
          mediaType: "text/markdown",
          text: true,
        },
        {
          path: "reports/review/final.md",
          name: "final.md",
          size: 13,
          digest: "2".repeat(40),
          digestAlgorithm: "sha256",
          mediaType: "text/markdown",
          text: true,
        },
      ],
    });
    vi.mocked(readStageFile).mockResolvedValue({
      workNodeId: "code",
      scope: "artifact",
      path: "reports/review/final.md",
      name: "final.md",
      size: 13,
      digest: "2".repeat(40),
      digestAlgorithm: "sha256",
      mediaType: "text/markdown",
      text: true,
      offset: 0,
      nextOffset: 13,
      dataBase64: "IyBGaW5hbAo=",
      done: true,
    });

    renderBrowser("artifact", undefined, "reports/review/final.md");

    expect(
      (await screen.findAllByTitle("reports/review/final.md")).length,
    ).toBeGreaterThan(0);
    expect(
      screen
        .getByRole("treeitem", { name: "reports" })
        .getAttribute("aria-expanded"),
    ).toBe("true");
    expect(
      screen
        .getByRole("treeitem", { name: "review" })
        .getAttribute("aria-expanded"),
    ).toBe("true");
    await waitFor(() =>
      expect(readStageFile).toHaveBeenCalledWith(
        "payments",
        "task-files",
        "code",
        "artifact",
        "reports/review/final.md",
        0,
      ),
    );
  });

  it("keeps matching files with their ancestor folders and restores collapsed state after filtering", async () => {
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      files: [
        {
          path: "README.md",
          name: "README.md",
          size: 8,
          digest: "1".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/markdown",
          text: true,
        },
        {
          path: "src/main.go",
          name: "main.go",
          size: 13,
          digest: "2".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/x-go",
          text: true,
        },
        {
          path: "src/components/view.tsx",
          name: "view.tsx",
          size: 21,
          digest: "3".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/tsx",
          text: true,
        },
      ],
    });
    vi.mocked(readStageFile).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      path: "README.md",
      name: "README.md",
      size: 8,
      digest: "1".repeat(40),
      digestAlgorithm: "git-object",
      mediaType: "text/markdown",
      text: true,
      offset: 0,
      nextOffset: 8,
      dataBase64: "IyBSRUFETUUK",
      done: true,
    });
    renderBrowser();

    const source = await screen.findByRole("treeitem", { name: "src" });
    fireEvent.click(source);
    expect(source.getAttribute("aria-expanded")).toBe("false");

    const filter = screen.getByRole("textbox", { name: "筛选文件" });
    fireEvent.change(filter, { target: { value: "view.tsx" } });
    expect(
      screen
        .getByRole("treeitem", { name: "src" })
        .getAttribute("aria-expanded"),
    ).toBe("true");
    expect(
      screen
        .getByRole("treeitem", { name: "components" })
        .getAttribute("aria-expanded"),
    ).toBe("true");
    expect(screen.getByRole("treeitem", { name: "view.tsx" })).toBeTruthy();
    expect(screen.queryByRole("treeitem", { name: "README.md" })).toBeNull();

    fireEvent.change(filter, { target: { value: "" } });
    expect(
      screen
        .getByRole("treeitem", { name: "src" })
        .getAttribute("aria-expanded"),
    ).toBe("false");
    expect(screen.queryByRole("treeitem", { name: "components" })).toBeNull();
  });

  it("supports standard arrow-key navigation across visible tree rows", async () => {
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      files: [
        {
          path: "README.md",
          name: "README.md",
          size: 8,
          digest: "1".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/markdown",
          text: true,
        },
        {
          path: "src/main.go",
          name: "main.go",
          size: 13,
          digest: "2".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/x-go",
          text: true,
        },
        {
          path: "src/components/view.tsx",
          name: "view.tsx",
          size: 21,
          digest: "3".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/tsx",
          text: true,
        },
      ],
    });
    vi.mocked(readStageFile).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      path: "README.md",
      name: "README.md",
      size: 8,
      digest: "1".repeat(40),
      digestAlgorithm: "git-object",
      mediaType: "text/markdown",
      text: true,
      offset: 0,
      nextOffset: 8,
      dataBase64: "IyBSRUFETUUK",
      done: true,
    });
    renderBrowser();

    const source = await screen.findByRole("treeitem", { name: "src" });
    source.focus();
    fireEvent.keyDown(source, { key: "ArrowLeft" });
    expect(source.getAttribute("aria-expanded")).toBe("false");
    fireEvent.keyDown(source, { key: "ArrowRight" });
    expect(source.getAttribute("aria-expanded")).toBe("true");
    fireEvent.keyDown(source, { key: "ArrowRight" });
    expect(document.activeElement).toBe(
      screen.getByRole("treeitem", { name: "components" }),
    );
    fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" });
    expect(document.activeElement).toBe(
      screen.getByRole("treeitem", { name: "main.go" }),
    );
  });

  it("sorts folders before files and uses natural name ordering at each level", async () => {
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      files: [
        {
          path: "file10.txt",
          name: "file10.txt",
          size: 1,
          digest: "1",
          digestAlgorithm: "git-object",
          mediaType: "text/plain",
          text: true,
        },
        {
          path: "zeta/z.txt",
          name: "z.txt",
          size: 1,
          digest: "2",
          digestAlgorithm: "git-object",
          mediaType: "text/plain",
          text: true,
        },
        {
          path: "file2.txt",
          name: "file2.txt",
          size: 1,
          digest: "3",
          digestAlgorithm: "git-object",
          mediaType: "text/plain",
          text: true,
        },
        {
          path: "alpha/a.txt",
          name: "Artifact A",
          size: 1,
          digest: "4",
          digestAlgorithm: "git-object",
          mediaType: "text/plain",
          text: true,
        },
      ],
    });
    vi.mocked(readStageFile).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      path: "file10.txt",
      name: "file10.txt",
      size: 1,
      digest: "1",
      digestAlgorithm: "git-object",
      mediaType: "text/plain",
      text: true,
      offset: 0,
      nextOffset: 1,
      dataBase64: "eA==",
      done: true,
    });
    renderBrowser();

    await screen.findByRole("tree", { name: "WorkNode 文件目录" });
    const rootItems = screen
      .getAllByRole("treeitem")
      .filter((item) => item.getAttribute("aria-level") === "1");
    expect(rootItems.map((item) => item.textContent)).toEqual([
      "alpha",
      "zeta",
      "file2.txt",
      "file10.txt",
    ]);
    expect(await screen.findByRole("treeitem", { name: "a.txt" })).toBeTruthy();
  });

  it("keeps binary files download-only", async () => {
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      revision: "a".repeat(40),
      files: [
        {
          path: "assets/logo.png",
          name: "logo.png",
          size: 13,
          digest: "b".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "image/png",
          text: false,
        },
      ],
    });
    vi.mocked(readStageFile).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      revision: "a".repeat(40),
      path: "assets/logo.png",
      name: "logo.png",
      size: 13,
      digest: "b".repeat(40),
      digestAlgorithm: "git-object",
      mediaType: "image/png",
      text: false,
      offset: 0,
      nextOffset: 13,
      dataBase64: "AA==",
      done: true,
    });
    renderBrowser();

    expect(await screen.findByText("二进制文件")).toBeTruthy();
    expect(screen.queryByTestId("monaco-file-viewer")).toBeNull();
    expect(screen.getByRole("button", { name: "下载原始文件" })).toBeTruthy();
  });

  it("enters and exits native fullscreen with the file tree intact", async () => {
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      revision: "a".repeat(40),
      files: [
        {
          path: "src/main.go",
          name: "main.go",
          size: 13,
          digest: "b".repeat(40),
          digestAlgorithm: "git-object",
          mediaType: "text/x-go",
          text: true,
        },
      ],
    });
    vi.mocked(readStageFile).mockResolvedValue({
      workNodeId: "code",
      scope: "code",
      revision: "a".repeat(40),
      path: "src/main.go",
      name: "main.go",
      size: 13,
      digest: "b".repeat(40),
      digestAlgorithm: "git-object",
      mediaType: "text/x-go",
      text: true,
      offset: 0,
      nextOffset: 13,
      dataBase64: "cGFja2FnZSBtYWluCg==",
      done: true,
    });
    let fullscreenElement: Element | null = null;
    Object.defineProperty(document, "fullscreenElement", {
      configurable: true,
      get: () => fullscreenElement,
    });
    Object.defineProperty(HTMLElement.prototype, "requestFullscreen", {
      configurable: true,
      value: vi.fn(async function (this: HTMLElement) {
        fullscreenElement = this;
        document.dispatchEvent(new Event("fullscreenchange"));
      }),
    });
    Object.defineProperty(document, "exitFullscreen", {
      configurable: true,
      value: vi.fn(async () => {
        fullscreenElement = null;
        document.dispatchEvent(new Event("fullscreenchange"));
      }),
    });
    renderBrowser();

    fireEvent.click(
      await screen.findByRole("button", { name: "全屏查看文件" }),
    );
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "退出全屏" })).toBeTruthy(),
    );
    expect(screen.getByRole("textbox", { name: "筛选文件" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "退出全屏" }));
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "全屏查看文件" })).toBeTruthy(),
    );
  });

  it("reports unavailable frozen files without inferring missing snapshots", async () => {
    vi.mocked(listStageFiles).mockRejectedValue(
      Object.assign(new Error("WorkNode files are unavailable."), { code: "worknode.files_unavailable" }),
    );
    renderBrowser();
    expect(await screen.findByText("WorkNode 文件暂不可用")).toBeTruthy();
    expect(
      screen.getByText("WorkNode 文件暂不可用，请检查运行时状态后重试。"),
    ).toBeTruthy();
  });

  it("keeps the Overview return action available in an empty artifact drill-down", async () => {
    const onBack = vi.fn();
    vi.mocked(listStageFiles).mockResolvedValue({
      workNodeId: "code",
      scope: "artifact",
      files: [],
    });
    renderBrowser("artifact", onBack);
    expect(await screen.findByText("尚未声明产物")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "返回概览" }));
    expect(onBack).toHaveBeenCalledOnce();
  });
});

describe("monacoLanguageForFile", () => {
  it("uses filenames before media-type fallbacks", () => {
    const file = {
      path: "src/view.tsx",
      name: "view.tsx",
      size: 1,
      digest: "a",
      digestAlgorithm: "sha256" as const,
      mediaType: "text/plain",
      text: true,
    };
    expect(monacoLanguageForFile(file)).toBe("typescript");
    expect(
      monacoLanguageForFile({
        ...file,
        path: "Dockerfile",
        name: "Dockerfile",
      }),
    ).toBe("dockerfile");
    expect(
      monacoLanguageForFile({ ...file, path: "LICENSE", name: "LICENSE" }),
    ).toBe("plaintext");
  });
});
