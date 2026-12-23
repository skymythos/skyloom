import { CapabilityPicker } from "../../components/capabilities/capability-picker";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Pencil } from "lucide-react";
import { AutomationRuntimeField } from "../../components/fusion-agents/automation-runtime-field";
import { HubAgentSummary } from "../../components/fusion-agents/hub-agent-summary";
import {
  directCapabilityRefs,
  directCapabilityValues,
  type DirectCapabilityRef,
  formatCapabilityRefString,
} from "../../components/capability-multi-select";
import { PageFormField, PageFormGrid } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { SelectControl } from "../../components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { AssistantTextarea } from "../../components/assistant-textarea";
import type { Capability, FlowDefinition, FlowStep, RunEnvironment } from "../../lib/fusion-agents/contract";
import { capabilityAvailable, capabilityGapMessage, environmentGaps, isUpstream, promptReferences, referenceCandidates } from "../../lib/fusion-agents/flow-rules";
import { listAllAvailableModels } from "../../lib/http-api";
import { useI18n } from "../../components/use-i18n";
import { useAgentCapabilityCatalog } from "../agent-capability-data";
import { ManagedStepIO } from "./authoring/managed-step-io";
import { InlineDirectAgentCreator } from "./authoring/inline-direct-agent-creator";
import { EnvironmentDialog } from "./environment-sheet";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../components/ui/dropdown-menu";
import { MCPAllowedToolsEditor } from "../../components/mcp-governance/mcp-allowed-tools-editor";

type Props = { step: FlowStep; steps: FlowStep[]; env?: RunEnvironment; catalog: Capability[]; onChange: (patch: Partial<FlowStep>) => void; idPrefix: string };
type ParameterProps = { flow: FlowDefinition };
type PromptSlotProps = { promptActions?: ReactNode; belowPrompt?: ReactNode };
type ExecutionMode = "direct" | "employee";
const AUTO_MODEL = "__auto__";

/** 这一步做什么：默认直接配置 Prompt + Skills/MCP + Model，也可按需切换为雇佣已有 Employee。 */
export function StepTaskFields({ step, flow, env, catalog, onChange, idPrefix, onAgentChange, onAgentConfigure, promptActions, belowPrompt }: Props & ParameterProps & PromptSlotProps & { onAgentChange?: () => void; onAgentConfigure?: () => void }) {
  if (flow.authoringVersion === 2) {
    return <ManagedAgentTaskFields step={step} flow={flow} onChange={onChange} id={`${idPrefix}-task`}
      onAgentChange={onAgentChange} promptActions={promptActions} belowPrompt={belowPrompt} />;
  }
  if (!env) return null;
  return <LegacyAgentTaskFields step={step} flow={flow} env={env} catalog={catalog} onChange={onChange} idPrefix={idPrefix}
    onAgentChange={onAgentChange} onAgentConfigure={onAgentConfigure} promptActions={promptActions} belowPrompt={belowPrompt} />;
}

function ManagedAgentTaskFields({ step, flow, onChange, id, onAgentChange, promptActions, belowPrompt }: Pick<Props, "step" | "onChange"> & ParameterProps & PromptSlotProps & { id: string; onAgentChange?: () => void }) {
  const { t } = useI18n();
  const [mode, setMode] = useState<"existing" | "direct">("existing");
  const version = step.managedAgentRef;
  return (
    <div className="grid min-w-0 gap-5" data-slot="automation-step-agent-editor">
      <Tabs value={mode} onValueChange={(next) => setMode(next as "existing" | "direct")}>
        <TabsList aria-label={t("automation.managedAgent.modeLabel")}>
          <TabsTrigger value="existing">{t("automation.managedAgent.modeExisting")}</TabsTrigger>
          <TabsTrigger value="direct">{t("automation.managedAgent.modeDirect")}</TabsTrigger>
        </TabsList>
      </Tabs>
      <PageFormGrid columns={1}>
        {mode === "existing" ? (
          <PageFormField label={t("automation.managedAgent.label")}>
            <div className="flex flex-wrap items-center gap-2">
              {version && <span className="min-w-0 break-words text-sm">{t("automation.managedAgent.versionLabel", { name: step.agentName || version.agentId, version: version.version })}</span>}
              <Button type="button" variant="outline" data-managed-binding-node={step.id} onClick={onAgentChange}>{t("automation.managedAgent.find")}</Button>
              {version && <Button type="button" variant="ghost" onClick={() => onChange({ managedAgentRef: undefined, agentName: undefined })}>{t("automation.managedAgent.clear")}</Button>}
            </div>
          </PageFormField>
        ) : (
          <InlineDirectAgentCreator
            workspaceId={flow.workspaceId}
            stepName={step.name}
            currentRef={version}
            currentAgentName={step.agentName}
            onSelect={(ref, agentName) => onChange({ managedAgentRef: ref, agentName })}
          />
        )}
        <PromptField step={step} flow={flow} onChange={onChange} id={id} promptActions={promptActions} belowPrompt={belowPrompt} />
        <ManagedStepIO flow={flow} step={step} onChange={onChange} />
      </PageFormGrid>
    </div>
  );
}

function LegacyAgentTaskFields({ step, flow, env, catalog, onChange, idPrefix, onAgentChange, onAgentConfigure, promptActions, belowPrompt }: Omit<Props, "steps" | "env"> & { env: RunEnvironment } & ParameterProps & PromptSlotProps & { onAgentChange?: () => void; onAgentConfigure?: () => void }) {
  const { t } = useI18n();
  const [mode, setMode] = useState<ExecutionMode>(step.agentRef ? "employee" : "direct");
  useEffect(() => {
    if (step.agentRef) setMode("employee");
  }, [step.agentRef]);

  const switchMode = (next: string) => {
    const target = next as ExecutionMode;
    setMode(target);
    if (target === "direct" && step.agentRef) {
      onChange({ agentRef: undefined, agentName: undefined, model: "", capabilities: [], mcpAllowedTools: undefined, runtimeOverride: undefined });
    }
  };

  return (
    <div className="grid min-w-0 gap-5" data-slot="automation-step-agent-editor">
      <Tabs value={mode} onValueChange={switchMode}>
        <TabsList aria-label={t("automation.hub.modeLabel")}>
          <TabsTrigger value="direct">{t("automation.hub.modeDirect")}</TabsTrigger>
          <TabsTrigger value="employee">{t("automation.hub.modeEmployee")}</TabsTrigger>
        </TabsList>
      </Tabs>
      {mode === "employee" ? (
        <PageFormGrid columns={1}>
          <HubAgentSummary step={step} onChange={onAgentChange} onConfigure={onAgentConfigure} />
          {step.agentRef && <AutomationRuntimeField step={step} onChange={runtimeOverride => onChange({ runtimeOverride: runtimeOverride || undefined })} />}
          <PromptField step={step} flow={flow} onChange={onChange} id={`${idPrefix}-task`} promptActions={promptActions} belowPrompt={belowPrompt} />
        </PageFormGrid>
      ) : (
        <DirectStepFields step={step} flow={flow} env={env} catalog={catalog} onChange={onChange} idPrefix={idPrefix} promptActions={promptActions} belowPrompt={belowPrompt} />
      )}
    </div>
  );
}

function DirectStepFields({ step, flow, env, catalog, onChange, idPrefix, promptActions, belowPrompt }: Pick<Props, "step" | "catalog" | "onChange" | "idPrefix"> & { env: RunEnvironment } & ParameterProps & PromptSlotProps) {
  const { t } = useI18n();
  const capabilitiesQuery = useAgentCapabilityCatalog(flow.workspaceId);
  const modelsQuery = useQuery({
    queryKey: ["models", "available", "automation", flow.workspaceId],
    queryFn: () => (typeof listAllAvailableModels === "function" ? listAllAvailableModels(flow.workspaceId).then(rows => rows ?? []) : Promise.resolve([])),
    enabled: Boolean(flow.workspaceId),
    retry: false,
  });

  const options = useMemo(
    () =>
      (capabilitiesQuery.data ?? []).map(option =>
        option.reference?.assetId
          ? option
          : { ...option, reference: undefined, unavailableReason: option.unavailableReason ?? ("unsupported" as const) },
      ),
    [capabilitiesQuery.data],
  );
  const skillAndMcpRefs = useMemo(
    () => [
      ...directCapabilityRefs(step.capabilities.filter(ref => ref.startsWith("skill/")), "skill", options, "automation", undefined),
      ...directCapabilityRefs(step.capabilities.filter(ref => ref.startsWith("mcp/")), "mcp", options, "automation", step.mcpAllowedTools),
    ],
    [options, step.capabilities, step.mcpAllowedTools],
  );
  const preservedOtherCaps = useMemo(
    () => step.capabilities.filter(ref => !ref.startsWith("skill/") && !ref.startsWith("mcp/")),
    [step.capabilities],
  );
  const modelOptions = useMemo(() => {
    const base = [{ value: AUTO_MODEL, label: t("automation.hub.modelAuto") }];
    const items = (modelsQuery.data ?? []).map(item => ({
      value: `${item.gatewayId}::${item.logicalName}`,
      label: `${item.gatewayName} / ${item.logicalName}`,
    }));
    const current = step.model.trim();
    if (current && !items.some(item => item.value === current)) {
      items.unshift({ value: current, label: current });
    }
    return [...base, ...items];
  }, [modelsQuery.data, step.model, t]);

  return (
    <PageFormGrid columns={1}>
      <PromptField step={step} flow={flow} onChange={onChange} id={`${idPrefix}-task`} promptActions={promptActions} belowPrompt={belowPrompt} />
      <PageFormField label={t("agentCreate.capabilities")} hint={t("automation.hub.directCapabilitiesHint")}>
        <CapabilityPicker
          options={options}
          value={skillAndMcpRefs}
          loading={capabilitiesQuery.isPending}
          failed={capabilitiesQuery.isError}
          onRetry={() => void capabilitiesQuery.refetch()}
          itemWarning={option => {
            if (!option.reference) return undefined;
            const refStr = formatCapabilityRefString(option.reference, "automation");
            return capabilityAvailable(env, refStr, catalog) ? undefined : capabilityGapMessage(env, refStr, option.displayName, t);
          }}
          renderMcpTools={(reference, update) => {
            const ref = reference as DirectCapabilityRef;
            const key = ref.originalRef ?? formatCapabilityRefString(ref, "automation");
            const option = options.find(item => item.reference && item.reference.assetId === ref.assetId && item.reference.version === ref.version);
            return <MCPAllowedToolsEditor inline workspaceId={flow.workspaceId} environmentId={env.id || "default"} items={[{ key, label: option?.displayName ?? ref.name, assetId: ref.assetId, version: ref.version }]} value={ref.allowedTools === undefined ? {} : { [key]: ref.allowedTools }} onChange={next => update({ ...ref, allowedTools: next[key] } as DirectCapabilityRef)} />;
          }}
          onChange={nextRefs => {
            const result = directCapabilityValues(nextRefs, "automation");
            onChange({ capabilities: [...preservedOtherCaps, ...result.strings], mcpAllowedTools: result.allowed });
          }}
        />
      </PageFormField>
      <PageFormGrid columns={2}>
        <PageFormField label={t("automation.hub.model")}>
          <SelectControl
            ariaLabel={t("automation.hub.model")}
            placeholder={t("automation.hub.modelAuto")}
            value={step.model.trim() || AUTO_MODEL}
            options={modelOptions}
            onChange={next => onChange({ model: next === AUTO_MODEL ? "" : next })}
          />
        </PageFormField>
        <AutomationRuntimeField step={step} onChange={runtimeOverride => onChange({ runtimeOverride: runtimeOverride || undefined })} />
      </PageFormGrid>
    </PageFormGrid>
  );
}

/** 只选择运行环境；变量由能力定义引用，快速编辑不改写历史步骤映射。 */
export function StepPlaceFields({ step, env, catalog, environmentRow }: Pick<Props, "step" | "catalog"> & { env: RunEnvironment; environmentRow: (editAction: ReactNode) => ReactNode }) {
  const { t } = useI18n();
  const [editing, setEditing] = useState(false);
  const gaps = environmentGaps(step, env, catalog, t);
  const editAction = <Button type="button" variant="ghost" size="xs" onClick={() => setEditing(true)}><Pencil className="size-3" aria-hidden="true" />{t("agents.steps.editVariables")}</Button>;
  return (
    <PageFormGrid>
      {environmentRow(editAction)}
      {catalog.filter((c) => step.capabilities.includes(c.id) && c.plaintextCredential).map((c) => <p key={c.id} role="status" className="text-xs text-warning">{c.name} · {t("agents.steps.plaintextSecrets")}</p>)}
      {gaps.length > 0 && <MissingNotice step={step} env={env} catalog={catalog} gaps={gaps} />}
      {editing && <EnvironmentDialog env={env} scope="values" include={step.capabilities} onClose={() => setEditing(false)} />}
    </PageFormGrid>
  );
}

/** 缺少的环境变量和资产配置。在弹窗里直接补充，不离开编排。 */
function MissingNotice({ step, env, catalog, gaps }: { step: FlowStep; env: RunEnvironment; catalog: Capability[]; gaps: string[] }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const required = [...step.environment.flatMap(({ valueFromEnvironment }) => valueFromEnvironment ? [valueFromEnvironment] : []), ...catalog.filter((c) => step.capabilities.includes(c.id)).flatMap((c) => c.template?.platformKeys ?? [])];
  const missingKeys = [...new Set(required)].filter((k) => !env.values.some((v) => v.key === k));
  const missingCapabilities = [...new Set(step.capabilities.filter((ref) => !capabilityAvailable(env, ref, catalog)))];
  return (
    <div role="status" className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-destructive-soft px-3 py-2 text-xs text-destructive">
      <span>{gaps.join("；")}</span>
      <Button variant="outline" size="sm" onClick={() => setOpen(true)}>{t("agents.steps.addToEnv", { env: env.name })}</Button>
      {open && <EnvironmentDialog env={env} scope="values" addKeys={missingKeys} addCapabilities={missingCapabilities} include={step.capabilities} onClose={() => setOpen(false)} />}
    </div>
  );
}

/**
 * 参数只从指令识别。上游结果保留独立插入入口，未连线时自动补上依赖。
 */
function PromptField({ step, flow, onChange, id, promptActions, belowPrompt }: { step: FlowStep; onChange: Props["onChange"]; id: string } & ParameterProps & PromptSlotProps) {
  const { t } = useI18n();
  const ref = useRef<HTMLTextAreaElement>(null);
  const selection = useRef({ start: 0, end: 0 });
  const captureSelection = () => { selection.current = { start: ref.current?.selectionStart ?? step.task.length, end: ref.current?.selectionEnd ?? step.task.length }; };
  const insertResult = (source: FlowStep) => {
    const token = `{{${source.name}}}`;
    const { start, end } = selection.current;
    const link = !isUpstream(flow.steps, source.id, step.id) ? { dependsOn: [...step.dependsOn, source.id] } : {};
    onChange({ task: `${step.task.slice(0, start)}${token}${step.task.slice(end)}`, ...link });
    requestAnimationFrame(() => { ref.current?.focus(); ref.current?.setSelectionRange(start + token.length, start + token.length); });
  };
  const candidates = referenceCandidates(flow.steps, step.id).filter((source) => source.name.trim());
  const parameters = [...new Set([
    ...promptReferences(step.task, flow.steps.map((source) => source.name)).flatMap((ref) => ref.kind === "task" && ref.name !== flow.stateBinding?.input ? [ref.name] : []),
    ...(step.declaredInputs ?? []).flatMap((field) => field.name !== flow.stateBinding?.input && field.source === `task:${field.name}` ? [field.name] : []),
  ])];
  const actions = (promptActions || candidates.length > 0) ? (
    <>
      {promptActions}
      {candidates.length > 0 && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild><Button variant="outline" size="sm" onPointerDown={captureSelection} onFocus={captureSelection}>{t("automation.parameters.stepResult")}</Button></DropdownMenuTrigger>
          <DropdownMenuContent onCloseAutoFocus={event => { event.preventDefault(); ref.current?.focus(); }}>{candidates.map((source) => <DropdownMenuItem key={source.id} onSelect={() => insertResult(source)}>{source.name}</DropdownMenuItem>)}</DropdownMenuContent>
        </DropdownMenu>
      )}
    </>
  ) : undefined;
  return (
    <>
    <PageFormField label={t("automation.hub.task")} htmlFor={id}>
      <AssistantTextarea ref={ref} id={id} rows={6} value={step.task} placeholder={t("agents.steps.instructionsPlaceholder")} onSelect={captureSelection} onValueChange={(task) => onChange({ task })} assistanceLabel={t("automation.hub.task")} purpose="instructions"
        editorActions={actions} />
    </PageFormField>
    {belowPrompt}
    {parameters.length > 0 && (
      <PageFormField label={t("automation.parameters.title")}>
        <ul aria-label={t("automation.parameters.title")} className="flex min-w-0 flex-wrap gap-3 text-xs">{parameters.map((name) => <li key={name}><code className="break-all">{name}</code></li>)}</ul>
      </PageFormField>
    )}
    </>
  );
}
