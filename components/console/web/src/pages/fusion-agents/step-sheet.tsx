import { Play, Trash2, X } from "lucide-react";
import { useRef, type ReactNode } from "react";
import { PageFormField, PageSection } from "../../components/product/page";
import { InlineTrialWorkbench, TrialReopenBadge } from "../../components/fusion-agents/inline-trial-workbench";
import type { EditorTrialController } from "../../components/fusion-agents/use-editor-trial";
import { Button } from "../../components/ui/button";
import { Drawer, DrawerClose, DrawerContent, DrawerTitle } from "../../components/ui/drawer";
import { Input } from "../../components/ui/input";
import { SelectControl } from "../../components/ui/select";
import type { Capability, FlowDefinition, FlowStep, RunEnvironment } from "../../lib/fusion-agents/contract";
import { crossEnvironmentSources, environmentMissing, environmentOption, stepEnvironmentId } from "../../lib/fusion-agents/flow-rules";
import { useI18n } from "../../components/use-i18n";
import { GuideSuppressionProvider } from "../../components/user-guide/user-guide-provider";
import { StepPlaceFields, StepTaskFields } from "./step-fields";

/** 这一步在哪个环境运行。选项写明缺少的值与连接；输入来自其他环境时，说明数据会跨过环境边界。 */
function StepEnvironment({ step, flow, environments, catalog, onChange, aside }: { step: FlowStep; flow: FlowDefinition; environments: RunEnvironment[]; catalog: Capability[]; onChange: (patch: Partial<FlowStep>) => void; aside?: ReactNode }) {
  const { t } = useI18n();
  const envName = (id: string) => environments.find((e) => e.id === id)?.name ?? t("agents.steps.deletedEnv");
  const own = stepEnvironmentId(flow, step);
  const optional = flow.authoringVersion === 2;
  const sources = crossEnvironmentSources(flow, step);
  return (
    <PageFormField label={t("agents.term.environment")} aside={aside}>
      <SelectControl ariaLabel={t("agents.steps.stepEnv")} value={step.environmentId || (optional ? "inherit" : own)} placeholder={t("agents.steps.envPlaceholder")}
        options={[...(optional ? [{ value: "inherit", label: t("automation.managedAgent.inheritEnvironment") }] : []), ...environments.map((e) => environmentOption(e.id, e.name, environmentMissing([step], e, catalog), t))]}
        onChange={(v) => onChange({ environmentId: v === "inherit" || v === flow.environmentId ? null : v })} />
      {sources.map((s) => (
        <p key={s.id} className="text-xs text-warning">
          {t("agents.steps.crossEnvInput", { from: envName(stepEnvironmentId(flow, s)), step: s.name, to: envName(own) })}
        </p>
      ))}
    </PageFormField>
  );
}

type Props = { step: FlowStep | null; flow: FlowDefinition; environments: RunEnvironment[]; catalog: Capability[]; canRemove: boolean; onChange: (patch: Partial<FlowStep>) => void; onRemove: () => void; onClose: () => void; onAgentChange?: () => void; onAgentConfigure?: () => void; busy?: boolean; trial?: EditorTrialController; onUpdateStepTask?: (stepId: string, nextTask: string) => void };

/**
 * 多 Agent 的步骤配置：点击流程图上的步骤从右侧弹出。分“做什么”和“在哪运行”两组，字段和单 Agent 一样。
 * 关闭按钮、Esc、点击遮罩或“完成”都会关闭，回到流程图。
 */
export function StepSheet({ step, flow, environments, catalog, canRemove, onChange, onRemove, onClose, onAgentChange, onAgentConfigure, busy = false, trial, onUpdateStepTask }: Props) {
  const { t } = useI18n();
  const trialStepButtonRef = useRef<HTMLButtonElement>(null);
  const env = step ? (environments.find((e) => e.id === stepEnvironmentId(flow, step)) ?? environments.find((e) => e.id === flow.environmentId)) : undefined;
  const closeSheet = () => {
    if (trial && trial.phase !== "closed" && trial.scopeMode === "step" && !trial.running) {
      trial.closeWorkbench();
    }
    onClose();
  };
  return (
    <Drawer open={!!step} onOpenChange={(open) => { if (!open) closeSheet(); }}>
      {step && (env || flow.authoringVersion === 2) && (
        <DrawerContent
          aria-describedby={undefined}
          className="flex flex-col"
          onEscapeKeyDown={(event) => {
            if (trial && trial.phase !== "closed" && trial.scopeMode === "step") {
              event.preventDefault();
              if (!trial.running) {
                trialStepButtonRef.current?.focus();
                trial.closeWorkbench();
              }
            }
          }}
        >
          <header className="flex items-center gap-2 border-b border-border px-5 py-3">
            <DrawerTitle className="sr-only">{t("agents.steps.sheetTitle", { name: step.name })}</DrawerTitle>
            <Input disabled={busy} aria-label={t("agents.steps.stepName")} value={step.name} onChange={(e) => onChange({ name: e.target.value })}
              className="h-8 min-w-0 flex-1 border-transparent bg-transparent px-2 -ml-2 text-base font-semibold hover:border-border focus-visible:border-ring" />
            <DrawerClose asChild><Button variant="ghost" size="icon" aria-label={t("agents.action.close")}><X className="size-4" aria-hidden="true" /></Button></DrawerClose>
          </header>
          <GuideSuppressionProvider><fieldset disabled={busy} className="@container grid min-h-0 flex-1 content-start gap-8 overflow-y-auto px-5 pt-1 pb-6">
            <PageSection title={t("agents.flows.taskTitle")} className="border-t-0">
              <StepTaskFields
                key={`${step.id}-task`}
                flow={flow}
                step={step}
                steps={flow.steps}
                env={env}
                catalog={catalog}
                onChange={onChange}
                idPrefix={`step-${step.id}`}
                onAgentChange={onAgentChange}
                onAgentConfigure={onAgentConfigure}
                promptActions={trial && (
                  <>
                    <TrialReopenBadge controller={trial} />
                    <Button
                      ref={trialStepButtonRef}
                      type="button"
                      variant="outline"
                      size="xs"
                      disabled={busy || trial.running}
                      onClick={() => trial.openStepTrial(step.id)}
                    >
                      <Play className="size-3" aria-hidden="true" />
                      {t("automation.trial.runThisStep")}
                    </Button>
                  </>
                )}
                belowPrompt={trial && trial.scopeMode === "step" && (
                  <InlineTrialWorkbench
                    flow={flow}
                    step={step}
                    controller={trial}
                    returnFocusRef={trialStepButtonRef}
                    onUpdateStepTask={(id, nextTask) => onUpdateStepTask?.(id, nextTask)}
                  />
                )}
              />
            </PageSection>
            <PageSection title={t("agents.flows.placeTitle")}>
              {env ? <StepPlaceFields key={`${step.id}-place`} step={step} env={env} catalog={catalog}
                environmentRow={(editAction) => <StepEnvironment step={step} flow={flow} environments={environments} catalog={catalog} onChange={onChange} aside={editAction} />} />
                : <StepEnvironment step={step} flow={flow} environments={environments} catalog={catalog} onChange={onChange} />}
            </PageSection>
          </fieldset></GuideSuppressionProvider>
          <footer className="flex justify-between border-t border-border px-5 py-3">
            <Button variant="ghost" className="text-muted-foreground hover:text-destructive" disabled={busy || !canRemove} onClick={onRemove}><Trash2 className="size-3.5" aria-hidden="true" />{t("agents.steps.deleteStep")}</Button>
            <Button onClick={closeSheet}>{t("agents.steps.done")}</Button>
          </footer>
        </DrawerContent>
      )}
    </Drawer>
  );
}
