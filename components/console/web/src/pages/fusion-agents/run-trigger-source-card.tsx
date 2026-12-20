import { PageField, PageSection } from "../../components/product/page";
import { useI18n } from "../../components/use-i18n";
import type { RunTriggerSource } from "../../lib/fusion-agents/contract";
import { triggerSourceLabelKey } from "../../lib/fusion-agents/run-projection";
import type { MessageKey } from "../../lib/i18n";

/** 运行详情侧栏：触发来源（手动、API、定时、Webhook 等）。 */
export function RunTriggerSourceCard({ source }: { source: RunTriggerSource }) {
  const { t } = useI18n();
  const labelKey = triggerSourceLabelKey(source) as MessageKey;
  const showEventId = Boolean(source.eventId) && source.kind !== "manual" && source.kind !== "trial";
  return (
    <PageSection title={t("agents.runs.detail.triggerSource")}>
      <PageField label={t("agents.runs.list.source")}>
        <span className="text-sm font-semibold">{t(labelKey)}</span>
      </PageField>
      {source.kind === "api" && source.tokenId && (
        <PageField label={t("agents.runs.detail.triggerTokenId")}>
          <code className="font-mono text-xs text-foreground">{source.tokenId}</code>
        </PageField>
      )}
      {showEventId && (
        <PageField label={t("agents.runs.detail.triggerEventId")}>
          <code className="font-mono text-xs text-muted-foreground">{source.eventId}</code>
        </PageField>
      )}
    </PageSection>
  );
}
