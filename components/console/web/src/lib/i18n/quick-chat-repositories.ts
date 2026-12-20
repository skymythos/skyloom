import type { MessageCatalog } from "../i18n-types";

export const quickChatRepositoryMessages = {
  "chat.quickRepositories.link": { "zh-CN": "关联代码仓库", en: "Link repositories" },
  "chat.quickRepositories.selected": { "zh-CN": "已关联 {{count}} 个仓库", en: "{{count}} repositories linked" },
  "chat.quickRepositories.search": { "zh-CN": "搜索代码仓库", en: "Search repositories" },
  "chat.quickRepositories.empty": { "zh-CN": "暂无已授权的可选仓库，可在更多配置中管理连接或输入仓库 URL。", en: "No authorized repositories are available. Manage connections or enter a repository URL in more settings." },
  "chat.quickRepositories.noMatches": { "zh-CN": "没有匹配的仓库。", en: "No matching repositories." },
  "chat.quickRepositories.clear": { "zh-CN": "不关联仓库", en: "Continue without repositories" },
  "chat.quickRepositories.more": { "zh-CN": "更多配置", en: "More settings" },
  "chat.quickRepositories.settings": { "zh-CN": "更多仓库配置", en: "Repository settings" },
  "chat.quickRepositories.failed": { "zh-CN": "部分仓库列表读取失败，请重试，或在更多配置中输入完整 URL。", en: "Some repository lists failed to load. Retry or enter a full URL in more settings." },
  "chat.quickRepositories.invalid": { "zh-CN": "已关联仓库不可用或配置不完整，请检查更多配置，或取消关联。", en: "A linked repository is unavailable or incomplete. Review more settings or unlink it." },
  "chat.quickRepositories.selectedLocal": { "zh-CN": "已关联 {{count}} 个本机目录", en: "{{count}} local folders linked" },
  "chat.quickRepositories.selectedMixed": { "zh-CN": "已关联 {{repos}} 个仓库 / {{local}} 个本机目录", en: "{{repos}} repos / {{local}} local folders linked" },
  "chat.quickRepositories.localDefaultHint": { "zh-CN": "轻量云电脑已自动识别本机授权目录，不勾选也可直接提问；勾选后将优先限定到所选目录。", en: "Companion mode automatically detects authorized local folders; selecting specific folders scopes this chat to them." },
  "chat.localDirectories.title": { "zh-CN": "本机授权目录", en: "Authorized local folders" },
  "chat.localDirectories.manage": { "zh-CN": "选择或管理目录", en: "Choose or manage folders" },
  "chat.localDirectories.refresh": { "zh-CN": "刷新本机目录", en: "Refresh local folders" },
  "chat.localDirectories.empty": { "zh-CN": "尚未下发本机目录，点击右上角可配对或在电脑上选择工程目录。", en: "No local folders authorized yet. Click above to pair or choose a folder on your computer." },
  "chat.localDirectories.unavailableSaved": { "zh-CN": "以下已绑定目录当前不在本机下发列表中（取消勾选并保存可移除）：", en: "These bound folders are not currently dispatched on this machine (uncheck to remove):" },
  "chat.localDirectories.boundReadOnly": { "zh-CN": "本机目录：{{label}}", en: "Local folder: {{label}}" },
} as const satisfies MessageCatalog;
