import type { ChatProjectThread } from "../api/chat-projects";
import { useI18n } from "./use-i18n";

/** 只显示当前代次的持久业务证据；更新时间与心跳不能补齐进展。 */
export function ProjectThreadProgress({ thread }: { thread: ChatProjectThread }) {
  const { t } = useI18n();
  const progress = thread.overview?.progress;
  if (!progress?.summary) return null;
  const occurredAt = thread.overview?.lastProgressAt || progress.occurredAt;
  return <section aria-label={t("chat.threads.progressEvidence")} className="min-w-0 space-y-1 text-xs leading-6" data-slot="thread-business-progress">
    <p className="break-words">{progress.summary}</p>
    {occurredAt && <p className="text-2xs text-muted-foreground">{t("chat.threads.lastProgress")}: <time dateTime={occurredAt}>{occurredAt}</time></p>}
    {progress.sourceRef && <p className="break-all font-mono text-2xs text-muted-foreground">{t("chat.threads.progressSource")}: {progress.sourceRef}</p>}
  </section>;
}
