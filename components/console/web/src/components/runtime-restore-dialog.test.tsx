// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { RuntimeRestoreDialog } from "./runtime-restore-dialog";

const snapshots = [{ id: "snapshot-1", status: "ready" as const, manifestSha256: "a".repeat(64), createdAt: "2026-08-12T10:00:00Z", updatedAt: "2026-08-12T10:00:01Z", manifest: { version: 1, taskId: "task-1", runtimeGeneration: 1, executionGeneration: 3, createdAt: "2026-08-12T10:00:00Z", entries: [{ path: "runtime.tar", sha256: "b".repeat(64), size: 42, mode: 384 }] } }];

afterEach(cleanup);

describe("RuntimeRestoreDialog", () => {
  it("selects the latest Ready snapshot and requests a new Runtime", async () => {
    const user = userEvent.setup();
    const onRestore = vi.fn().mockResolvedValue(undefined);
    render(<RuntimeRestoreDialog open snapshots={snapshots} loading={false} submitting={false} onClose={vi.fn()} onRestore={onRestore} />);
    expect(screen.getByRole("dialog", { name: "从快照恢复" })).toBeTruthy();
    expect(screen.getByRole("radio", { name: "选择 最新快照" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.getByText("1 个文件")).toBeTruthy();
    expect(screen.queryByText(snapshots[0].manifestSha256)).toBeNull();
    await user.click(screen.getByRole("button", { name: "快照详情" }));
    expect(screen.getByText(snapshots[0].manifestSha256)).toBeTruthy();
    expect(screen.getByText("运行代次 1 · 执行代次 3")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "开始恢复" }));
    expect(onRestore).toHaveBeenCalledWith("snapshot-1");
  });

  it("explains the unavailable state and supports Escape", () => {
    const onClose = vi.fn();
    render(<RuntimeRestoreDialog open snapshots={[]} loading={false} submitting={false} onClose={onClose} onRestore={vi.fn()} />);
    expect(screen.getByText(/暂无可恢复的快照/)).toBeTruthy();
    expect(screen.getByRole("button", { name: "开始恢复" }).hasAttribute("disabled")).toBe(true);
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("supports selecting an older snapshot with the keyboard", async () => {
    const user = userEvent.setup();
    const onRestore = vi.fn().mockResolvedValue(undefined);
    render(<RuntimeRestoreDialog open snapshots={[...snapshots, { ...snapshots[0], id: "older", createdAt: "2026-08-11T10:00:00Z" }]} loading={false} submitting={false} onClose={vi.fn()} onRestore={onRestore} />);
    await user.click(screen.getByRole("radio", { name: "选择 最新快照" }));
    await user.keyboard("{ArrowDown>}");
    await waitFor(() => expect(screen.getAllByRole("radio")[1].getAttribute("aria-checked")).toBe("true"));
    await user.keyboard("{/ArrowDown}");
    await user.click(screen.getByRole("button", { name: "开始恢复" }));
    expect(onRestore).toHaveBeenCalledWith("older");
  });

  it("locks selection and closing while recovery is in progress", () => {
    const onClose = vi.fn();
    render(<RuntimeRestoreDialog open snapshots={snapshots} loading={false} submitting onClose={onClose} onRestore={vi.fn()} />);
    expect(screen.getByRole("dialog").getAttribute("aria-busy")).toBe("true");
    expect(screen.getByRole("radio").hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "正在恢复并校验" }).hasAttribute("disabled")).toBe(true);
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
  });
});
