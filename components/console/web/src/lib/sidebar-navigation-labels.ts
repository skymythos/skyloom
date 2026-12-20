import type { Translator } from "./i18n";
export function sidebarNavigationLabels(t: Translator) {
  return {
    waiting_input: t("chat.sidebar.waiting_input"),
    awaiting_approval: t("chat.sidebar.awaiting_approval"),
    review: t("chat.sidebar.review"),
    stopped: t("chat.sidebar.stopped"),
    unknown: t("chat.sidebar.unknown"),
    stale: t("chat.sidebar.stale"),
    more: t("chat.sidebar.more"),
    newDiscussion: t("chat.sidebar.newDiscussion"),
    close: t("chat.sidebar.close"),
    closeFailed: t("chat.sidebar.closeFailed"),
    retry: t("chat.sidebar.retry"),
    loadFailed: t("chat.sidebar.loadFailed"),
    loading: t("chat.sidebar.loading"),
    running: t("chat.sidebar.running"),
    queued: t("chat.sidebar.queued"),
    blocked: t("chat.sidebar.blocked"),
    failed: t("chat.sidebar.failed"),
    preparing: t("chat.sidebar.preparing"),
    user: t("chat.sidebar.user"),
    agent: t("chat.sidebar.agent"),
    settings: t("chat.sidebar.settings"),
  };
}
