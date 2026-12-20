import { PageField, PageSection } from "../../components/product/page";
import { useI18n } from "../../components/use-i18n";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { parseStateSource } from "../../lib/fusion-agents/flow-rules";

/** 跨运行状态：只读显示来源步骤输出和目标参数。没有绑定时不显示。 */
export function FlowStateSection({ flow }: { flow: FlowDefinition }) {
  const { t } = useI18n();
  const binding = flow.stateBinding;
  if (!binding) return null;
  const source = parseStateSource(binding.from);
  const step = flow.steps.find((s) => s.id === source?.stepId);
  const label = source ? `${step?.name ?? source.stepId} · ${source.output}` : binding.from;
  return (
    <PageSection title={t("agents.flows.stateTitle")} description={t("agents.flows.stateHint")}>
      <PageField label={t("agents.flows.stateSource")}><code className="font-mono text-xs break-all">{label}</code></PageField>
      <PageField label={t("agents.flows.stateTarget")}><code className="font-mono text-xs break-all">{binding.input}</code></PageField>
    </PageSection>
  );
}
