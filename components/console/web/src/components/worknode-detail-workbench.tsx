import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, Bot, Check, Copy, GitFork, ShieldCheck, Timer, UserRound } from "lucide-react";
import { Link } from "react-router-dom";
import { copyTextToClipboard } from "../lib/clipboard";
import { getEmployeeWorkNodeDefinition } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { AgentRuntimeDescriptor, Capability } from "../lib/types";
import { cn } from "../lib/utils";
import { EditorSection, referenceName, WorkNodeEditor, type WorkNodeValues } from "../pages/worknode-definition-form";
import { PageField, PageFormField, PageFormGrid, PageSection, PageState } from "./product/page";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { SelectControl } from "./ui/select";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";

function useBoundEmployee(workspaceId: string, employeeId?: string) {
  const identity = useCurrentIdentity();
  return useQuery({
    queryKey: ["worknode-employee-definition", identity.data?.userId, workspaceId, employeeId],
    queryFn: () => getEmployeeWorkNodeDefinition(workspaceId, employeeId!),
    enabled: Boolean(employeeId && identity.data),
    retry: false,
  });
}

export function WorkNodeContractStrip({
  workspaceId,
  values,
  referencingFlowCount,
  onOpenFlows,
}: {
  workspaceId: string;
  values: WorkNodeValues;
  referencingFlowCount: number;
  onOpenFlows: () => void;
}) {
  const { t } = useI18n();
  const employeeId = values.employee?.id;
  const employee = useBoundEmployee(workspaceId, employeeId);
  const employeeTitle = employeeId
    ? employee.data?.displayName || employeeId
    : t("workflow.agent.directSummary");
  const employeeMeta = employeeId
    ? `${employee.data?.spec.model || "—"} · ${employee.data?.spec.agentRuntime || "—"}`
    : `${values.model || "—"} · ${values.agentRuntime || "—"}`;

  return (
    <div className="@container mb-4 shrink-0" role="region" aria-label={t("resourceLifecycle.contractOverview")}>
      <dl className="m-0 grid grid-cols-2 gap-px overflow-hidden rounded-xl border border-border bg-border @3xl:grid-cols-4">
        <div className="min-w-0 bg-surface-raised px-4 py-3">
          <dt className="flex items-center gap-1.5 text-2xs text-muted-foreground">
            <Bot className="size-3.5 shrink-0" aria-hidden="true" />
            <span>{t("resourceLifecycle.assignedEmployeeLabel")}</span>
          </dt>
          <dd className="mt-1 min-w-0">
            <strong className="block truncate text-sm font-semibold text-foreground">{employeeTitle}</strong>
            <span className="mt-0.5 block truncate font-mono text-2xs text-muted-foreground">{employeeMeta}</span>
          </dd>
        </div>

        <div className="min-w-0 bg-surface-raised px-4 py-3">
          <dt className="flex items-center gap-1.5 text-2xs text-muted-foreground">
            <ShieldCheck className="size-3.5 shrink-0" aria-hidden="true" />
            <span>{t("resourceLifecycle.unitGateLabel")}</span>
          </dt>
          <dd className="mt-1 min-w-0">
            <code className="block truncate font-mono text-sm font-semibold text-foreground">
              {values.unitGate || "—"}
            </code>
          </dd>
        </div>

        <div className="min-w-0 bg-surface-raised px-4 py-3">
          <dt className="flex items-center gap-1.5 text-2xs text-muted-foreground">
            <Timer className="size-3.5 shrink-0" aria-hidden="true" />
            <span>{t("resourceLifecycle.maxTimeoutLabel")}</span>
          </dt>
          <dd className="mt-1 min-w-0">
            <strong className="block truncate text-sm font-semibold text-foreground">{values.timeout || "—"}</strong>
          </dd>
        </div>

        <div className="min-w-0 bg-surface-raised px-4 py-3">
          <dt className="flex items-center gap-1.5 text-2xs text-muted-foreground">
            <GitFork className="size-3.5 shrink-0" aria-hidden="true" />
            <span>{t("resourceLifecycle.flowReferenceSummary")}</span>
          </dt>
          <dd className="mt-1 min-w-0">
            <Button
              type="button"
              variant="link"
              size="inline"
              className="h-auto p-0 text-sm font-semibold"
              onClick={onOpenFlows}
            >
              {referencingFlowCount > 0
                ? t("resourceLifecycle.referencedByFlowsCount", { count: referencingFlowCount })
                : t("resourceLifecycle.viewReferencingFlows")}
              <ArrowUpRight className="size-3.5 shrink-0" aria-hidden="true" />
            </Button>
          </dd>
        </div>
      </dl>
    </div>
  );
}

export function WorkNodeDefinitionSplit({
  workspaceId,
  name,
  scope,
  values,
  draftValues,
  viewingDraft,
  canManage,
  yamlMode,
  sourceYAML,
  previewYAML,
  skills,
  mcpServers,
  runtimes,
  models,
  capabilitiesLoading,
  capabilitiesError,
  onScopeChange,
  onDraftChange,
  onYamlModeChange,
  onSourceYAMLChange,
}: {
  workspaceId: string;
  name: string;
  scope: "workspace_private" | "public";
  values: WorkNodeValues;
  draftValues?: WorkNodeValues;
  viewingDraft: boolean;
  canManage: boolean;
  yamlMode: "preview" | "source";
  sourceYAML: string;
  previewYAML: string;
  skills: Capability[];
  mcpServers: Capability[];
  runtimes: AgentRuntimeDescriptor[];
  models: Parameters<typeof WorkNodeEditor>[0]["models"];
  capabilitiesLoading: boolean;
  capabilitiesError: boolean;
  onScopeChange: (next: "workspace_private" | "public") => void;
  onDraftChange: (patch: Partial<WorkNodeValues>) => void;
  onYamlModeChange: (mode: "preview" | "source") => void;
  onSourceYAMLChange: (yaml: string) => void;
}) {
  const { t } = useI18n();
  const [copiedKey, setCopiedKey] = useState<"yaml" | "snippet" | null>(null);
  const snippet = `- id: ${name}\n  kind: template\n  template:\n    name: ${name}`;
  const snippetPreview = `template: { name: ${name} }`;
  const activeYAML = viewingDraft ? (yamlMode === "source" ? sourceYAML : previewYAML) : sourceYAML;

  const copyText = (kind: "yaml" | "snippet", text: string) => {
    void copyTextToClipboard(text);
    setCopiedKey(kind);
    window.setTimeout(() => setCopiedKey((current) => (current === kind ? null : current)), 1800);
  };

  return (
    <div className="@container flex min-h-0 min-w-0 flex-1 flex-col">
      <div className="grid min-h-0 min-w-0 flex-1 grid-cols-1 overflow-y-auto @4xl:grid-cols-[minmax(0,7fr)_minmax(22.5rem,5fr)] @4xl:overflow-hidden">
        <div className="min-w-0 py-5 pr-0 @4xl:min-h-0 @4xl:overflow-y-auto @4xl:pr-6">
          {viewingDraft && draftValues ? (
            <fieldset disabled={!canManage} className="grid min-w-0 gap-5 disabled:opacity-65">
              <PageFormGrid columns={2}>
                <PageFormField label={t("template.lifecycle.scope")}>
                  <SelectControl
                    placeholder={t("template.lifecycle.scope")}
                    ariaLabel={t("template.lifecycle.scope")}
                    value={scope}
                    options={[
                      { value: "workspace_private", label: t("template.lifecycle.workspace") },
                      { value: "public", label: t("template.lifecycle.public") },
                    ]}
                    onChange={(next) => onScopeChange(next as "workspace_private" | "public")}
                  />
                </PageFormField>
              </PageFormGrid>
              <WorkNodeEditor
                workspaceId={workspaceId}
                disabled={!canManage}
                value={draftValues}
                skills={skills}
                mcpServers={mcpServers}
                models={models}
                runtimes={runtimes}
                capabilitiesLoading={capabilitiesLoading}
                capabilitiesError={capabilitiesError}
                onChange={onDraftChange}
              />
            </fieldset>
          ) : (
            <SavedDefinitionPanel
              workspaceId={workspaceId}
              value={values}
              skills={skills}
              mcpServers={mcpServers}
              runtimes={runtimes}
            />
          )}
        </div>

        <aside
          className="flex min-h-72 min-w-0 flex-col border-t border-border bg-surface-subtle/20 @4xl:min-h-0 @4xl:border-x @4xl:border-t-0"
          aria-label={t("workflow.worknodesPage.worknodeSourceEditor")}
        >
          <header className="flex min-h-11 shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border bg-surface px-4 py-2">
            <code className="truncate font-mono text-xs text-muted-foreground">{name}.yaml</code>
            <div className="flex flex-wrap items-center gap-2">
              {viewingDraft && (
                <Tabs value={yamlMode} onValueChange={(next) => onYamlModeChange(next as "preview" | "source")}>
                  <TabsList aria-label={t("workflow.worknodesPage.worknodeEditorView")}>
                    <TabsTrigger value="preview">{t("resourceLifecycle.yamlLivePreview")}</TabsTrigger>
                    <TabsTrigger value="source">{t("workflow.flowDesignWorkbench.source")}</TabsTrigger>
                  </TabsList>
                </Tabs>
              )}
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => copyText("yaml", activeYAML)}
              >
                {copiedKey === "yaml" ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                {t(copiedKey === "yaml" ? "resourceLifecycle.copiedValue" : "resourceLifecycle.copyValue")}
              </Button>
            </div>
          </header>

          {viewingDraft && yamlMode === "source" ? (
            <Textarea
              disabled={!canManage}
              aria-label={t("workflow.worknodesPage.editWorknodeYaml")}
              className="min-h-0 w-full flex-1 resize-none rounded-none border-0 bg-background p-4 font-mono text-xs leading-5 text-foreground focus-visible:ring-inset"
              spellCheck={false}
              value={sourceYAML}
              onChange={(event) => onSourceYAMLChange(event.target.value)}
            />
          ) : (
            <pre
              className="m-0 min-h-0 min-w-0 flex-1 overflow-auto whitespace-pre bg-background p-4 font-mono text-xs leading-5 text-foreground"
              aria-label={t("workflow.worknodesPage.worknodeYamlDefinition")}
            >
              {activeYAML}
            </pre>
          )}

          <footer className="flex shrink-0 items-center justify-between gap-3 border-t border-border bg-surface px-4 py-2.5">
            <div className="min-w-0">
              <span className="block text-3xs font-medium text-muted-foreground">
                {t("resourceLifecycle.flowReferenceSnippet")}
              </span>
              <code className="block truncate font-mono text-2xs text-foreground">
                {snippetPreview}
              </code>
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="shrink-0"
              onClick={() => copyText("snippet", snippet)}
            >
              {copiedKey === "snippet" ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
              {t(copiedKey === "snippet" ? "resourceLifecycle.copiedValue" : "resourceLifecycle.copySnippet")}
            </Button>
          </footer>
        </aside>
      </div>
    </div>
  );
}

function SavedDefinitionPanel({
  workspaceId,
  value,
  skills,
  mcpServers,
  runtimes,
}: {
  workspaceId: string;
  value: WorkNodeValues;
  skills: Capability[];
  mcpServers: Capability[];
  runtimes: AgentRuntimeDescriptor[];
}) {
  const { t } = useI18n();
  const employeeId = value.employee?.id;
  const employee = useBoundEmployee(workspaceId, employeeId);
  const runtime = runtimes.find((item) => item.runtimeId === value.agentRuntime);
  const employeeHref = employeeId
    ? `/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(employeeId)}`
    : undefined;

  if (employeeId) {
    const spec = employee.data?.spec;
    const capabilities = [...(spec?.skills ?? []), ...(spec?.mcp ?? [])];
    return (
      <section className="grid min-w-0 gap-6" aria-label={t("workflow.flowDesignWorkbench.referencedDefinition")}>
        <PageSection
          variant="plain"
          title={t("resourceLifecycle.employeeAssembly")}
          actions={
            employeeHref && (
              <Button asChild size="sm" variant="outline">
                <Link to={employeeHref}>
                  {t("resourceLifecycle.viewEmployeeHome")}
                  <ArrowUpRight className="size-3.5" aria-hidden="true" />
                </Link>
              </Button>
            )
          }
        >
          {employee.isPending ? (
            <PageState kind="loading" size="compact" title={t("workflow.agent.loading")} />
          ) : employee.isError ? (
            <PageState
              kind="error"
              size="compact"
              title={t("workflow.agent.loadFailure")}
              action={<Button type="button" variant="outline" size="sm" onClick={() => void employee.refetch()}>{t("workflow.agent.retry")}</Button>}
            />
          ) : (
            <>
              <div className="mb-3 flex items-center gap-3">
                <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-muted">
                  <UserRound className="size-5 text-muted-foreground" aria-hidden="true" />
                </span>
                <div className="min-w-0">
                  <strong className="block truncate text-sm font-semibold text-foreground">
                    {employee.data?.displayName || employeeId}
                  </strong>
                  <code className="block truncate font-mono text-2xs text-muted-foreground">{employeeId}</code>
                </div>
              </div>
              <PageField label={t("workflow.interface.model")}>
                <code className="break-all text-xs">{spec?.model || "—"}</code>
              </PageField>
              <PageField label="Agent CLI">
                <code className="text-xs">{spec?.agentRuntime || "—"}</code>
              </PageField>
              <PageField label={t("workflow.worknodesPage.capabilityAssembly")} alignTop>
                <div className="flex flex-wrap gap-1.5">
                  {capabilities.length ? (
                    capabilities.map((reference) => (
                      <Badge key={reference} tone="muted">{reference}</Badge>
                    ))
                  ) : (
                    <span className="text-xs text-muted-foreground">{t("workflow.worknodesPage.notAssembled")}</span>
                  )}
                </div>
              </PageField>
            </>
          )}
        </PageSection>

        <PageSection
          title={t("resourceLifecycle.employeeInstructions")}
          actions={
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone="default">{t("resourceLifecycle.readonlyFromEmployee")}</Badge>
              {employeeHref && (
                <Button asChild size="inline" variant="ghost">
                  <Link to={employeeHref}>
                    {t("resourceLifecycle.maintainOnEmployeeHome")}
                    <ArrowUpRight className="size-3.5" aria-hidden="true" />
                  </Link>
                </Button>
              )}
            </div>
          }
        >
          <pre className="m-0 max-h-96 overflow-auto rounded-lg border border-border bg-surface-subtle/40 p-4 font-mono text-xs leading-6 whitespace-pre-wrap break-words text-foreground">
            {spec?.prompt?.trim() || t("resourceLifecycle.noEmployeeInstructions")}
          </pre>
        </PageSection>
      </section>
    );
  }

  return (
    <section className="grid min-w-0 gap-6" aria-label={t("workflow.flowDesignWorkbench.referencedDefinition")}>
      <EditorSection section="identity" variant="plain" title={t("workflow.interface.worknodeIdentity")}>
        <PageField label="WorkNode">
          <strong className="text-xs">{value.title}</strong>
          <code className="mt-1 block break-all text-xs text-muted-foreground">{value.name}</code>
        </PageField>
      </EditorSection>
      <EditorSection section="agent" title={t("observe.executionMetrics.primaryAgent")}>
        <PageField label="Agent Runtime">
          <span className="text-xs">
            {runtime ? `${runtime.displayName} · ACP ${runtime.adapterVersion}` : value.agentRuntime || t("workflow.detail.legacyTaskProtocolDefault")}
          </span>
        </PageField>
        <PageField label={t("workflow.interface.model")}>
          <code className="break-all text-xs">{value.model}</code>
        </PageField>
        <PageField label={t("workflow.worknodesPage.primaryAgentInstructions")} alignTop>
          <pre className="m-0 max-h-80 overflow-auto whitespace-pre-wrap break-words font-mono text-xs leading-6">
            {value.prompt}
          </pre>
        </PageField>
      </EditorSection>
      <EditorSection section="capabilities" title={t("workflow.worknodesPage.capabilityAssembly")}>
        <ReadOnlyCapabilities label={t("workflow.interface.skills")} values={value.skills} options={skills} />
        <ReadOnlyCapabilities label={t("workflow.interface.mcpServers")} values={value.mcp} options={mcpServers} />
      </EditorSection>
      <EditorSection section="delegation" title={t("workflow.worknodesPage.subagentDelegation")}>
        {value.allowSubagents ? (
          value.subagents.map((subagent) => (
            <PageField key={subagent.name} label={subagent.name} alignTop>
              <code className="break-all text-xs text-muted-foreground">{subagent.model}</code>
              <pre className="m-0 mt-2 whitespace-pre-wrap break-words font-mono text-xs leading-6">{subagent.prompt}</pre>
            </PageField>
          ))
        ) : (
          <p className="text-xs text-muted-foreground">{t("template.lifecycle.noSubagents")}</p>
        )}
      </EditorSection>
      <EditorSection section="policy" title={t("workflow.worknodesPage.completionPolicy")}>
        <PageField label={t("workflow.interface.unitGate")}>
          <code className="break-all text-xs">{value.unitGate}</code>
        </PageField>
        <PageField label={t("workflow.interface.timeout")}>
          <span className="text-xs">{value.timeout}</span>
        </PageField>
      </EditorSection>
    </section>
  );
}

function ReadOnlyCapabilities({ label, values, options }: { label: string; values: string[]; options: Capability[] }) {
  const { t } = useI18n();
  const byName = new Map(options.map((item) => [item.name, item]));
  return (
    <PageField label={label} alignTop>
      <div className="flex flex-wrap gap-1.5">
        {values.length ? (
          values.map((reference) => (
            <span className={cn("max-w-full truncate rounded bg-muted px-2 py-1 text-xs")} key={reference}>
              {byName.get(referenceName(reference))?.displayName || reference}
            </span>
          ))
        ) : (
          <span className="text-xs text-muted-foreground">{t("workflow.worknodesPage.notAssembled")}</span>
        )}
      </div>
    </PageField>
  );
}
