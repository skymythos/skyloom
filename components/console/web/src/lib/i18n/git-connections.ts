import type { MessageCatalog } from "../i18n-types";

export const gitConnectionMessages = {
  "git.connections.autoSelect": { "zh-CN": "选择仓库后自动使用对应站点的个人授权。", en: "Your repository selection determines which site authorization is used." },
  "git.connections.partialCatalog": { "zh-CN": "部分站点的仓库列表读取失败，已加载的仓库仍可选择。可刷新重试。", en: "Some repository lists failed to load. Loaded repositories remain available. Refresh to retry." },
  "git.connections.ambiguous": { "zh-CN": "该仓库匹配多个已授权账号，请在 Task 的仓库列表按名称选择账号。", en: "Multiple authorized accounts match this repository. Select the account by name in the Task repository list." },
  "git.settings.presets": { "zh-CN": "GitHub 和 GitLab.com 已内置。自建站点只需选择类型并填写实例地址，API 地址会自动生成。", en: "GitHub and GitLab.com are built in. For a self-hosted site, select its type and enter its URL. The API URL is filled automatically." },
  "git.settings.apiPreset": { "zh-CN": "API 地址按站点类型自动生成，仅在部署地址有差异时覆盖。", en: "The API URL is filled from the site type. Override it only when your deployment uses a different URL." },
} as const satisfies MessageCatalog;
