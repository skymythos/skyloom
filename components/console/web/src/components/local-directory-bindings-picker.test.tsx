// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as localConnectorApi from "../lib/local-connector-api";
import type { ChatLocalDirectoryBinding } from "../lib/types";
import { LocalDirectoryBindingsPicker } from "./local-directory-bindings-picker";

vi.mock("../lib/local-connector-api", async original => ({
  ...(await original<typeof localConnectorApi>()),
  getLocalConnectorStatus: vi.fn(),
}));

afterEach(cleanup);

const companionStatus: localConnectorApi.LocalConnectorStatus = {
  environmentTier: "companion",
  state: "online",
  paired: true,
  online: true,
  deviceName: "MacBook-Pro",
  os: "darwin",
  arch: "arm64",
  revision: 1,
  dispatchedDirectories: [
    { id: "ws-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" },
    { id: "ws-docs", path: "/Users/alice/Documents/notes", label: "notes" },
  ],
};

function mountPicker(initial: ChatLocalDirectoryBinding[] = [], wrapForm = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  function Host() {
    const [value, setValue] = useState<ChatLocalDirectoryBinding[]>(initial);
    const body = (
      <>
        <LocalDirectoryBindingsPicker value={value} onChange={setValue} />
        <output aria-label="本机目录选择结果">{JSON.stringify(value)}</output>
      </>
    );
    return wrapForm ? <form>{body}</form> : body;
  }
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <Host />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const currentSelected = () => JSON.parse(screen.getByLabelText("本机目录选择结果").textContent!) as ChatLocalDirectoryBinding[];

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(localConnectorApi.getLocalConnectorStatus).mockResolvedValue(companionStatus);
});

it("在 companion 模式下支持勾选与取消本机授权目录", async () => {
  mountPicker();
  const user = userEvent.setup();
  const loopCheckbox = await screen.findByRole("checkbox", { name: /LoopForge/ });
  expect(currentSelected()).toEqual([]);
  await user.click(loopCheckbox);
  expect(currentSelected()).toEqual([
    { id: "ws-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" },
  ]);
  await user.click(loopCheckbox);
  expect(currentSelected()).toEqual([]);
});

it("workstation 模式下若无历史绑定则不显示", async () => {
  vi.mocked(localConnectorApi.getLocalConnectorStatus).mockResolvedValue({
    ...companionStatus,
    environmentTier: "workstation",
    dispatchedDirectories: [],
  });
  mountPicker();
  await vi.waitFor(() => {
    expect(localConnectorApi.getLocalConnectorStatus).toHaveBeenCalledTimes(1);
  });
  expect(screen.queryByRole("group", { name: "本机授权目录" })).toBeNull();
});

it("历史绑定不在当前下发列表时显示提醒并允许取消", async () => {
  mountPicker([{ id: "stale", path: "/Users/alice/old-repo", label: "old-repo" }]);
  const user = userEvent.setup();
  await screen.findByText(/以下已绑定目录当前不在本机下发列表中/);
  const staleCheckbox = screen.getByRole("checkbox", { name: /old-repo/ });
  await user.click(staleCheckbox);
  expect(currentSelected()).toEqual([]);
});

it("在 form 内不将 Checkbox 包裹在 label 中，避免 Radix BubbleInput 触发两次切换", async () => {
  mountPicker([], true);
  const user = userEvent.setup();
  const loopCheckbox = await screen.findByRole("checkbox", { name: /LoopForge/ });
  expect(loopCheckbox.closest("label")).toBeNull();
  await user.click(loopCheckbox);
  expect(currentSelected()).toEqual([
    { id: "ws-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" },
  ]);
  await user.click(screen.getByText("LoopForge"));
  expect(currentSelected()).toEqual([]);
});
