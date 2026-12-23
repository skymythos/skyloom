import type { Translator } from "./i18n";
import type { AuthIdentity, MarketplaceAsset } from "./types";

// 作者身份不随保存者或内部运行快照变化；名称缺失时不把 ID 当作姓名。
export function marketplacePublisher(t: Translator, asset: MarketplaceAsset, identity?: AuthIdentity) {
  if (asset.builtin) return { key: "builtin", label: t("catalog.marketplacePublisher.builtin") };
  const userId = asset.authorUserId;
  const displayName = asset.authorDisplayName;
  return {
    key: `user:${userId}`,
    label: displayName?.trim() || (identity?.userId === userId ? identity.displayName?.trim() : "") || t("catalog.marketplacePublisher.unknownUser"),
  };
}
