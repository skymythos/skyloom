// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as projectAPI from "../api/chat-project-repositories";
import { ApiClientError } from "../api/errors";
import type { ChatConversationDetail } from "../lib/types";
import { useComposerFiles, type ComposerUploadTransport } from "./composer-files";

vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listSessionRepositories: vi.fn(), prepareChatConversation: vi.fn() }));
vi.mock("./ui/dropdown-menu", () => ({
  DropdownMenuItem: ({ children, disabled, onSelect }: { children: React.ReactNode; disabled?: boolean; onSelect: () => void }) => (
    <button type="button" disabled={disabled} onClick={onSelect}>{children}</button>
  ),
}));
vi.mock("./ui/file-upload", () => ({
  FilePicker: ({ inputRef, directory, disabled, onFiles }: { inputRef?: React.Ref<HTMLInputElement>; directory?: boolean; disabled?: boolean; onFiles: (files: File[]) => void }) => (
    <input ref={inputRef} aria-label={directory ? "选择文件夹" : "选择上传文件"} type="file" disabled={disabled} onChange={(event) => onFiles(Array.from(event.currentTarget.files ?? []))} />
  ),
}));
vi.mock("./ui/combobox", () => ({
  ComboboxControl: () => null,
}));
vi.mock("./session-file-upload", () => ({
  SessionFileUploadDialog: () => <div data-testid="blocking-upload-dialog" />,
}));
vi.mock("./session-repository-clone-dialog", () => ({ SessionRepositoryCloneDialog: () => null }));
vi.mock("./session-repository-clone-jobs", () => ({ SessionRepositoryCloneJobs: () => null }));

afterEach(cleanup);

function makeDetail(id: string): ChatConversationDetail {
  return {
    conversation: {
      id,
      workspaceId: "w",
      userId: "u",
      type: "agent_session",
      title: "新会话",
      createdAt: "2026-12-01T00:00:00Z",
      updatedAt: "2026-12-01T00:00:00Z",
    },
    messages: [],
  } as unknown as ChatConversationDetail;
}

function ColdWakeHarness({
  initialConversationId = "conversation-1",
  initialEnvironmentReady = false,
  ensureEnvironmentReady,
  prepareConversation,
  uploadTransport,
}: {
  initialConversationId?: string;
  initialEnvironmentReady?: boolean;
  ensureEnvironmentReady?: () => Promise<void>;
  prepareConversation?: (key: string) => Promise<ChatConversationDetail>;
  uploadTransport: ComposerUploadTransport;
}) {
  const [conversationId, setConversationId] = useState(initialConversationId);
  const [environmentReady, setEnvironmentReady] = useState(initialEnvironmentReady);
  const [prompt, setPrompt] = useState("");
  const files = useComposerFiles({
    workspaceId: "w",
    conversationId,
    runtimeId: "runtime-1",
    environment: { kind: "cloud" },
    enabled: true,
    disabled: false,
    environmentReady,
    ensureEnvironmentReady: ensureEnvironmentReady
      ? async () => {
          await ensureEnvironmentReady();
          setEnvironmentReady(true);
        }
      : undefined,
    uploadTransport,
    prepareConversation,
    onPrepared: (detail) => {
      setConversationId(detail.conversation.id);
    },
  });

  return (
    <div>
      <p data-testid="conversation">{conversationId || "new"}</p>
      <p data-testid="pending-count">{files.pendingUploadCount}</p>
      <p data-testid="blocked-count">{files.blockedUploadCount}</p>
      <p data-testid="waking">{String(files.wakingForUpload)}</p>
      {files.repositoryControl}
      {files.panel}
      <button type="button" onClick={() => files.uploadFiles([new File(["hello"], "notes.txt", { type: "text/plain" })])}>
        粘贴第一个文件
      </button>
      <button type="button" onClick={() => files.uploadFiles([new File(["world"], "second.txt", { type: "text/plain" })])}>
        粘贴第二个文件
      </button>
      <button type="button" onClick={() => setConversationId("conversation-2")}>
        切换会话
      </button>
      <button type="button" onClick={() => setPrompt(files.prompt("请查看附件"))}>
        生成提示
      </button>
      <output data-testid="prompt">{prompt}</output>
    </div>
  );
}

function renderHarness(props: Parameters<typeof ColdWakeHarness>[0]) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <ColdWakeHarness {...props} />
    </QueryClientProvider>,
  );
  return { ...view, client, user: userEvent.setup() };
}

describe("useComposerFiles 休眠态本地暂存与自动唤醒上传", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(projectAPI.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
    vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
    vi.mocked(api.prepareChatConversation).mockResolvedValue(makeDetail("prepared-conv-1"));
  });

  it("休眠态粘贴或选文件不查询仓库、不弹阻塞框，唤醒后自动上传并生成材料路径", async () => {
    let resolveWake!: () => void;
    const ensureWake = vi.fn(() => new Promise<void>((resolve) => { resolveWake = resolve; }));
    const edit = vi.fn(async (intent) => ({ requestId: "r1", resourceId: "res1", phase: "completed", path: intent.path, updatedAt: "" } as never));
    const uploadTransport: ComposerUploadTransport = {
      list: vi.fn(async () => ({ files: [] })),
      read: vi.fn(),
      edit,
    };

    const { user } = renderHarness({ ensureEnvironmentReady: ensureWake, uploadTransport });
    expect(api.listSessionRepositories).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "粘贴第一个文件" }));
    expect(screen.queryByTestId("blocking-upload-dialog")).toBeNull();
    const pendingList = await screen.findByLabelText("待上传的任务资料");
    expect(pendingList.textContent).toContain("notes.txt");
    expect(pendingList.textContent).toContain("正在唤醒云电脑…");
    expect(screen.getByTestId("waking").textContent).toBe("true");
    expect(ensureWake).toHaveBeenCalledTimes(1);

    // 唤醒中继续追加第二个文件：共用同一次唤醒，且按序进入待传队列
    await user.click(screen.getByRole("button", { name: "粘贴第二个文件" }));
    expect(ensureWake).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("pending-count").textContent).toBe("2");

    await act(async () => {
      resolveWake();
    });

    await waitFor(() => expect(edit).toHaveBeenCalledTimes(2));
    expect(edit.mock.calls[0][0]).toMatchObject({ conversationId: "conversation-1", scope: "inputs", action: "upload", path: "notes.txt" });
    expect(edit.mock.calls[1][0]).toMatchObject({ conversationId: "conversation-1", scope: "inputs", action: "upload", path: "second.txt" });

    const uploaded = await screen.findByLabelText("已上传的任务资料");
    expect(uploaded.textContent).toContain("notes.txt");
    expect(uploaded.textContent).toContain("second.txt");
    expect(screen.queryByLabelText("待上传的任务资料")).toBeNull();
    expect(screen.getByTestId("pending-count").textContent).toBe("0");

    await user.click(screen.getByRole("button", { name: "生成提示" }));
    expect(screen.getByTestId("prompt").textContent).toContain('"materials":["inputs/notes.txt","inputs/second.txt"]');
  });

  it("超 8 MiB 或非法路径在入队瞬间立即报错且不触发云电脑唤醒", async () => {
    const ensureWake = vi.fn(async () => undefined);
    const uploadTransport: ComposerUploadTransport = {
      list: vi.fn(async () => ({ files: [] })),
      read: vi.fn(),
      edit: vi.fn(),
    };

    renderHarness({ ensureEnvironmentReady: ensureWake, uploadTransport });
    const oversized = new File(["x"], "huge.bin");
    Object.defineProperty(oversized, "size", { value: 9 * 1024 * 1024 });
    const invalidPathFile = new File(["x"], ".git");

    fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [oversized, invalidPathFile] } });

    const pendingList = await screen.findByLabelText("待上传的任务资料");
    expect(pendingList.textContent).toContain("超过单文件 8 MiB 限制");
    expect(pendingList.textContent).toContain("文件路径不受支持");
    expect(screen.getByTestId("blocked-count").textContent).toBe("2");
    expect(screen.getByTestId("pending-count").textContent).toBe("0");
    expect(ensureWake).not.toHaveBeenCalled();
  });

  it("新会话休眠态上传按序执行：唤醒 -> prepareConversation -> 迁移队列 -> 完成上传", async () => {
    const order: string[] = [];
    const ensureWake = vi.fn(async () => { order.push("wake"); });
    const prepareConversation = vi.fn(async () => {
      order.push("prepare");
      return makeDetail("prepared-cold-1");
    });
    const edit = vi.fn(async (intent) => {
      order.push(`upload:${intent.conversationId}:${intent.path}`);
      return { requestId: "r1", resourceId: "res1", phase: "completed", path: intent.path, updatedAt: "" } as never;
    });
    const uploadTransport: ComposerUploadTransport = {
      list: vi.fn(async () => ({ files: [] })),
      read: vi.fn(),
      edit,
    };

    const { user } = renderHarness({
      initialConversationId: "",
      ensureEnvironmentReady: ensureWake,
      prepareConversation,
      uploadTransport,
    });

    await user.click(screen.getByRole("button", { name: "粘贴第一个文件" }));

    await waitFor(() => expect(screen.getByTestId("conversation").textContent).toBe("prepared-cold-1"));
    const uploaded = await screen.findByLabelText("已上传的任务资料");
    expect(uploaded.textContent).toContain("notes.txt");
    expect(order).toEqual(["wake", "prepare", "upload:prepared-cold-1:notes.txt"]);
  });

  it("同名冲突支持覆盖与跳过；上传失败支持原地重试", async () => {
    const ensureWake = vi.fn(async () => undefined);
    let failFirstUpload = true;
    const edit = vi.fn(async (intent) => {
      if (failFirstUpload) {
        failFirstUpload = false;
        throw new ApiClientError(503, "chat.session_files_unavailable", "unavailable", null);
      }
      return { requestId: "r1", resourceId: "res1", phase: "completed", path: intent.path, updatedAt: "" } as never;
    });
    const list = vi
      .fn()
      .mockResolvedValueOnce({ files: [{ path: "notes.txt", name: "notes.txt", kind: "file" as const, size: 5, modifiedAt: "", text: true }] })
      .mockResolvedValue({ files: [] });
    const read = vi.fn(async () => ({
      revision: "rev-1",
      file: { path: "notes.txt", name: "notes.txt", kind: "file" as const, size: 5, modifiedAt: "", text: true },
      contentBase64: "",
      nextOffset: 1,
      eof: true,
    }));
    const uploadTransport: ComposerUploadTransport = { list, read, edit };

    const { user } = renderHarness({ ensureEnvironmentReady: ensureWake, uploadTransport });

    // 1. 触发同名冲突 -> 点「覆盖」 -> 遇到上传失败 -> 点「重试」 -> 成功
    await user.click(screen.getByRole("button", { name: "粘贴第一个文件" }));
    const pending = await screen.findByLabelText("待上传的任务资料");
    await waitFor(() => expect(pending.textContent).toContain("同名文件已存在"));
    expect(screen.getByTestId("blocked-count").textContent).toBe("1");

    await user.click(within(pending).getByRole("button", { name: "覆盖" }));
    await waitFor(() => expect(within(pending).getByRole("alert").textContent).toContain("云电脑文件服务不可用"));

    await user.click(within(pending).getByRole("button", { name: "重试" }));
    const uploaded = await screen.findByLabelText("已上传的任务资料");
    expect(uploaded.textContent).toContain("notes.txt");
    expect(edit).toHaveBeenLastCalledWith(expect.objectContaining({ path: "notes.txt", revision: "rev-1" }));
  });

  it("同名冲突点跳过会直接移除待传芯片", async () => {
    const ensureWake = vi.fn(async () => undefined);
    const list = vi.fn().mockResolvedValueOnce({ files: [{ path: "second.txt", name: "second.txt", kind: "file" as const, size: 5, modifiedAt: "", text: true }] });
    const read = vi.fn(async () => ({
      revision: "rev-2",
      file: { path: "second.txt", name: "second.txt", kind: "file" as const, size: 5, modifiedAt: "", text: true },
      contentBase64: "",
      nextOffset: 1,
      eof: true,
    }));
    const uploadTransport: ComposerUploadTransport = { list, read, edit: vi.fn() };

    const { user } = renderHarness({ ensureEnvironmentReady: ensureWake, uploadTransport });
    await user.click(screen.getByRole("button", { name: "粘贴第二个文件" }));
    const secondPending = await screen.findByLabelText("待上传的任务资料");
    await waitFor(() => expect(secondPending.textContent).toContain("同名文件已存在"));
    await user.click(within(secondPending).getByRole("button", { name: "跳过" }));
    await waitFor(() => expect(screen.queryByLabelText("待上传的任务资料")).toBeNull());
  });

  it("唤醒期间切换会话，晚到唤醒完成不污染新会话", async () => {
    let resolveWake!: () => void;
    const ensureWake = vi.fn(() => new Promise<void>((resolve) => { resolveWake = resolve; }));
    const edit = vi.fn();
    const uploadTransport: ComposerUploadTransport = {
      list: vi.fn(async () => ({ files: [] })),
      read: vi.fn(),
      edit,
    };

    const { user } = renderHarness({ ensureEnvironmentReady: ensureWake, uploadTransport });
    await user.click(screen.getByRole("button", { name: "粘贴第一个文件" }));
    await screen.findByLabelText("待上传的任务资料");

    await user.click(screen.getByRole("button", { name: "切换会话" }));
    expect(screen.getByTestId("conversation").textContent).toBe("conversation-2");
    expect(screen.queryByLabelText("待上传的任务资料")).toBeNull();

    await act(async () => {
      resolveWake();
    });
    expect(edit).not.toHaveBeenCalled();
    expect(screen.queryByLabelText("已上传的任务资料")).toBeNull();
  });
});
