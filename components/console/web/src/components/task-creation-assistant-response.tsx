import { useEffect, useRef } from "react";
import { authoringCandidate } from "../lib/assistant-authoring";
import { assistantTurnContext } from "../lib/assistant-message-context";
import type { ChatConversationDetail } from "../lib/types";
import type { TaskCreationBinding } from "./task-creation-context";
import { useI18n } from "./use-i18n";

/** 只消费当前草稿的成功轮次，表单与提交留在左侧唯一工作台。 */
export function TaskCreationAssistantResponse({ binding, detail, silent = false }: { binding: TaskCreationBinding; detail?: ChatConversationDetail; silent?: boolean }) {
  const { t } = useI18n();
  const handled = useRef(new Set<string>());
  useEffect(() => {
    const turn = detail?.turns?.at(-1);
    const candidate = authoringCandidate(detail, { allowPreamble: binding.kind === "automation" });
    if (!turn || candidate === undefined || handled.current.has(turn.id)) return;
    const context = assistantTurnContext(detail, turn.id);
    if (context?.authoring?.requestId !== binding.id || context.page?.view.creationDraftId !== binding.id) return;
    const revision = Number(context.page.view.creationRevision);
    if (!Number.isSafeInteger(revision) || revision < 0) return;
    handled.current.add(turn.id);
    binding.receive(candidate, revision, turn.id);
  }, [binding, detail]);
  if (silent) return null;
  return <p className="shrink-0 border-b border-border px-4 py-3 text-xs leading-5 text-muted-foreground">{t("taskCreation.review")}</p>;
}
