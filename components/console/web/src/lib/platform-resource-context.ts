import type { AssistantMessageContext } from "./assistant-message-context";
import type { PlatformResourceDraft } from "./platform-resource-draft";
import type { Translator } from "./i18n";

/** 本轮捕获草稿快照；页面上下文是用户输入，不能用作已发布能力或授权凭据。 */
export function platformResourceContext(draft: PlatformResourceDraft | undefined, t: Translator): AssistantMessageContext | undefined {
  if (!draft || draft.status !== "editing") return;
  return {
    title: t("chat.platformAssistant.name"), feature: "marketplace",
    page: {
      pageId: "skybot.resource-authoring", title: t("chat.platformAssistant.name"), feature: "marketplace",
      description: t("chat.resource.contextDescription"), suggestions: [], help: [], resources: [], links: [],
      view: { resourceDraft: JSON.stringify({ draftId: draft.draftId, resourceKind: draft.resourceKind, revision: draft.revision, scope: draft.scope, source: draft.source, parentDraftId: draft.parentDraftId }) },
    },
  };
}
