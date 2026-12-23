// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, expect, it } from "vitest";
import { MarketplaceMCPConnectionPage } from "./marketplace-mcp-detail-page";

afterEach(cleanup);
function Target() { const location = useLocation(); return <p>{location.pathname + location.search}</p>; }

it.each([["asset-1", "mcp:asset-1"], ["workspace_private:ws:mcp:legacy", "registry:workspace_private:ws:mcp:legacy"]])("旧 MCP 连接地址保留资源身份并移除版本和环境选择：%s", async (id, expected) => {
  const path = `/w/ws/connectors/mcp/${encodeURIComponent(id)}?version=1.0.0&environment=staging&environmentId=legacy&category=mcp`;
  render(<MemoryRouter initialEntries={[path]}><Routes><Route path="/w/:workspaceId/connectors/mcp/:capabilityId" element={<MarketplaceMCPConnectionPage />} /><Route path="/w/:workspaceId/connectors" element={<Target />} /></Routes></MemoryRouter>);
  const text = (await screen.findByText(/^\/w\/ws\/connectors\?/)).textContent!;
  const url = new URL(text, "https://console.example");
  expect(url.searchParams.get("connector")).toBe(expected);
  expect(url.searchParams.get("version")).toBeNull();
  expect(url.searchParams.get("environment")).toBeNull();
  expect(url.searchParams.get("environmentId")).toBeNull();
  expect(url.searchParams.get("category")).toBe("mcp");
});
