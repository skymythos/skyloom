import { Link } from "react-router-dom";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { PageField, PageSection } from "../../components/product/page";
import { useI18n } from "../../components/use-i18n";
import type { RunStateLoad } from "../../lib/fusion-agents/contract";
import type { MessageKey } from "../../lib/i18n";

const STATUS_TEXT: Record<RunStateLoad["status"], MessageKey> = {
  loaded: "agents.runs.detail.stateLoaded",
  empty: "agents.runs.detail.stateEmpty",
  dropped_type: "agents.runs.detail.stateDroppedType",
  dropped_too_large: "agents.runs.detail.stateDroppedTooLarge",
};

/** 本次运行加载跨运行状态的结果；状态来自某次运行时，显示它的链接。 */
export function RunStateSource({ state }: { state: RunStateLoad }) {
  const { t } = useI18n();
  const href = useAgentsHref();
  return (
    <PageSection title={t("agents.runs.detail.state")}>
      <PageField label={t("agents.runs.detail.stateSource")} alignTop>
        {state.fromRunId && <Link to={href(`runs/${state.fromRunId}`)} className="font-mono text-xs text-primary underline-offset-4 hover:underline">{state.fromRunId}</Link>}
        <span className="block text-xs text-muted-foreground">{t(STATUS_TEXT[state.status])}</span>
      </PageField>
    </PageSection>
  );
}
