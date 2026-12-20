import type { ReactNode } from "react";
import type { AgentRuntimeDescriptor, Capability, ModelProfile, WorkNodeDefinitionSpec } from "../lib/types";
import { compatibleModelRuntimes } from "../lib/model-runtimes";
import { useI18n } from "../components/use-i18n";
import { PageFormField, PageFormGrid, PageSection } from "../components/product/page";
import { WorkNodeAgentEditor, type WorkNodeAgentValue } from "../components/worknode-agent-editor";
import { Input } from "../components/ui/input";

export interface WorkNodeValues {
  employee?: { id: string };
  title: string;
  name: string;
  model: string;
  agentRuntime: string;
  skills: string[];
  mcp: string[];
  mcpAllowedTools?: Record<string, string[]>;
  allowSubagents: boolean;
  subagents: WorkNodeSubagentValue[];
  unitGate: string;
  timeout: string;
  prompt: string;
}
interface WorkNodeSubagentValue {
  clientKey: string;
  name: string;
  model: string;
  prompt: string;
}
interface WorkNodeEditorProps {
  workspaceId: string;
  disabled: boolean;
  value: WorkNodeValues;
  skills: Capability[];
  mcpServers: Capability[];
  models: ModelProfile[];
  runtimes: AgentRuntimeDescriptor[];
  capabilitiesLoading: boolean;
  capabilitiesError: boolean;
  identityEditable?: boolean;
  nameError?: string;
  onChange: (patch: Partial<WorkNodeValues>) => void;
}

export function WorkNodeEditor({ workspaceId, disabled, value, models, runtimes, identityEditable = false, nameError, onChange }: WorkNodeEditorProps) {
  const { t } = useI18n();

  return (
    <div className="@container/worknode min-w-0">
      <div className="grid min-w-0 gap-6">
        <EditorSection section="identity" variant="plain">
          <PageFormGrid columns={2}>
            <PageFormField
              label={t("workflow.interface.worknodeName")}
              htmlFor="worknode-name"
              hint={
                <p id="worknode-name-hint">
                  {t(
                    identityEditable
                      ? "workflow.worknodesPage.nameCreationHint"
                      : "workflow.worknodesPage.flowsReferenceThisStableIdentifierItCannot",
                  )}
                </p>
              }
            >
              <Input
                id="worknode-name"
                className="font-mono"
                autoFocus={identityEditable}
                required
                disabled={disabled}
                readOnly={!identityEditable}
                value={value.name}
                aria-invalid={Boolean(nameError) || undefined}
                aria-describedby={`worknode-name-hint${nameError ? " worknode-name-error" : ""}`}
                onChange={(event) => {
                  if (!identityEditable) return;
                  const nextName = event.target.value;
                  const syncTitle = value.title === "" || value.title === value.name;
                  onChange({ name: nextName, ...(syncTitle ? { title: nextName } : {}) });
                }}
              />
              {nameError && (
                <p id="worknode-name-error" role="alert" className="text-xs text-destructive">
                  {nameError}
                </p>
              )}
            </PageFormField>
            <PageFormField label={t("workflow.interface.worknodeTitle")} htmlFor="worknode-title">
              <Input
                id="worknode-title"
                required
                disabled={disabled}
                value={value.title}
                placeholder={t("workflow.interface.worknodeTitlePlaceholder")}
                onChange={(event) => onChange({ title: event.target.value })}
              />
            </PageFormField>
          </PageFormGrid>
        </EditorSection>

        <EditorSection
          section="agent"
          title={t("observe.executionMetrics.primaryAgent")}
          description={t("workflow.worknodesPage.theAgentRuntimeDrivesTheCodingAgent")}
        >
          <WorkNodeAgentEditor
            workspaceId={workspaceId}
            value={value}
            disabled={disabled}
            models={models}
            runtimes={runtimes}
            requireRuntime
            showAgentHeading={false}
            onChange={(patch) => onChange(agentValuesPatch(patch))}
          />
        </EditorSection>

        <EditorSection
          section="policy"
          variant="plain"
          title={t("workflow.worknodesPage.completionPolicy")}
          description={t("workflow.worknodesPage.defineValidationRequirementsAndMaximumExecutionDuration")}
        >
          <PageFormGrid>
            <PageFormField label={t("workflow.interface.unitGate")} htmlFor="worknode-unit-gate">
              <Input id="worknode-unit-gate" value={value.unitGate} onChange={(event) => onChange({ unitGate: event.target.value })} />
            </PageFormField>
            <PageFormField label={t("workflow.interface.timeout")} htmlFor="worknode-timeout">
              <Input id="worknode-timeout" value={value.timeout} onChange={(event) => onChange({ timeout: event.target.value })} />
            </PageFormField>
          </PageFormGrid>
        </EditorSection>
      </div>
    </div>
  );
}

export function EditorSection({
  section,
  title,
  description,
  action,
  variant,
  children,
}: {
  section: string;
  title?: string;
  description?: string;
  action?: ReactNode;
  variant?: "plain" | "separated";
  children: ReactNode;
}) {
  return (
    <div data-worknode-section={section} tabIndex={-1} className="min-w-0 outline-none focus-visible:ring-2 focus-visible:ring-focus-soft">
      <PageSection title={title} description={description} actions={action} variant={variant}>
        {children}
      </PageSection>
    </div>
  );
}

function agentValuesPatch(patch: Partial<WorkNodeAgentValue>): Partial<WorkNodeValues> {
  const { subagents, ...fields } = patch;
  return { ...fields, ...(subagents ? { subagents: subagents.map((subagent) => ({ ...subagent, clientKey: nextClientKey() })) } : {}) };
}

export function blankWorkNode(name: string, title: string, models: ModelProfile[], runtimes: AgentRuntimeDescriptor[]): WorkNodeValues {
  const firstModel = models[0];
  const runtime =
    runtimes.find((item) => firstModel && item.modelProtocols.includes(firstModel.protocol)) ??
    runtimes.find((item) => item.runtimeId === "codex") ??
    runtimes[0];
  const model = models.find((item) => runtime?.modelProtocols.includes(item.protocol));
  return {
    title,
    name,
    model: model ? modelReference(model) : "task-default",
    agentRuntime: runtime?.runtimeId ?? "",
    skills: [],
    mcp: [],
    allowSubagents: false,
    subagents: [],
    unitGate: "contract-check",
    timeout: "45 min",
    prompt: "Read declared inputs, complete the assigned responsibility, produce every declared output, then run the unit gate.",
  };
}
export function specFromValues(values: WorkNodeValues): WorkNodeDefinitionSpec {
  const { name: _name, subagents, mcpAllowedTools, ...spec } = values;
  const cleanedAllowed = mcpAllowedTools && Object.keys(mcpAllowedTools).length > 0 ? mcpAllowedTools : undefined;
  return {
    ...spec,
    ...(cleanedAllowed ? { mcpAllowedTools: cleanedAllowed } : {}),
    subagents: subagents.map(({ clientKey: _clientKey, ...subagent }) => subagent),
  };
}
export function valuesFromSpec(name: string, spec: WorkNodeDefinitionSpec, policy: Pick<WorkNodeValues, "unitGate" | "timeout"> = { unitGate: "", timeout: "" }): WorkNodeValues {
  return {
    name,
    ...spec,
    model: spec.model ?? "",
    prompt: spec.prompt ?? "",
    skills: spec.skills ?? [],
    mcp: spec.mcp ?? [],
    mcpAllowedTools: spec.mcpAllowedTools && Object.keys(spec.mcpAllowedTools).length > 0 ? spec.mcpAllowedTools : undefined,
    unitGate: spec.unitGate ?? policy.unitGate,
    timeout: spec.timeout ?? policy.timeout,
    agentRuntime: spec.agentRuntime ?? "",
    allowSubagents: spec.allowSubagents ?? false,
    subagents: (spec.subagents ?? []).map((subagent) => ({
      ...subagent,
      clientKey: nextClientKey(),
    })),
  };
}

let clientKeySequence = 0;
function nextClientKey() {
  clientKeySequence += 1;
  return `subagent-${clientKeySequence}`;
}
export function referenceName(reference: string) {
  return reference.split("@", 1)[0];
}
function modelReference(model: ModelProfile) {
  return `${model.gatewayId}/${model.logicalName}`;
}
export function editableValues(values: WorkNodeValues, models: ModelProfile[], runtimes: AgentRuntimeDescriptor[]): WorkNodeValues {
  if (values.employee) return values;
  const exactModel = models.find((model) => modelReference(model) === values.model);
  const runtime =
    runtimes.find((item) => item.runtimeId === values.agentRuntime && (!exactModel || item.modelProtocols.includes(exactModel.protocol))) ??
    (exactModel
      ? runtimes.find((item) => item.modelProtocols.includes(exactModel.protocol))
      : runtimes.find((item) => item.runtimeId === "codex")) ??
    runtimes[0];
  return {
    ...values,
    model: exactModel || values.model === "task-default" ? values.model : "task-default",
    agentRuntime: runtime?.runtimeId ?? "",
  };
}
export function worknodeAgentValid(values: WorkNodeValues, models: ModelProfile[], runtimes: AgentRuntimeDescriptor[]): boolean {
  if (values.employee?.id.trim()) return true;
  if (!values.prompt.trim() || !values.model.trim() || !values.agentRuntime.trim()) return false;
  if (values.model === "task-default") {
    return runtimes.length === 0 || runtimes.some((item) => item.runtimeId === values.agentRuntime);
  }
  if (models.length === 0) return runtimes.length === 0 || runtimes.some((item) => item.runtimeId === values.agentRuntime);
  const exact = models.find((item) => modelReference(item) === values.model);
  if (!exact) return false;
  const candidates = runtimes.map((item) => ({ ...item, cliId: item.runtimeId, supportedProtocols: item.modelProtocols }));
  if (candidates.length === 0) return true;
  if (exact.supportedProtocols?.length) {
    return compatibleModelRuntimes(exact, candidates).some((item) => item.runtimeId === values.agentRuntime);
  }
  return runtimes.some((item) => item.runtimeId === values.agentRuntime && item.modelProtocols.includes(exact.protocol));
}
