import { ChevronRight, TriangleAlert } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { DegradedHint, isDegraded } from "../../components/fusion-agents/degraded-hint";
import { FlowCanvas } from "../../components/fusion-agents/flow-canvas";
import { InlineTrialWorkbench } from "../../components/fusion-agents/inline-trial-workbench";
import { canvasTrialStatuses } from "../../components/fusion-agents/trial-workbench-state";
import type { EditorTrialController } from "../../components/fusion-agents/use-editor-trial";
import { PageDisclosureSection, PageFormField, PageFormGrid, PageSection } from "../../components/product/page";
import { SectionQuestionGuideButton } from "../../components/user-guide/user-guide-provider";
import { CodeBlock } from "../../components/fusion-agents/primitives";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "../../components/ui/alert";
import { Skeleton } from "../../components/ui/skeleton";
import { FlowRepositories } from "./flow-repositories";
import { Input } from "../../components/ui/input";
import { Button } from "../../components/ui/button";
import { SelectControl } from "../../components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { DisclosureRoot, DisclosureTrigger, DisclosureContent } from "../../components/ui/disclosure";
import { useI18n } from "../../components/use-i18n";
import type { Capability, FlowDefinition, FlowStep, RunEnvironment, Trigger, UnsupportedTrigger } from "../../lib/fusion-agents/contract";
import { useConcurrencySettings, useFlowTrigger, type useDeliveryTargets } from "../../lib/fusion-agents/api-context";
import { useSaveEnvironment } from "../../lib/fusion-agents/mutations";
import { environmentMissing, environmentOption, webhookCommand } from "../../lib/fusion-agents/flow-rules";
import { newSchedule } from "../../lib/fusion-agents/schedule";
import { formatTranslatedError } from "../../lib/i18n-errors";
import { classifyError } from "../../lib/query-feedback";
import { EventTriggerFields } from "./event-trigger-fields";
import { githubRepositoryName } from "../../lib/fusion-agents/event-rules";
import type { GitRemoteRepository } from "../../lib/types";
import { ScheduleFields } from "./schedule-fields";
import { StepPlaceFields, StepTaskFields } from "./step-fields";
import { FlowConcurrencyField, RunLimitField } from "./flow-limit-fields";
import { validFlowPolicy } from "../../lib/fusion-agents/flow-rules";
import { ApiSection } from "./flow-api-section";

type Update = (patch: Partial<FlowDefinition>) => void;

function InlineCreateDefaultEnvButton({ onCreated }: { onCreated: (environmentId: string) => void }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const saveEnvironment = useSaveEnvironment(false);
  const [createError, setCreateError] = useState<unknown>(null);

  const createDefault = async () => {
    setCreateError(null);
    try {
      const created = await saveEnvironment.mutateAsync({
        id: null,
        input: {
          name: t("agents.flows.envMissing.defaultName"),
          description: t("agents.flows.envMissing.defaultDescription"),
          capabilities: [],
          variables: [],
          values: [],
          assetValues: [],
        },
      });
      await queryClient.invalidateQueries({ queryKey: ["fusion-agents"], predicate: ({ queryKey }) => queryKey[2] === "environments" });
      onCreated(created.id);
    } catch (error) {
      setCreateError(error);
    }
  };

  return (
    <div className="grid gap-1">
      <Button type="button" variant="outline" size="sm" disabled={saveEnvironment.isPending} onClick={() => void createDefault()}>
        {t(saveEnvironment.isPending ? "agents.flows.envMissing.creatingDefault" : "agents.flows.envMissing.createDefault")}
      </Button>
      {Boolean(createError) && <p role="alert" className="text-xs text-destructive">{formatTranslatedError(t, createError)}</p>}
    </div>
  );
}

/** 流程默认环境：单 Agent 直接使用，多 Agent 中未显式指定环境的步骤继承它。 */
function FlowEnvironmentRow({ flow, environments, catalog, update, aside }: { flow: FlowDefinition; environments: RunEnvironment[]; catalog: Capability[]; update: Update; aside?: ReactNode }) {
  const { t } = useI18n();
  const label = t(flow.mode === "multi" ? "automation.authoring.defaultEnvironment" : "agents.term.environment");
  const optional = flow.authoringVersion === 2;
  const inheritedSteps = flow.mode === "multi" ? flow.steps.filter(step => !step.environmentId) : flow.steps;
  return (
    <PageFormField label={label} aside={aside} hint={t("agents.flows.environmentHint")}>
      <div className="flex flex-wrap items-center gap-2">
        <div className="min-w-0 flex-1">
          <SelectControl ariaLabel={label} value={flow.environmentId || (optional ? "none" : "")} placeholder={t("agents.flows.chooseEnvironment")} options={[...(optional ? [{ value: "none", label: t("automation.managedAgent.inheritEnvironment") }] : []), ...environments.map((e) => environmentOption(e.id, e.name, environmentMissing(inheritedSteps, e, catalog), t))]} onChange={(environmentId) => update({ environmentId: environmentId === "none" ? "" : environmentId })} />
        </div>
        {environments.length === 0 && <InlineCreateDefaultEnvButton onCreated={(environmentId) => update({ environmentId })} />}
      </div>
      {flow.mode === "multi" && <p className="text-xs text-muted-foreground">{t("automation.authoring.environmentInheritance")}</p>}
    </PageFormField>
  );
}

type SectionProps = { flow: FlowDefinition; env?: RunEnvironment; environments: RunEnvironment[]; catalog: Capability[]; update: Update };

function setFirstStep(flow: FlowDefinition, update: Update) {
  return (patch: Partial<FlowStep>) => update({ steps: flow.steps.map((s, i) => (i === 0 ? { ...s, ...patch } : s)) });
}

/** 多 Agent 的节点配置从画布右侧打开。 */
export function TaskSection({ flow, env, environments, catalog, update, onMode, selectedId, onSelect, onAddStep, onAgentChange, onAgentConfigure, trial, headerTrialButtonRef, onUpdateStepTask }: SectionProps & { onMode: (mode: string) => void; selectedId: string | null; onSelect: (id: string | null) => void; onAddStep: () => void; onAgentChange?: () => void; onAgentConfigure?: () => void; trial?: EditorTrialController; headerTrialButtonRef?: RefObject<HTMLButtonElement | null>; onUpdateStepTask?: (stepId: string, nextTask: string) => void }) {
  const { t } = useI18n();
  const first = flow.steps[0];
  const mode = (
    <Tabs value={flow.mode} onValueChange={onMode}><TabsList aria-label={t("agents.flows.mode")}><TabsTrigger value="single">{t("agents.flows.modeSingle")}</TabsTrigger><TabsTrigger value="multi">{t("agents.flows.modeMulti")}</TabsTrigger></TabsList></Tabs>
  );
  const statuses = flow.mode === "multi" && trial
    ? canvasTrialStatuses(flow, trial.stepTrialCache, trial.runQuery.data?.steps, trial.running)
    : undefined;
  return (
    <PageSection sectionId="flow-task" title={t("agents.flows.taskTitle")} titleAside={<SectionQuestionGuideButton sectionId="flow-task" />} actions={mode}>
      <PageFormGrid>{flow.mode === "multi"
        ? (
          <>
            <FlowCanvas steps={flow.steps} authoringVersion={flow.authoringVersion} environmentId={flow.environmentId} environments={environments} catalog={catalog} selectedId={selectedId} statuses={statuses}
              onOpen={onSelect} onClear={() => onSelect(null)} onAdd={onAddStep} onChange={(steps) => update({ steps })} />
            {trial && trial.scopeMode === "full" && (
              <InlineTrialWorkbench
                flow={flow}
                step={first}
                controller={trial}
                returnFocusRef={headerTrialButtonRef}
                onUpdateStepTask={(id, nextTask) => onUpdateStepTask?.(id, nextTask)}
              />
            )}
          </>
        )
        : (
          <StepTaskFields
            key={first.id}
            flow={flow}
            step={first}
            steps={flow.steps}
            env={env}
            catalog={catalog}
            onChange={setFirstStep(flow, update)}
            idPrefix="single"
            onAgentChange={onAgentChange}
            onAgentConfigure={onAgentConfigure}
            belowPrompt={trial && (
              <InlineTrialWorkbench
                flow={flow}
                step={first}
                controller={trial}
                returnFocusRef={headerTrialButtonRef}
                onUpdateStepTask={(id, nextTask) => onUpdateStepTask?.(id, nextTask)}
              />
            )}
          />
        )}
      </PageFormGrid>
    </PageSection>
  );
}

/** 默认环境属于流程，多 Agent 可在节点中覆盖；变量在环境内维护。 */
export function PlaceSection({ flow, env, environments, catalog, update }: SectionProps) {
  const { t } = useI18n();
  const first = flow.steps[0];
  return (
    <PageSection sectionId="flow-place" title={t("agents.flows.placeTitle")} titleAside={<SectionQuestionGuideButton sectionId="flow-place" />}>
      {flow.mode === "multi" || !env
        ? <FlowEnvironmentRow flow={flow} environments={environments} catalog={catalog} update={update} />
        : <StepPlaceFields key={first.id} step={first} env={env} catalog={catalog}
          environmentRow={(editAction) => <FlowEnvironmentRow flow={flow} environments={environments} catalog={catalog} update={update} aside={editAction} />} />}
      <FlowRepositories flow={flow} update={update} />
    </PageSection>
  );
}

/** 已保存的运行快照使用 Webhook 时显示地址，否则提示完善配置并保存。 */
function WebhookUrl({ trigger, published, url }: { trigger: ReturnType<typeof useFlowTrigger>; published: boolean; url?: string }) {
  const { t } = useI18n();
  const failed = !url && published && isDegraded(trigger) && classifyError(trigger.error) !== "notFound";
  return <>
    <DegradedHint active={failed} message={t("agents.flows.webhookLoadFailed")} onRetry={() => void trigger.refetch()} />
    {!failed && <WebhookUrlValue loading={published && trigger.isPending} url={url} />}
  </>;
}

function WebhookUrlValue({ loading, url }: { loading: boolean; url?: string }) {
  const { t } = useI18n();
  if (url) return <code className="font-mono text-xs break-all">{url}</code>;
  if (loading) return <Skeleton className="h-4 w-64" />;
  return <p className="text-xs text-muted-foreground">{t("template.lifecycle.webhookHint")}</p>;
}

/** 签名密钥只返回给工作区管理员。没有密钥时只说明原因，不显示任何值。 */
function SigningSecret({ secret }: { secret?: string }) {
  const { t } = useI18n();
  const [reveal, setReveal] = useState(false);
  if (!secret) return <p className="text-xs text-muted-foreground">{t("agents.flows.secretAdminOnly")}</p>;
  return (
    <span className="flex items-center gap-2">
      <code className="font-mono text-xs break-all">{reveal ? secret : "••••••••"}</code>
      <Button size="sm" variant="ghost" onClick={() => setReveal(!reveal)}>{t(reveal ? "agents.flows.hide" : "agents.flows.show")}</Button>
    </span>
  );
}

/** 地址和签名密钥来自已保存的运行快照；配置尚未形成可运行快照时不读取。 */
function WebhookRows({ flow }: { flow: FlowDefinition }) {
  const { t } = useI18n();
  const published = flow.publishedRevision !== null;
  const trigger = useFlowTrigger(flow.id, published);
  const url = trigger.data?.kind === "webhook" ? trigger.data.webhookUrl : undefined;
  return (
    <>
      <PageFormField label={t("agents.flows.webhookUrl")}><WebhookUrl trigger={trigger} published={published} url={url} /></PageFormField>
      {url && <PageFormField label={t("agents.flows.signingSecret")}><SigningSecret secret={trigger.data?.secret} /></PageFormField>}
      <PageFormField label={t("agents.flows.example")}><CodeBlock label={t("agents.flows.webhookExample")} code={webhookCommand(flow, url)} /></PageFormField>
    </>
  );
}

/**
 * 结果去向只能从已知群、自己的私聊和有名字的成员里选。已失效的去向保留为一个不含 ID 的选项。
 * 读取失败时这一行仍然显示，说明读取失败并给出重试。
 */
export function DeliverRow({ flow, update, issue, targetsQuery }: { flow: FlowDefinition; update: Update; issue?: string; targetsQuery: ReturnType<typeof useDeliveryTargets> }) {
  const { t } = useI18n();
  const label = t("agents.term.sendResultsTo");
  if (isDegraded(targetsQuery)) return <PageFormField label={label}><DegradedHint active message={t("agents.degraded.groups")} onRetry={() => void targetsQuery.refetch()} /></PageFormField>;
  if (!targetsQuery.data) return null;
  const current = flow.deliverTo;
  const options = deliveryOptions(targetsQuery.data, current, t);
  return (
    <PageFormField label={label}>
      <SelectControl ariaLabel={label} value={current ?? "none"} placeholder={t("agents.flows.dontSend")} options={options} onChange={(v) => update({ deliverTo: v === "none" ? null : v })} />
      <p className="text-xs text-muted-foreground">{t("automation.authoring.conversationHint")}</p>
      {issue && <p role="alert" className="text-xs text-destructive">{issue}</p>}
    </PageFormField>
  );
}

function deliveryOptions(targets: { kind: string; label: string; value: string }[], current: string | null, t: (key: "agents.flows.dontSend" | "agents.flows.directChat" | "agents.flows.platformDirect" | "agents.flows.unlinkedTarget") => string) {
  const options = [{ value: "none", label: t("agents.flows.dontSend") }, ...targets.map((target) => ({
    value: target.value,
    label: target.kind === "platformDirect" ? t("agents.flows.platformDirect") : target.kind === "direct" ? t("agents.flows.directChat") : target.label,
  }))];
  if (current && !options.some((option) => option.value === current)) options.push({ value: current, label: t("agents.flows.unlinkedTarget") });
  return options;
}

/** 旧 Webhook 流程：弃用提示、只读的旧入口信息，以及改用 API 触发的按钮。 */
function WebhookDeprecated({ flow, update }: { flow: FlowDefinition; update: Update }) {
  const { t } = useI18n();
  return (
    <PageFormGrid>
      <Alert variant="warning">
        <TriangleAlert aria-hidden="true" />
        <AlertTitle>{t("agents.flows.webhookDeprecatedTitle")}</AlertTitle>
        <AlertDescription>{t("agents.flows.webhookDeprecatedBody")}</AlertDescription>
        <AlertAction><Button size="sm" variant="outline" onClick={() => update({ trigger: { kind: "manual" } })}>{t("agents.flows.useApiTrigger")}</Button></AlertAction>
      </Alert>
      <WebhookRows flow={flow} />
    </PageFormGrid>
  );
}

/** 服务端的触发方式当前版本不认识：说明保存时原样保留，不误导成手动触发。 */
function UnsupportedTriggerNotice({ trigger }: { trigger: UnsupportedTrigger }) {
  const { t } = useI18n();
  const kind = typeof trigger.raw.kind === "string" ? trigger.raw.kind : "";
  return (
    <Alert variant="warning">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>{t("agents.flows.triggerUnsupportedTitle")}</AlertTitle>
      <AlertDescription>{t("agents.flows.triggerUnsupportedBody", { kind })}</AlertDescription>
    </Alert>
  );
}

/** 切换方式只替换正在生效的 trigger；同一流程内的未完成配置可切回来继续编辑。 */
function useTriggerSelection(flow: FlowDefinition, update: Update) {
  const cache = useRef({ flowId: flow.id, drafts: new Map<string, Trigger>() });
  if (cache.current.flowId !== flow.id) cache.current = { flowId: flow.id, drafts: new Map() };
  return (kind: string) => {
    if (kind === flow.trigger.kind) return;
    cache.current.drafts.set(flow.trigger.kind, flow.trigger);
    const previous = cache.current.drafts.get(kind);
    if (previous) return update({ trigger: previous });
    if (kind === "manual") update({ trigger: { kind: "manual" } });
    if (kind === "schedule") update({ trigger: newSchedule() });
    if (kind === "event") update({ trigger: { kind: "event", connectorId: "", eventTypes: [], mapping: {} } });
  };
}

/** API 不受自动触发方式限制，与手动入口一起归入触发配置，按需展开再读取令牌。 */
function ApiAccess({ flow }: { flow: FlowDefinition }) {
  const { t } = useI18n();
  return <DisclosureRoot className="group rounded-md border border-border">
    <DisclosureTrigger className="flex min-h-10 w-full items-center gap-2 px-3 text-left text-sm outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">
      <ChevronRight className="size-4 shrink-0 transition-transform group-data-[state=open]:rotate-90" aria-hidden="true" />
      {t("automation.authoring.apiAccess")}
    </DisclosureTrigger>
    <DisclosureContent className="border-t border-border p-3"><ApiSection flow={flow} embedded /></DisclosureContent>
  </DisclosureRoot>;
}

/** 手动、定时、事件与 API 入口在同一个区域；历史触发类型仍然原样回显。 */
export function WhenSection({ flow, update }: { flow: FlowDefinition; update: Update }) {
  const { t } = useI18n();
  const trigger = flow.trigger;
  const current = trigger.kind === "manual" || trigger.kind === "schedule" || trigger.kind === "event" ? trigger.kind : "";
  const select = useTriggerSelection(flow, update);
  const selectRepository = (repository: GitRemoteRepository) => {
    if (trigger.kind !== "event" || repository.connectorId !== trigger.connectorId) return;
    const repositories = flow.repositories ?? [];
    const bound = repositories.some(item => item.connectorId === repository.connectorId && githubRepositoryName(item.url)?.toLowerCase() === repository.fullName.toLowerCase());
    if (!bound && repositories.length >= 32) return;
    update({ repositories: bound ? repositories : [...repositories, { connectorId: repository.connectorId, url: repository.cloneUrl, baseBranch: repository.defaultBranch }], trigger: { ...trigger, subject: repository.fullName } });
  };
  const tabs = (
    <Tabs value={current} onValueChange={select}>
      <TabsList aria-label={t("agents.flows.triggerType")}>
        <TabsTrigger value="manual">{t("agents.term.manual")}</TabsTrigger>
        <TabsTrigger value="schedule">{t("agents.flows.schedule")}</TabsTrigger>
        <TabsTrigger value="event">{t("agents.flows.triggerEvent")}</TabsTrigger>
      </TabsList>
    </Tabs>
  );
  const published = flow.publishedRevision !== null;
  return (
    <PageSection sectionId="flow-trigger" title={t("automation.authoring.triggerTitle")} titleAside={<SectionQuestionGuideButton sectionId="flow-trigger" />} actions={tabs}>
      <PageFormGrid>
        <p className="text-xs text-muted-foreground">{t(trigger.kind === "manual" ? "template.lifecycle.manualHint" : trigger.kind === "schedule" ? "automation.authoring.scheduleHint" : trigger.kind === "event" ? "automation.authoring.eventHint" : "agents.flows.whenIntro")}</p>
        {trigger.kind === "schedule" && <ScheduleFields trigger={trigger} onChange={(next) => update({ trigger: next })} />}
        {trigger.kind === "event" && <EventTriggerFields flow={flow} trigger={trigger} onChange={(next) => update({ trigger: next })} onSelectRepository={selectRepository} />}
        {trigger.kind === "webhook" && <WebhookDeprecated flow={flow} update={update} />}
        {trigger.kind === "unsupported" && <UnsupportedTriggerNotice trigger={trigger} />}
        {published && <p className="text-xs text-muted-foreground">{t("agents.flows.commandHint", { target: flow.name || flow.id })}</p>}
        {published && <ApiAccess flow={flow} />}
      </PageFormGrid>
    </PageSection>
  );
}

const BUDGETS = [0, 1, 3, 10];
const TIMEOUTS = [0, 5, 20, 60];

export function LimitsSection({ flow, update, collapsible = false, focusPolicy = false }: { flow: FlowDefinition; update: Update; collapsible?: boolean; focusPolicy?: boolean }) {
  const { t } = useI18n();
  const concurrencyQuery = useConcurrencySettings();
  const wantsPolicyFocus = focusPolicy || (typeof window !== "undefined" && window.location.hash === "#flow-policy");
  useEffect(() => {
    if (!wantsPolicyFocus) return;
    document.querySelector('[data-section-id="flow-policy"]')?.scrollIntoView?.({ block: "start" });
  }, [wantsPolicyFocus]);
  const policy = flow.policy;
  const setPolicy = (patch: Partial<typeof policy>) => update({ policy: { ...policy, ...patch } });
  const setTimeoutMinutes = (timeoutMinutes: number) => update({
    policy: { ...policy, timeoutMinutes },
    steps: flow.steps.map((step) => ({ ...step, timeout: undefined })),
  });
  const budget = (v: number) => (v ? t("agents.flows.budgetPerRun", { amount: String(v) }) : t("agents.flows.noBudget"));
  const timeout = (v: number) => (v ? t("agents.flows.minutes", { count: v }) : t("agents.flows.noTimeLimit"));
  const body = (
    <>
      <PageFormGrid columns={2}>
        <RunLimitField label={t("agents.flows.budgetUsd")} customLabel={t("agents.flows.customBudget")} value={policy.budgetUsd} presets={BUDGETS} max={10000} step={0.01} format={budget} onChange={budgetUsd => setPolicy({ budgetUsd })} />
        <RunLimitField label={t("agents.term.timeLimit")} customLabel={t("agents.flows.customTimeout")} value={policy.timeoutMinutes} presets={TIMEOUTS} max={1440} unit={t("agents.flows.minuteUnit")} format={timeout} onChange={setTimeoutMinutes} />
        <FlowConcurrencyField value={policy.maxConcurrentRuns ?? 0} query={concurrencyQuery} onChange={maxConcurrentRuns => setPolicy({ maxConcurrentRuns })} />
        <PageFormField label={t("agents.term.whenBusy")}><SelectControl ariaLabel={t("agents.term.whenBusy")} value={policy.whenBusy} placeholder={t("agents.flows.busySkip")} options={[{ value: "skip", label: t("agents.flows.busySkip") }, { value: "queue", label: t("agents.flows.busyQueue") }]} onChange={(v) => setPolicy({ whenBusy: v as typeof policy.whenBusy })} /></PageFormField>
      </PageFormGrid>
      {(policy.timeoutMinutes === 0 || policy.timeoutMinutes > 60) && <p className="mt-2 text-xs text-muted-foreground">{t("agents.flows.stepTimeoutCapHint")}</p>}
      {!validFlowPolicy(policy) && <p role="alert" className="text-xs text-destructive">{t("agents.flows.invalidLimits")}</p>}
    </>
  );
  if (!collapsible) {
    return <PageSection sectionId="flow-policy" title={t("agents.flows.limitsTitle")} titleAside={<SectionQuestionGuideButton sectionId="flow-policy" />}>{body}</PageSection>;
  }
  const concurrencyText = policy.maxConcurrentRuns
    ? String(policy.maxConcurrentRuns)
    : t("agents.flows.inheritConcurrencyFallback");
  const busyText = t(policy.whenBusy === "skip" ? "agents.flows.busySkip" : "agents.flows.busyQueue");
  const summary = [budget(policy.budgetUsd), timeout(policy.timeoutMinutes), concurrencyText, busyText].join(" · ");
  return (
    <PageDisclosureSection sectionId="flow-policy" title={t("agents.flows.limitsTitle")} summary={summary} forceOpen={wantsPolicyFocus || !validFlowPolicy(policy) || concurrencyQuery.isError}>
      {body}
    </PageDisclosureSection>
  );
}
