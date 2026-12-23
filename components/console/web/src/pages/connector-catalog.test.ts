import { expect, it } from "vitest";
import { credentialStatus } from "./connector-catalog";
import { connectorMCPContent } from "./connector-types";
import type { MarketplaceAsset } from "../lib/types";

it("未读取成功的凭据不当作未连接，失效凭据单列需重授权", () => {
  expect(credentialStatus({ status: "pending" })).toBe("loading");
  expect(credentialStatus({ status: "error" })).toBe("unknown");
  expect(credentialStatus({ status: "success" })).toBe("disconnected");
  expect(credentialStatus({ status: "success" }, { configured: false, needsReauthorization: true })).toBe("reauthorize");
});

it("MCP 当前保存内容优先，存量资源无当前内容时读取旧快照", () => {
  const content = (url: string) => ({ mcpServers: { demo: { url, auth: { type: "none" } } } });
  const asset = { latestVersion: "2.1.0", releases: [{ version: "2.1.0", content: content("https://old.test") }], draft: { content: content("https://new.test") } } as MarketplaceAsset;
  expect(connectorMCPContent(asset)?.mcpServers.demo.url).toBe("https://new.test");
  expect(connectorMCPContent({ ...asset, draft: undefined })?.mcpServers.demo.url).toBe("https://old.test");
  expect(connectorMCPContent({ ...asset, draft: { ...asset.draft!, content: {} } })).toBeUndefined();
});
