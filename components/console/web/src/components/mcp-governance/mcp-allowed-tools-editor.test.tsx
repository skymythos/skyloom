// @vitest-environment jsdom

import { useState } from "react";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../console-preferences";
import { discoverMCPTools, MCPAssetError } from "../../lib/mcp-assets-api";
import { MCPAllowedToolsEditor, type MCPAllowedToolsItem } from "./mcp-allowed-tools-editor";

vi.mock("../../lib/mcp-assets-api", async (original) => ({
  ...(await original<typeof import("../../lib/mcp-assets-api")>()),
  discoverMCPTools: vi.fn(),
}));

const ITEMS: MCPAllowedToolsItem[] = [
  { key: "mcp/asset-1@1.0.0", label: "GitHub MCP", assetId: "asset-1", version: "1.0.0" },
  { key: "slack@1.0.0", label: "Slack Legacy" },
];

function Host({
  initial = {},
  onValueChange,
  inline = false,
}: {
  initial?: Record<string, string[]>;
  onValueChange?: (next: Record<string, string[]>) => void;
  inline?: boolean;
}) {
  const [client] = useState(() => new QueryClient());
  const [value, setValue] = useState<Record<string, string[]>>(initial);
  return (
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <MCPAllowedToolsEditor
          inline={inline}
          workspaceId="ws-1"
          items={ITEMS}
          value={value}
          onChange={(next) => {
            setValue(next);
            onValueChange?.(next);
          }}
        />
      </QueryClientProvider>
    </ConsolePreferencesProvider>
  );
}

describe("MCPAllowedToolsEditor", () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
  });

  it("inline 保留工具配置与计数，隐藏重复标题和资产名称", async () => {
    const user = userEvent.setup();
    const onValueChange = vi.fn();
    render(<Host inline initial={{ "slack@1.0.0": ["post_message"] }} onValueChange={onValueChange} />);
    expect(screen.queryByText("MCP 工具白名单裁剪")).toBeNull();
    expect(screen.queryByText("Slack Legacy")).toBeNull();
    await user.click(screen.getByRole("button", { name: "配置工具 Slack Legacy" }));
    await user.click(screen.getByRole("checkbox", { name: "post_message" }));
    expect(onValueChange).toHaveBeenLastCalledWith({ "slack@1.0.0": [] });
  });

  it("renders collapsed badges without calling discoverMCPTools on mount", () => {
    render(<Host initial={{ "slack@1.0.0": ["post_message"] }} />);
    expect(discoverMCPTools).not.toHaveBeenCalled();
    expect(screen.getByText("GitHub MCP")).toBeTruthy();
    expect(screen.getByText("全部工具")).toBeTruthy();
    expect(screen.getByText("Slack Legacy")).toBeTruthy();
    expect(screen.getByText("已选 1 个工具")).toBeTruthy();
  });

  it("lazy-discovers tools on expand and supports narrowing, deny-all, and reset", async () => {
    const user = userEvent.setup();
    vi.mocked(discoverMCPTools).mockResolvedValueOnce({
      version: "1.0.0",
      tools: [
        { name: "get_issue", description: "Read an issue", inputSchema: {} },
        { name: "create_issue", description: "Create an issue", inputSchema: {} },
      ],
    });
    const onValueChange = vi.fn();
    render(<Host onValueChange={onValueChange} />);

    expect(discoverMCPTools).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "裁剪工具 GitHub MCP" }));

    await waitFor(() => {
      expect(discoverMCPTools).toHaveBeenCalledTimes(1);
      expect(screen.getByRole("checkbox", { name: "get_issue" })).toBeTruthy();
    });

    // Unchecking one tool when currently unrestricted creates a whitelist of the remaining tools.
    await user.click(screen.getByRole("checkbox", { name: "create_issue" }));
    expect(onValueChange).toHaveBeenLastCalledWith({ "mcp/asset-1@1.0.0": ["get_issue"] });
    expect(screen.getByText("已选 1 个工具")).toBeTruthy();

    // Deny all sets explicit empty slice [].
    await user.click(screen.getByRole("button", { name: "禁用全部工具" }));
    expect(onValueChange).toHaveBeenLastCalledWith({ "mcp/asset-1@1.0.0": [] });
    expect(screen.getByText("已禁用全部")).toBeTruthy();

    // Allow all clears key.
    await user.click(screen.getByRole("button", { name: "允许全部工具" }));
    expect(onValueChange).toHaveBeenLastCalledWith({});
    expect(screen.getAllByText("全部工具").length).toBe(2);
  });

  it("supports manual tool entry with validation", async () => {
    const user = userEvent.setup();
    const onValueChange = vi.fn();
    render(<Host onValueChange={onValueChange} />);

    await user.click(screen.getByRole("button", { name: "裁剪工具 Slack Legacy" }));
    expect(discoverMCPTools).not.toHaveBeenCalled();

    const input = screen.getByRole("textbox", { name: "输入工具名（如 get_issue）" });
    await user.type(input, "bad tool");
    await user.click(screen.getByRole("button", { name: "添加" }));
    expect(screen.getByText(/工具名仅允许字母/)).toBeTruthy();

    await user.clear(input);
    await user.type(input, "post_message");
    await user.click(screen.getByRole("button", { name: "添加" }));
    expect(onValueChange).toHaveBeenLastCalledWith({ "slack@1.0.0": ["post_message"] });
  });

  it("shows discovery failure detail and allows retrying", async () => {
    const user = userEvent.setup();
    vi.mocked(discoverMCPTools)
      .mockRejectedValueOnce(new MCPAssetError("marketplace.mcp.upstream_timeout", "timeout"))
      .mockResolvedValueOnce({ version: "1.0.0", tools: [{ name: "get_issue", description: "", inputSchema: {} }] });
    render(<Host />);

    await user.click(screen.getByRole("button", { name: "裁剪工具 GitHub MCP" }));
    await waitFor(() => expect(screen.getByText(/超时/)).toBeTruthy());

    await user.click(screen.getByRole("button", { name: "重新获取" }));
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "get_issue" })).toBeTruthy());
  });
});
