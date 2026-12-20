// @vitest-environment jsdom
import { act, cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import type { ChatConversationPreparationResource } from "../api/chat-conversation-preparation";
import { RepositoryPreparationDetails } from "./session-preparation-repository";

afterEach(cleanup);

it("同阶段原地刷新、未知百分比不写成零、切阶段保留上一阶段", async () => {
  const resource: ChatConversationPreparationResource = { id: "repositories/app", kind: "repository", name: "https://github.com/team/app.git", state: "running", progress: { id: "clone-1", path: "repositories/app", stage: "receiving" } };
  const view = render(<RepositoryPreparationDetails resource={resource} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "查看 team/app 的执行详情" }));
  const log = screen.getByRole("list", { name: "进度记录" });
  expect(within(log).getAllByRole("listitem")).toHaveLength(1);
  expect(within(log).getByText("Receiving objects...")).toBeTruthy();

  for (let percent = 0; percent < 45; percent++) {
    await act(async () => { view.rerender(<RepositoryPreparationDetails resource={{ ...resource, progress: { ...resource.progress!, percent } }} />); });
  }
  expect(within(log).getAllByRole("listitem")).toHaveLength(1);
  expect(within(log).queryByText(/Receiving objects:\s*0%/)).toBeNull();
  const receivingNode = within(log).getByText((_content, node) => node?.tagName === "SPAN" && node.textContent === "Receiving objects:  44%");
  expect(receivingNode.getAttribute("lang")).toBe("en");

  await act(async () => { view.rerender(<RepositoryPreparationDetails resource={{ ...resource, progress: { ...resource.progress!, stage: "checkout" } }} />); });
  expect(within(log).getAllByRole("listitem")).toHaveLength(2);
  expect(within(log).getByText("Updating files...")).toBeTruthy();
  expect(within(log).queryByText(/Updating files:\s*0%/)).toBeNull();
});

it("优先展示服务端 progress.lines，并在失败后保留前置阶段轨迹", async () => {
  const initialLines = [
    { stage: "connecting" as const, text: "Cloning into 'app'...", done: true, updatedAt: "2026-11-15T14:22:01Z" },
    { stage: "enumerating" as const, text: "remote: Enumerating objects: 14, done.", done: true, updatedAt: "2026-11-15T14:22:02Z" },
    { stage: "receiving" as const, text: "Receiving objects:  73% (1482/2031), 28.40 MiB | 12.10 MiB/s", percent: 73, done: false, updatedAt: "2026-11-15T14:22:03Z" },
  ];
  const resource: ChatConversationPreparationResource = {
    id: "repositories/app",
    kind: "repository",
    name: "https://github.com/team/app.git",
    state: "running",
    progress: { id: "clone-2", path: "repositories/app", stage: "receiving", percent: 73, lines: initialLines },
  };
  const view = render(<RepositoryPreparationDetails resource={resource} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "查看 team/app 的执行详情" }));
  const log = screen.getByRole("list", { name: "进度记录" });
  expect(within(log).getAllByRole("listitem")).toHaveLength(3);
  expect(within(log).getByText("Cloning into 'app'...").getAttribute("lang")).toBe("en");
  expect(within(log).getByText("Receiving objects: 73% (1482/2031), 28.40 MiB | 12.10 MiB/s")).toBeTruthy();

  await act(async () => {
    view.rerender(<RepositoryPreparationDetails resource={{ ...resource, state: "failed", errorCode: "network", progress: undefined }} />);
  });
  expect(within(log).getAllByRole("listitem")).toHaveLength(4);
  expect(within(log).getByText("Cloning into 'app'...")).toBeTruthy();
  expect(within(log).getByText(/失败|网络/)).toBeTruthy();
});

it("未知阶段使用通用状态并支持完成收尾行", async () => {
  const resource: ChatConversationPreparationResource = {
    id: "repositories/app",
    kind: "repository",
    name: "https://github.com/team/app.git",
    state: "running",
    progress: { id: "clone-3", path: "repositories/app", stage: "__proto__" as never, percent: 18 },
  };
  const view = render(<RepositoryPreparationDetails resource={resource} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "查看 team/app 的执行详情" }));
  const log = screen.getByRole("list", { name: "进度记录" });
  expect(within(log).getByText("准备中 18%")).toBeTruthy();

  await act(async () => {
    view.rerender(<RepositoryPreparationDetails resource={{ ...resource, state: "ready", progress: undefined }} />);
  });
  expect(within(log).getAllByRole("listitem")).toHaveLength(2);
  expect(within(log).getByText("Clone completed.").getAttribute("lang")).toBe("en");
});
