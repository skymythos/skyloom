import { CapabilityPicker } from "./capabilities/capability-picker";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { Fingerprint, ShieldCheck, UserRound } from "lucide-react";
import { getEmployeeWorkNodeDefinition, listAgentRuntimeCatalog, listAvailableModels, type EmployeeWorkNodeDefinition } from "../lib/http-api";
import { HTTPClientError } from "../lib/http-error";
import { useCurrentIdentity } from "../lib/auth-api";
import type { AgentRuntimeDescriptor, ModelProfile, WorkNodeSubagentSpec } from "../lib/types";
import { compatibleModelRuntimes } from "../lib/model-runtimes";
import { employeeCreationHref } from "../lib/employee-creation-return";
import { useAgentCapabilityCatalog } from "../pages/agent-capability-data";
import { AgentRuntimeSelect } from "./agent-runtime-select";
import { AssistantTextarea } from "./assistant-textarea";
import {
  directCapabilityRefs,
  directCapabilityValues,
  formatCapabilityRefString,
  type DirectCapabilityRef,
} from "./capability-multi-select";
import { useI18n } from "./use-i18n";
import { PageField, PageFormField, PageFormGrid, PageSection, PageState } from "./product/page";
import { Button } from "./ui/button";
import { SelectControl } from "./ui/select";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { WorkNodeAgentPicker } from "./worknode-agent-picker";
import { MCPAllowedToolsEditor } from "./mcp-governance/mcp-allowed-tools-editor";

export type WorkNodeAgentValue = {
  employee?: { id: string };
  prompt: string;
  model: string;
  agentRuntime: string;
  skills: string[];
  mcp: string[];
  mcpAllowedTools?: Record<string, string[]>;
  allowSubagents?: boolean;
  subagents?: WorkNodeSubagentSpec[];
  hooks?: unknown[];
  attemptBudget?: Record<string, unknown>;
  interaction?: Record<string, unknown>;
  environment?: unknown[];
  caches?: unknown[];
};
export function hiredAgentPatch(id: string): Partial<WorkNodeAgentValue> {
  return {
    employee: { id },
    prompt: "",
    model: "",
    agentRuntime: "",
    skills: [],
    mcp: [],
    mcpAllowedTools: undefined,
    allowSubagents: false,
    subagents: [],
    hooks: undefined,
    attemptBudget: undefined,
    interaction: undefined,
    environment: [],
    caches: [],
  };
}
function runtimesForModel(model: ModelProfile | undefined, candidates: (AgentRuntimeDescriptor & { cliId: string; supportedProtocols: AgentRuntimeDescriptor["modelProtocols"] })[]) {
  if (!model) return candidates;
  if (model.supportedProtocols?.length) return compatibleModelRuntimes(model, candidates);
  return candidates.filter(item => item.modelProtocols.includes(model.protocol));
}
function defaultDirectSelection(models: readonly ModelProfile[], runtimes: readonly AgentRuntimeDescriptor[]) {
  const firstModel = models[0];
  const candidates = runtimes.map(item => ({ ...item, cliId: item.runtimeId, supportedProtocols: item.modelProtocols }));
  const compatible = runtimesForModel(firstModel, candidates);
  const runtime = compatible[0] ?? candidates.find(item => item.runtimeId === "codex") ?? candidates[0];
  const matchedModel = runtime
    ? models.find(item => runtimesForModel(item, [runtime]).length > 0)
    : firstModel;
  return {
    model: matchedModel ? `${matchedModel.gatewayId}/${matchedModel.logicalName}` : "task-default",
    agentRuntime: runtime?.runtimeId ?? "codex",
  };
}
type Mode = "direct" | "employee";
export function WorkNodeAgentEditor({
  workspaceId,
  value,
  disabled = false,
  onChange,
  creationKey = "worknode",
  showAgentHeading = true,
  models: modelsProp,
  runtimes: runtimesProp,
}: {
  workspaceId: string;
  value: WorkNodeAgentValue;
  disabled?: boolean;
  requireRuntime?: boolean;
  showAgentHeading?: boolean;
  onChange: (patch: Partial<WorkNodeAgentValue>) => void;
  children?: ReactNode;
  creationKey?: string;
  models?: ModelProfile[];
  runtimes?: AgentRuntimeDescriptor[];
}) {
  const { t } = useI18n();
  const [picker, setPicker] = useState(false);
  const promptId = useId();
  const navigate = useNavigate();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const identity = useCurrentIdentity();
  const employeeId = value.employee?.id;
  const [mode, setMode] = useState<Mode>(employeeId ? "employee" : "direct");
  useEffect(() => {
    if (employeeId) setMode("employee");
  }, [employeeId]);
  const employee = useQuery({
    queryKey: ["worknode-employee-definition", identity.data?.userId, workspaceId, employeeId],
    queryFn: () => getEmployeeWorkNodeDefinition(workspaceId, employeeId!),
    enabled: !!employeeId && !!identity.data,
    retry: false,
  });
  const modelsQuery = useQuery({
    queryKey: ["available-models", workspaceId, "worknodes"],
    queryFn: () => (typeof listAvailableModels === "function" ? listAvailableModels(workspaceId).then(rows => rows ?? []) : Promise.resolve([])),
    enabled: Boolean(workspaceId && !modelsProp && !disabled),
    retry: false,
  });
  const runtimesQuery = useQuery({
    queryKey: ["agent-runtime-catalog", workspaceId],
    queryFn: () => (typeof listAgentRuntimeCatalog === "function" ? listAgentRuntimeCatalog(workspaceId).then(rows => rows ?? []) : Promise.resolve([])),
    enabled: Boolean(workspaceId && !runtimesProp && !disabled),
    retry: false,
  });
  const capabilityCatalog = useAgentCapabilityCatalog(disabled ? "" : workspaceId);
  const models = modelsProp ?? modelsQuery.data ?? [];
  const runtimes = runtimesProp ?? runtimesQuery.data ?? [];
  const onChangeRef=useRef(onChange);onChangeRef.current=onChange;
  const handledCreation=useRef("");
  const created = params.get("createdEmployee");
  const target = params.get("employeeTarget");
  useEffect(() => {
    if (disabled || !created || target !== creationKey) return;
    const intent=JSON.stringify([workspaceId,creationKey,created]);
    if(handledCreation.current===intent)return;handledCreation.current=intent;
    onChangeRef.current(hiredAgentPatch(created));
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous);
        for (const key of ["createdEmployee", "createdEmployeeRevision", "employeeTarget"]) next.delete(key);
        return next;
      },
      { replace: true },
    );
  }, [created, target, creationKey, disabled, workspaceId, setParams]);

  const capabilityOptions = capabilityCatalog.data ?? [];
  const selectedCapabilityRefs = useMemo(
    () => [
      ...directCapabilityRefs(value.skills ?? [], "skill", capabilityOptions, "worknode", undefined),
      ...directCapabilityRefs(value.mcp ?? [], "mcp", capabilityOptions, "worknode", value.mcpAllowedTools),
    ],
    [capabilityOptions, value.skills, value.mcp, value.mcpAllowedTools],
  );
  const selectedModel = models.find(item => `${item.gatewayId}/${item.logicalName}` === value.model);
  const runtimeCandidates = runtimes.map(item => ({ ...item, cliId: item.runtimeId, supportedProtocols: item.modelProtocols }));
  const compatibleRuntimes = value.model === "task-default" || !selectedModel
    ? runtimeCandidates
    : runtimesForModel(selectedModel, runtimeCandidates);
  const modelOptions = useMemo(() => {
    const items = [
      { value: "task-default", label: t("workflow.agent.inherit") },
      ...models.map(item => ({ value: `${item.gatewayId}/${item.logicalName}`, label: `${item.gatewayName} / ${item.logicalName}` })),
    ];
    if (value.model && !items.some(item => item.value === value.model)) {
      items.push({ value: value.model, label: value.model });
    }
    return items;
  }, [models, value.model, t]);

  const switchMode = (next: string) => {
    const targetMode = next as Mode;
    setMode(targetMode);
    if (targetMode === "direct" && value.employee) {
      const defaults = defaultDirectSelection(models, runtimes);
      onChange({
        employee: undefined,
        model: value.model || defaults.model,
        agentRuntime: value.agentRuntime || defaults.agentRuntime,
      });
    }
  };
  const changeModel = (nextModel: string) => {
    const profile = models.find(item => `${item.gatewayId}/${item.logicalName}` === nextModel);
    const nextCompatible = nextModel === "task-default" || !profile ? runtimeCandidates : runtimesForModel(profile, runtimeCandidates);
    const keepsCurrent = nextCompatible.some(item => item.runtimeId === value.agentRuntime);
    onChange({
      model: nextModel,
      ...(keepsCurrent ? {} : { agentRuntime: nextCompatible[0]?.runtimeId ?? value.agentRuntime }),
    });
  };

  const unavailableEmployee = employee.error instanceof HTTPClientError
    && (employee.error.status === 404 || employee.error.status === 409 || employee.error.status === 403
      || ["employee.not_found", "employee.not_ready", "auth.forbidden"].includes(employee.error.code));

  return (
    <div className="grid min-w-0 gap-5" data-slot="worknode-agent-editor">
      <PageSection
        title={showAgentHeading ? t("workflow.agent.employee") : undefined}
        actions={
          !disabled && mode === "employee" ? (
            <div className="flex gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => navigate(employeeCreationHref(workspaceId, location.pathname + location.search, creationKey))}
              >
                {t("automation.hub.create")}
              </Button>
              <Button type="button" size="sm" variant="outline" onClick={() => setPicker(true)}>
                {t(employeeId ? "workflow.agent.change" : "automation.hub.select")}
              </Button>
            </div>
          ) : undefined
        }
      >
        {!disabled && (
          <div className="mb-4 grid gap-2">
            <Tabs value={mode} onValueChange={switchMode}>
              <TabsList aria-label={t("workflow.agent.modeLabel")}>
                <TabsTrigger value="direct">{t("workflow.agent.modeDirect")}</TabsTrigger>
                <TabsTrigger value="employee">{t("workflow.agent.modeEmployee")}</TabsTrigger>
              </TabsList>
            </Tabs>
            <p className="text-xs text-muted-foreground">
              {t(mode === "direct" ? "workflow.agent.directHint" : "workflow.agent.employeeHint")}
            </p>
          </div>
        )}
        {mode === "employee" ? (
          employeeId ? (
            <>
              {employee.isPending || identity.isPending ? (
                <PageState kind="loading" title={t("workflow.agent.loading")} />
              ) : employee.isError && unavailableEmployee ? (
                <PageState
                  kind="error"
                  title={t("workflow.agent.unavailableTitle")}
                  description={t("workflow.agent.unavailableDescription")}
                  action={
                    !disabled ? (
                      <Button type="button" variant="outline" onClick={() => setPicker(true)}>
                        {t("workflow.agent.change")}
                      </Button>
                    ) : undefined
                  }
                />
              ) : employee.isError || identity.isError ? (
                <PageState
                  kind="error"
                  title={t("workflow.agent.loadFailure")}
                  action={
                    <Button
                      type="button"
                      variant="outline"
                      onClick={() => {
                        void identity.refetch();
                        void employee.refetch();
                      }}
                    >
                      {t("workflow.agent.retry")}
                    </Button>
                  }
                />
              ) : (
                employee.data && <EmployeeDefinition definition={employee.data} />
              )}
              <p className="mt-4 flex gap-2 text-xs leading-5 text-muted-foreground">
                <ShieldCheck className="mt-0.5 size-4 shrink-0" />
                {t("workflow.agent.readOnly")}
              </p>
            </>
          ) : (
            <p className="text-xs text-muted-foreground">{t("automation.hub.select")}</p>
          )
        ) : disabled ? (
          <PageFormGrid columns={1}>
            <PageField label={t("workflow.interface.model")}>{value.model}</PageField>
            <PageField label={t("automation.hub.instructions")}>
              <p className="whitespace-pre-wrap text-xs">{value.prompt}</p>
            </PageField>
          </PageFormGrid>
        ) : (
          <PageFormGrid columns={1}>
            <PageFormField label={t("workflow.agent.instructions")} htmlFor={promptId}>
              <AssistantTextarea
                id={promptId}
                rows={6}
                value={value.prompt}
                placeholder={t("agents.steps.instructionsPlaceholder")}
                onValueChange={prompt => onChange({ prompt })}
                assistanceLabel={t("workflow.agent.instructions")}
                purpose="instructions"
              />
            </PageFormField>
            <PageFormField label={t("agentCreate.capabilities")}>
              <CapabilityPicker
                options={capabilityOptions}
                value={selectedCapabilityRefs}
                loading={capabilityCatalog.isPending}
                failed={capabilityCatalog.isError}
                onRetry={() => void capabilityCatalog.refetch()}
                renderMcpTools={(reference, update) => {
                  const ref = reference as DirectCapabilityRef;
                  const key = ref.originalRef ?? formatCapabilityRefString(ref, "worknode");
                  const option = capabilityOptions.find(item => item.reference && item.reference.assetId === ref.assetId && item.reference.version === ref.version);
                  return <MCPAllowedToolsEditor inline workspaceId={workspaceId} items={[{ key, label: option?.displayName ?? ref.name, assetId: ref.assetId, version: ref.version }]} value={ref.allowedTools === undefined ? {} : { [key]: ref.allowedTools }} onChange={next => update({ ...ref, allowedTools: next[key] } as DirectCapabilityRef)} />;
                }}
                onChange={nextRefs => {
                  const skills = directCapabilityValues(nextRefs.filter(item => item.kind === "skill"), "worknode");
                  const mcp = directCapabilityValues(nextRefs.filter(item => item.kind === "mcp"), "worknode");
                  onChange({ skills: skills.strings, mcp: mcp.strings, mcpAllowedTools: mcp.allowed });
                }}
              />
            </PageFormField>
            <PageFormGrid columns={2}>
              <PageFormField label={t("workflow.interface.model")}>
                <SelectControl
                  ariaLabel={t("workflow.interface.model")}
                  placeholder={t("workflow.agent.inherit")}
                  value={value.model || "task-default"}
                  options={modelOptions}
                  onChange={changeModel}
                />
              </PageFormField>
              <PageFormField label="Agent CLI">
                <AgentRuntimeSelect
                  runtimes={compatibleRuntimes}
                  runtimeId={value.agentRuntime || undefined}
                  automaticLabel={t("workflow.agent.runtimeDefault")}
                  ariaLabel="Agent CLI"
                  loading={runtimesProp ? false : runtimesQuery.isPending}
                  failed={runtimesQuery.isError}
                  disabled={compatibleRuntimes.length === 0}
                  onChange={agentRuntime => onChange({ agentRuntime })}
                  onRetry={() => void runtimesQuery.refetch()}
                />
              </PageFormField>
            </PageFormGrid>
          </PageFormGrid>
        )}
      </PageSection>
      {picker && (
        <WorkNodeAgentPicker
          workspaceId={workspaceId}
          current={employeeId}
          onClose={() => setPicker(false)}
          onAssign={(id) => {
            if (!disabled) {
              onChange(hiredAgentPatch(id));
              setPicker(false);
            }
          }}
        />
      )}
    </div>
  );
}

function EmployeeDefinition({ definition }: { definition: EmployeeWorkNodeDefinition }) {
  const { t } = useI18n();
  return (
    <div className="grid min-w-0 gap-3">
      <div className="flex items-center gap-3">
        <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-muted">
          <UserRound className="size-5 text-muted-foreground" />
        </span>
        <strong className="min-w-0 break-words text-sm">{definition.displayName}</strong>
      </div>
      <PageFormGrid>
        <PageField label={t("workflow.interface.model")}>
          <code className="break-all text-xs">{definition.spec.model}</code>
        </PageField>
        <PageField label="Agent CLI">
          <code className="text-xs">{definition.spec.agentRuntime}</code>
        </PageField>
      </PageFormGrid>
      <div className="flex flex-wrap gap-1.5">
        {[...definition.spec.skills, ...definition.spec.mcp].map((reference) => (
          <span key={reference} className="max-w-full break-all rounded bg-muted px-2 py-1 text-3xs text-muted-foreground">
            {reference}
          </span>
        ))}
      </div>
      <p className="flex items-start gap-1.5 text-3xs leading-5 text-muted-foreground">
        <Fingerprint className="mt-0.5 size-3 shrink-0" />
        {t("workflow.agent.frozen", {})}
      </p>
    </div>
  );
}
