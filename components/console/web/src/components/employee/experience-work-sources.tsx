import { EmployeeSourceChatLink } from "./employee-source-chat-link";
import { ExternalLink } from "lucide-react";
import { localizeColleague } from "../../lib/i18n/chat-colleague-projection";
import type { Translator } from "../../lib/i18n";
import type { EvidenceVersion } from "../../store/colleague-store";
import { ResourceActionLink } from "../resource-actions";
import { useI18n } from "../use-i18n";

function outcomeLabel(status: string, t: Translator) {
  if (status === "success" || status === "succeeded") return t("skybot.settings.outcomeSuccess");
  if (status === "failure" || status === "failed") return t("skybot.settings.outcomeFailure");
  if (status === "cancelled" || status === "canceled") return t("skybot.settings.outcomeCancelled");
  if (status === "correction") return t("skybot.settings.outcomeCorrection");
  return t("skybot.settings.outcomeUnknown");
}

/** 工作证据只在经验来源中展开，按证据 ID 去重，保留同一工作的不同执行尝试。 */
export function ExperienceWorkSources({ versions, workspaceId }: { versions: EvidenceVersion[]; workspaceId?: string }) {
  const { t, formatDateTime } = useI18n();
  const records = [...new Map(versions.flatMap(version => version.workRecords ?? []).map(record => [record.id, record])).values()];
  const reason = versions.map(version => localizeColleague(version, t)).find(version => version.reason)?.reason;
  return <section className="space-y-3" aria-label={t("skybot.settings.relatedWork")}>
    <h3 className="text-sm font-semibold">{t("skybot.settings.relatedWork")}</h3>
    {reason && <p role="status" className="text-xs text-muted-foreground">{reason}</p>}
    {!reason && records.length === 0 && <p className="text-xs text-muted-foreground">{t("skybot.settings.noReadableWorkEvidence")}</p>}
    {records.map(raw => {
      const record = localizeColleague(raw, t);
      return <article key={record.id} className="space-y-2 border-b border-border pb-3">
        <div className="flex flex-wrap items-center gap-2">
          <strong className="min-w-0 flex-1 break-all text-sm">{record.goal}</strong>
          <span className="text-xs text-muted-foreground">{outcomeLabel(record.status, t)}</span>
        </div>
        {record.deliveredAt && <p className="text-xs text-muted-foreground">
          {t("skybot.settings.capturedAt", { value1: formatDateTime(record.deliveredAt) })}
        </p>}
        {record.details.map((detail, index) => <p key={index} className="break-all text-xs text-muted-foreground">{detail}</p>)}
        {!record.sourceChat && <p className="text-xs text-muted-foreground">{t("employee.overview.sourceUnavailable")}</p>}
        {workspaceId && <EmployeeSourceChatLink source={record.sourceChat} workspaceId={workspaceId} />}
        {record.taskHref && <ResourceActionLink to={record.taskHref}>{t("chat.myAiPage.viewJobs")}</ResourceActionLink>}
        {(!record.sourceChat || !workspaceId) && record.href && record.href !== record.taskHref && <ResourceActionLink to={record.href}>
          <ExternalLink size={14} />{t("skybot.settings.viewSourceWork")}
        </ResourceActionLink>}
      </article>;
    })}
  </section>;
}
