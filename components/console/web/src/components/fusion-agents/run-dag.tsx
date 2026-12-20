import { useMemo } from "react";
import type { RunDetail } from "../../lib/fusion-agents/contract";
import { useEnvironments } from "../../lib/fusion-agents/api-context";
import type { MessageKey } from "../../lib/i18n";
import { PageSection } from "../product/page";
import { useI18n } from "../use-i18n";
import { FlowCanvas, type StepStatus } from "./flow-canvas";

/** 运行详情中的步骤依赖图：复用只读的 FlowCanvas，节点颜色取自各步骤的运行状态。 */
export function RunDagSection({ run }: { run: RunDetail }) {
  const { t } = useI18n();
  const environments = useEnvironments().data ?? [];
  const statuses = useMemo(() => Object.fromEntries(run.steps.map((s): [string, StepStatus] => [s.id, { status: s.status, label: s.label as MessageKey }])), [run.steps]);
  if (run.flowSteps.length < 2) return null;
  return (
    <PageSection title={t("agents.runs.dag.title")}>
      <div role="group" aria-label={t("agents.runs.dag.label")} data-testid="run-dag">
        <FlowCanvas readOnly steps={run.flowSteps} environmentId={run.environmentId} environments={environments} statuses={statuses} />
      </div>
    </PageSection>
  );
}
