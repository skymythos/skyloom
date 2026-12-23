import { expect, it } from "vitest";
import { translate } from "./i18n";
import type { MarketplaceAsset } from "./types";
import { marketplacePublisher } from "./marketplace-publisher";

const asset: MarketplaceAsset = {
  id: "builtin-mcp", kind: "mcp", name: "platform", displayName: "platform-tools", scope: "public", status: "active",
  authorUserId: "system", builtin: true, maintainerUserIds: [], releases: [], revision: 1, tagRevision: 0,
  createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z",
};

it("keeps the resource author when another maintainer saves an internal snapshot", () => {
  const maintained: MarketplaceAsset = {
    ...asset, builtin: false, authorUserId: "creator", authorDisplayName: "Original author", latestVersion: "current",
    releases: [{
      id: "snapshot", assetId: asset.id, version: "current", scope: "public", content: {}, digest: "sha256:snapshot", notes: "",
      publishedBy: "maintainer", publishedByDisplayName: "Another maintainer", publishedAt: asset.updatedAt,
    }],
  };
  expect(marketplacePublisher(translate.bind(null, "en"), maintained)).toEqual({ key: "user:creator", label: "Original author" });
});

it("does not expose an author ID as a display name", () => {
  expect(marketplacePublisher(translate.bind(null, "en"), { ...asset, builtin: false, authorUserId: "opaque-id" }))
    .toEqual({ key: "user:opaque-id", label: "Unknown user" });
});

it("uses one stable platform publisher for built-in assets in both locales", () => {
  expect(marketplacePublisher(translate.bind(null, "zh-CN"), asset)).toEqual({ key: "builtin", label: "系统" });
  expect(marketplacePublisher(translate.bind(null, "en"), asset)).toEqual({ key: "builtin", label: "System" });
});
