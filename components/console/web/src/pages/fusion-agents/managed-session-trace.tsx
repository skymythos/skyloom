import { ExternalLink, GitBranch } from "lucide-react";
import { Link } from "react-router-dom";
import type { AutopilotSession } from "../../api/generated/models";
import { compact } from "../../components/observability/analytics";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { activeEdition } from "../../edition";
import { formatDuration } from "../../lib/format";

/** Managed Agent Session 的 Trace 视图（EE 展示内置 Span 瀑布流，CE 展示 OTel TraceID 与用量摘要）。 */
export function ManagedSessionTrace({
  workspaceId,
  session,
}: {
  workspaceId: string;
  session: AutopilotSession;
}) {
  const { t } = useI18n();
  const inputTokens = session.inputTokens ?? 0;
  const outputTokens = session.outputTokens ?? 0;
  const cacheReadTokens = session.cacheReadTokens ?? 0;
  const cacheWriteTokens = session.cacheWriteTokens ?? 0;

  const renderSummaryCard = (runHref?: string) => (
    <div className="grid gap-3 rounded-lg border border-border bg-surface-subtle p-4 text-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 font-semibold text-foreground">
          <GitBranch className="size-4 text-muted-foreground" aria-hidden="true" />
          <span>{t("autopilot.sessionDetail.traceUnavailable")}</span>
        </div>
        {runHref && (
          <Button asChild variant="outline" size="sm">
            <Link to={runHref}>
              <ExternalLink className="size-3.5" aria-hidden="true" />
              {t("autopilot.sessionDetail.traceOpenRun")}
            </Link>
          </Button>
        )}
      </div>
      <p className="text-muted-foreground">
        {session.traceId
          ? t("autopilot.sessionDetail.traceFallbackSummary", { traceId: session.traceId })
          : t("autopilot.sessionDetail.traceNoId")}
      </p>
      <dl className="grid gap-3 pt-2 border-t border-border grid-cols-2 @xl:grid-cols-4">
        <div>
          <dt className="text-muted-foreground">{t("autopilot.sessionDetail.traceInputOutput")}</dt>
          <dd className="mt-0.5 font-mono font-semibold tabular-nums">
            {compact(inputTokens)} / {compact(outputTokens)}
          </dd>
        </div>
        <div>
          <dt className="text-muted-foreground">{t("autopilot.sessionDetail.traceCacheReadWrite")}</dt>
          <dd className="mt-0.5 font-mono font-semibold tabular-nums">
            {compact(cacheReadTokens)} / {compact(cacheWriteTokens)}
          </dd>
        </div>
        <div>
          <dt className="text-muted-foreground">{t("autopilot.sessionDetail.metricDuration")}</dt>
          <dd className="mt-0.5 font-mono font-semibold tabular-nums">
            {formatDuration(session.activeElapsedMs, { zeroAsDash: true, minuteFormat: "decimal" })}
          </dd>
        </div>
        <div>
          <dt className="text-muted-foreground">{t("autopilot.sessionDetail.metricModel")}</dt>
          <dd className="mt-0.5 font-mono font-semibold truncate">
            {session.model || "—"}
          </dd>
        </div>
      </dl>
    </div>
  );

  return activeEdition().renderManagedSessionTrace({
    workspaceId,
    session,
    fallback: renderSummaryCard,
  });
}
