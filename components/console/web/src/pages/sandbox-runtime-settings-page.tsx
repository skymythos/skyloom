import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "../components/use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { useEffect, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useSettingsMutation } from "../lib/settings-mutation";
import { SaveButton } from "../components/ui/save-button";
import { AlertTriangle, Box, Check, Cpu, GitBranch, Monitor, Plus, RefreshCw, Server, ShieldAlert, SlidersHorizontal, Trash2, Zap } from "lucide-react";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Disclosure } from "../components/ui/disclosure";
import { PageColumn, PageFrame, PageHeader } from "../components/product/page";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { getSandboxRuntime, listAgentRuntimes, listServerlessInvocations, saveSandboxRuntime } from "../lib/http-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useCurrentIdentity } from "../lib/auth-api";
import { hasPlatformPermission } from "../lib/permissions";
import type { AgentRuntimeInstance, SandboxImageTemplate, SandboxResourceTemplate, SandboxRuntimeCatalog, ServerlessInvocation } from "../lib/types";
import { cn } from "../lib/utils";

type SandboxType = "development" | "workflow" | "serverless";
type SandboxPage = "instances" | "configuration";
type PendingNavigation = { kind: "type"; value: SandboxType } | { kind: "page"; value: SandboxPage };

function typeMeta(t: Translator = (key, values) => translate("zh-CN", key, values)) { return {
  development: { label: t("observe.observabilityRunsPage.developmentMachine"), description: t("runtime.sandboxRuntimeSettingsPage.interactivePersistentConnectionEnvironment"), icon: Monitor },
  workflow: { label: t("workflow.interface.workflow"), description: t("runtime.sandboxRuntimeSettingsPage.temporaryEnvironmentBoundToATask"), icon: GitBranch },
  serverless: { label: t("workflow.interface.agentSessionPod"), description: t("runtime.sandboxRuntimeSettingsPage.requestDrivenAgentSessionRuntime"), icon: Zap },
}; }

export function SandboxRuntimeSettingsPage({ embedded = false, workspaceId = "", configurationOnly = false, onDirtyChange }: { embedded?: boolean; workspaceId?: string; configurationOnly?: boolean; onDirtyChange?: (dirty: boolean) => void } = {}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const identity = useCurrentIdentity();
  const canManage = hasPlatformPermission(identity.data, "platform.sandbox_infra:manage");
  const runtime = useQuery({ queryKey: ["admin", "sandbox-runtime"], queryFn: () => getSandboxRuntime(), enabled: canManage, retry: false });
  const workflow = useQuery({ queryKey: ["agent-runtimes", workspaceId], queryFn: () => listAgentRuntimes(workspaceId), enabled: canManage && !configurationOnly, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000 }) });
  const serverless = useQuery({ queryKey: ["serverless-invocations", workspaceId], queryFn: () => listServerlessInvocations(workspaceId), enabled: canManage && !configurationOnly, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000 }) });
  const [draft, setDraft] = useState<SandboxRuntimeCatalog | null>(null);
  const [sandboxType, setSandboxType] = useState<SandboxType>("development");
  const [page, setPage] = useState<SandboxPage>(configurationOnly ? "configuration" : "instances");
  const [pendingNavigation, setPendingNavigation] = useState<PendingNavigation | null>(null);

  useEffect(() => { if (runtime.data && !draft) setDraft(structuredClone(runtime.data)); }, [draft, runtime.data]);
  const dirty = Boolean(draft && runtime.data && !sameTypeConfiguration(sandboxType, draft, runtime.data));
  useEffect(() => { onDirtyChange?.(dirty); return () => onDirtyChange?.(false); }, [dirty, onDirtyChange]);
  useEffect(() => {
    if (!dirty) return;
    const preventUnload = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ""; };
    window.addEventListener("beforeunload", preventUnload);
    return () => window.removeEventListener("beforeunload", preventUnload);
  }, [dirty]);

  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () => {
      if (!draft) throw new Error("sandbox type configuration is not loaded");
      return saveSandboxRuntime({ catalog: draft, expectedRevision: draft.revision });
    },
    onSuccess: (catalog) => {
      queryClient.setQueryData(["admin", "sandbox-runtime"], catalog);
      setDraft(structuredClone(catalog));
    },
  });
  useSettingsDraftNavigation(dirty, save.isPending);
  const reloadLatest = async () => {
    save.reset();
    const result = await runtime.refetch();
    if (!result.isError && result.data) setDraft(structuredClone(result.data));
  };

  const counts: Record<SandboxType, number> = { development: 0, workflow: workflow.data?.length ?? 0, serverless: serverless.data?.length ?? 0 };
  const issues: Record<SandboxType, number> = {
    development: 0,
    workflow: (workflow.data ?? []).filter((item) => ["failed", "lost", "orphan", "unavailable", "unknown"].includes(item.state)).length,
    serverless: (serverless.data ?? []).filter((item) => isServerlessIssue(item.status)).length,
  };

  const navigateType = (value: SandboxType) => { if (dirty) setPendingNavigation({ kind: "type", value }); else setSandboxType(value); };
  const navigatePage = (value: SandboxPage) => { if (dirty && value !== "configuration") setPendingNavigation({ kind: "page", value }); else setPage(value); };
  const discardAndNavigate = () => {
    if (runtime.data && draft) setDraft({ ...draft, [sandboxType]: structuredClone(runtime.data[sandboxType]) });
    if (pendingNavigation?.kind === "type") setSandboxType(pendingNavigation.value);
    if (pendingNavigation?.kind === "page") setPage(pendingNavigation.value);
    setPendingNavigation(null);
  };

  if (identity.isLoading) return <Shell embedded={embedded}><Loading label={t("runtime.sandboxRuntimeSettingsPage.verifyingAdministratorIdentity")} /></Shell>;
  if (!canManage) return <Shell embedded={embedded}><div className="flex min-h-22 items-start gap-3 rounded-xl border border-border bg-surface-subtle p-4 text-muted-foreground"><ShieldAlert className="shrink-0" size={19} /><div className="grid gap-1"><strong className="text-sm text-foreground">{t("runtime.sandboxRuntimeSettingsPage.administratorPermissionsRequired")}</strong><span className="text-xs">{t("runtime.sandboxRuntimeSettingsPage.onlyPlatformAdministratorsCanMaintainSandboxType")}</span></div></div></Shell>;

  return <Shell embedded={embedded}><Tabs activationMode="manual" className="min-w-0" value={sandboxType} onValueChange={(value) => navigateType(value as SandboxType)}>
    {!embedded && <PageHeader breadcrumb={t("workflow.interface.platform")} title={configurationOnly ? t("runtime.sandboxRuntimeSettingsPage.defaultRuntimeConfiguration") : "Sandbox"} description={configurationOnly ? t("runtime.sandboxRuntimeSettingsPage.manageImagesResourcesAndRetentionPoliciesFor") : t("runtime.sandboxRuntimeSettingsPage.viewInstancesAndMaintainRuntimeConfigurationBy")} actions={<span className="inline-flex items-center gap-1 text-xs text-muted-foreground"><Check size={13} />{t("workflow.interface.admin")}</span>} />}
    <TabsList className="mb-4 h-auto w-full min-w-0 max-w-full justify-start overflow-x-auto border-x-0 px-0" variant="underline" aria-label={t("runtime.runtimeInstancesPage.sandboxType")}>
      {(Object.keys(typeMeta(t)) as SandboxType[]).map((value) => <SandboxTypeTab key={value} type={value} count={counts[value]} issues={issues[value]} configurationOnly={configurationOnly} />)}
    </TabsList>
    <TabsContent value={sandboxType} className="min-w-0"><Tabs className="min-w-0" value={page} onValueChange={(value) => navigatePage(value as SandboxPage)}><section className="min-w-0 border-t border-border pt-2">
      <header className="flex min-h-19 justify-between gap-3 py-3 flex-row items-center px-5"><TypeIdentity type={sandboxType} /><span className="shrink-0 font-mono text-2xs text-muted-foreground">{t("runtime.sandboxRuntimeSettingsPage.configurationRevision")}{" "}{draft?.revision ?? "—"}</span></header>
      {!configurationOnly && <TabsList className="h-13 w-full min-w-0 max-w-full justify-start overflow-x-auto border-x-0 px-4" variant="underline" aria-label={t("runtime.sandboxRuntimeSettingsPage.valueManagementPage", { value1: typeMeta(t)[sandboxType].label })}>
        <TabsTrigger className="min-w-23" value="instances" variant="underline"><Server size={14} />{t("runtime.sandboxRuntimeSettingsPage.instances")}{" "}<span className="font-mono text-3xs text-muted-foreground">{counts[sandboxType]}</span></TabsTrigger>
        <TabsTrigger className="min-w-23" value="configuration" variant="underline"><SlidersHorizontal size={14} />{t("runtime.sandboxRuntimeSettingsPage.configuration")}</TabsTrigger>
      </TabsList>}
      {pendingNavigation && <div className="flex min-h-15 justify-between gap-3 border-b border-border bg-muted py-3 text-foreground flex-row items-center px-5" role="alert"><span className="grid gap-0.5 text-2xs"><strong className="text-xs">{typeMeta(t)[sandboxType].label}{t("runtime.sandboxRuntimeSettingsPage.configurationHasUnsavedChanges")}</strong>{t("runtime.sandboxRuntimeSettingsPage.leavingTheConfigurationPageDiscardsTheseChanges")}</span><div className="flex gap-2"><Button variant="outline" size="sm" onClick={() => setPendingNavigation(null)}>{t("runtime.runtimeSettingsPage.keepEditing")}</Button><Button size="sm" onClick={discardAndNavigate}>{t("runtime.sandboxRuntimeSettingsPage.discardAndLeave")}</Button></div></div>}
      {!configurationOnly && <TabsContent value="instances"><InstancePage type={sandboxType} workflow={workflow} serverless={serverless} /></TabsContent>}
      <TabsContent value="configuration" className="min-w-0">{runtime.isError
          ? <InlineError title={t("runtime.sandboxRuntimeSettingsPage.unableToLoadTypeConfiguration")} detail={t("runtime.sandboxRuntimeSettingsPage.checkTheControlPlaneConnectionAndRefresh")} />
          : runtime.isLoading || !draft
            ? <Loading label={t("runtime.sandboxRuntimeSettingsPage.loadingTypeConfiguration")} />
            : <ConfigurationPage type={sandboxType} value={draft} onChange={setDraft} dirty={dirty} saving={save.isPending} error={save.isError ? saveError(save.error, t) : ""} onSave={() => save.mutate()} onReloadLatest={reloadLatest} reloading={runtime.isFetching} />}</TabsContent>
    </section></Tabs></TabsContent>
  </Tabs></Shell>;
}

function Shell({ embedded, children }: { embedded: boolean; children: ReactNode }) { return embedded ? <div className="w-full min-w-0 font-ui text-foreground">{children}</div> : <PageFrame><PageColumn variant="settings" className="gap-5">{children}</PageColumn></PageFrame>; }
function Loading({ label }: { label: string }) { return <div className="flex min-h-55 items-center justify-center gap-2 border-y border-border p-4 text-sm text-muted-foreground"><Box size={19} /><span>{label}</span></div>; }

function SandboxTypeTab({ type, count, issues, configurationOnly }: { type: SandboxType; count: number; issues: number; configurationOnly: boolean }) {
  const { t } = useI18n();
  const meta = typeMeta(t)[type]; const Icon = meta.icon;
  return <TabsTrigger value={type} variant="underline" className="group min-w-max gap-2 px-3"><Icon size={15} /><span className="text-sm font-semibold">{meta.label}</span>{!configurationOnly && <><span className={cn("inline-flex items-center gap-1 text-2xs", issues ? "font-semibold text-foreground" : "text-muted-foreground")}><i className="size-1.5 rounded-full bg-current" />{issues ? t("runtime.sandboxRuntimeSettingsPage.valueUnhealthy", { value1: issues }) : t("runtime.runtimeProviderCatalog.normal")}</span><span className="font-mono text-2xs text-muted-foreground">{count} {t("runtime.sandboxRuntimeSettingsPage.instances2")}</span></>}</TabsTrigger>;
}

function TypeIdentity({ type }: { type: SandboxType }) {
  const { t } = useI18n();
  const meta = typeMeta(t)[type]; const Icon = meta.icon;
  return <div className="flex min-w-0 items-center gap-3"><span className="grid size-10 shrink-0 place-items-center rounded-xl bg-foreground text-background"><Icon size={17} /></span><div className="min-w-0"><h2 className="m-0 text-sm font-semibold">{meta.label} Sandbox</h2><p className="mt-1 mb-0 truncate text-2xs text-muted-foreground">{meta.description} {t("runtime.sandboxRuntimeSettingsPage.configurationAffectsOnlyNewInstancesOfThis")}</p></div><em className="shrink-0 rounded-full border border-border bg-muted px-2 py-1 text-2xs not-italic text-foreground inline">{t("runtime.sandboxRuntimeSettingsPage.typeAvailable")}</em></div>;
}

type QueryState<T> = { data?: T; isLoading: boolean; isError: boolean; isFetching: boolean; refetch: () => unknown };
function InstancePage({ type, workflow, serverless }: { type: SandboxType; workflow: QueryState<AgentRuntimeInstance[]>; serverless: QueryState<ServerlessInvocation[]> }) {
  const { t } = useI18n();
  if (type === "development") return <div><header className="flex min-h-18 items-center py-3 px-5"><div><h3 className="m-0 text-sm font-semibold">{t("environment.developmentEnvironmentsPage.personalDevelopmentMachine")}</h3><p className="mt-1 mb-0 text-2xs text-muted-foreground">{t("runtime.sandboxRuntimeSettingsPage.personalDevelopmentMachinesAreOutsidePlatformSandbox")}</p></div></header><InstanceEmpty type="development" /></div>;
  const query = type === "workflow" ? workflow : serverless;
  return <div><header className="flex min-h-18 justify-between gap-3 py-3 flex-row items-center px-5"><div><h3 className="m-0 text-sm font-semibold">{typeMeta(t)[type].label}{t("runtime.sandboxRuntimeSettingsPage.instances")}</h3><p className="mt-1 mb-0 text-2xs text-muted-foreground">{instanceDescription(type, t)}</p></div><Button variant="outline" size="sm" disabled={query.isFetching} onClick={() => query.refetch()}><RefreshCw size={13} />{query.isFetching ? t("observe.observabilityRunsPage.refreshing") : t("cowork.agentCoworkDashboardPage.refresh")}</Button></header>{query.isLoading ? <Loading label={t("runtime.runtimeInstancesPage.loadingInstances")} /> : query.isError ? <InlineError title={t("runtime.sandboxRuntimeSettingsPage.unableToLoadInstances")} detail={t("runtime.sandboxRuntimeSettingsPage.runtimeStatusForThisTypeIsTemporarily")} /> : type === "workflow" ? <WorkflowInstances values={workflow.data ?? []} /> : <ServerlessInstances values={serverless.data ?? []} />}</div>;
}

function WorkflowInstances({ values }: { values: AgentRuntimeInstance[] }) {
  const { t } = useI18n();
  if (!values.length) return <InstanceEmpty type="workflow" />;
  return <InstanceTable headers={[t("workflow.interface.runtimeTask"), t("workflow.interface.owner"), "Provider", t("runtime.sandboxRuntimeSettingsPage.resourceSize"), t("workflow.worknodeInspector.status")]}>{values.map((item) => <TableRow className="text-xs" key={item.runtimeId || item.taskId}><InstanceCell primary={item.runtimeId || t("runtime.sandboxRuntimeSettingsPage.runtimeNotAllocated")} secondary={item.taskTitle || item.taskId} /><InstanceCell primary={item.ownerUserId || t("workflow.worknodeInspector.notRecorded")} secondary={item.workspaceId} /><InstanceCell primary={item.providerId || t("workflow.worknodeInspector.notRecorded")} secondary={item.providerInstanceId || "—"} /><InstanceCell primary={formatResources(item.runtime?.cpuLimitMillis, item.runtime?.memoryLimitMiB, t)} secondary={item.sandboxType || t("runtime.sandboxRuntimeSettingsPage.defaultTemplate")} /><TableCell><InstanceState label={workflowState(item, t)} issue={["failed", "lost", "orphan", "unavailable", "unknown"].includes(item.state)} /></TableCell></TableRow>)}</InstanceTable>;
}
function ServerlessInstances({ values }: { values: ServerlessInvocation[] }) {
  const { t , locale } = useI18n();
  if (!values.length) return <InstanceEmpty type="serverless" />;
  return <InstanceTable headers={[t("runtime.sandboxRuntimeSettingsPage.sessionPodTemplate"), t("runtime.runtimeCategoryInventory.initiator"), t("runtime.runtimeCategoryInventory.linkedTask"), t("runtime.sandboxRuntimeSettingsPage.updated"), t("workflow.worknodeInspector.status")]}>{values.map((item) => <TableRow className="text-xs" key={item.id}><InstanceCell primary={item.id} secondary={item.functionId} /><InstanceCell primary={item.createdBy || t("workflow.worknodeInspector.notRecorded")} secondary={item.workspaceId} /><InstanceCell primary={item.taskId || t("runtime.sandboxRuntimeSettingsPage.executedPerRequest")} secondary={item.triggerId || t("cowork.agentCoworkRunsPage.manualStart")} /><InstanceCell primary={formatAge(item.updatedAt, t)} secondary={formatDate(item.updatedAt, t, locale)} /><TableCell><InstanceState label={serverlessState(item.status, t)} issue={isServerlessIssue(item.status)} /></TableCell></TableRow>)}</InstanceTable>;
}

function InstanceTable({ headers, children }: { headers: string[]; children: ReactNode }) { return <div className="border-t border-border"><Table className="min-w-190 text-xs"><TableHeader><TableRow>{headers.map((item) => <TableHead className="text-2xs text-muted-foreground" key={item}>{item}</TableHead>)}</TableRow></TableHeader><TableBody>{children}</TableBody></Table></div>; }
function InstanceCell({ primary, secondary }: { primary: string; secondary: string }) { return <TableCell><span className="grid min-w-0 gap-1"><strong className="truncate text-2xs font-semibold text-foreground">{primary}</strong><small className="truncate font-mono text-3xs text-muted-foreground">{secondary}</small></span></TableCell>; }
function InstanceState({ label, issue }: { label: string; issue: boolean }) { return <span className={cn("inline-flex w-fit items-center gap-1.5 rounded-full px-2 py-1 text-2xs whitespace-nowrap", issue ? "border border-foreground bg-muted font-semibold text-foreground" : "border border-border bg-muted text-muted-foreground")}><i className="size-1.5 rounded-full bg-current" />{label}</span>; }
function InstanceEmpty({ type }: { type: SandboxType }) {
  const { t } = useI18n(); return <div className="grid min-h-65 place-items-center content-center gap-2 border-t border-border p-5 text-center text-muted-foreground"><Box size={21} /><strong className="text-xs text-console-secondary">{t("runtime.sandboxRuntimeSettingsPage.none")}{typeMeta(t)[type].label}{t("runtime.sandboxRuntimeSettingsPage.instances")}</strong><span className="text-2xs">{type === "development" ? t("runtime.sandboxRuntimeSettingsPage.personalDevelopmentMachinesAppearOnlyOnEach") : type === "workflow" ? t("runtime.sandboxRuntimeSettingsPage.runtimesAreCreatedAutomaticallyWithTasks") : t("runtime.sandboxRuntimeSettingsPage.agentSessionPodsAppearAfterTheirRuntime")}</span></div>; }
function InlineError({ title, detail }: { title: string; detail: string }) { return <div className="flex min-h-38 items-center justify-center gap-2 border-t border-border p-5 text-foreground"><AlertTriangle size={17} /><span className="grid gap-1"><strong className="text-xs">{title}</strong><small className="text-2xs text-muted-foreground">{detail}</small></span></div>; }

function ConfigurationPage({ type, value, onChange, dirty, saving, error, onSave, onReloadLatest, reloading }: { type: SandboxType; value: SandboxRuntimeCatalog; onChange: (value: SandboxRuntimeCatalog) => void; dirty: boolean; saving: boolean; error: string; onSave: () => void; onReloadLatest: () => void; reloading: boolean }) {
  const { t } = useI18n();
  return <div><header className="flex min-h-18 justify-between gap-3 py-3 flex-row items-center px-5"><div><h3 className="m-0 text-sm font-semibold">{typeMeta(t)[type].label}{t("runtime.sandboxRuntimeSettingsPage.configuration")}</h3><p className="mt-1 mb-0 text-2xs text-muted-foreground">{t("runtime.sandboxRuntimeSettingsPage.imagesSizesAndRuntimePoliciesBelongTo")}</p></div><span className="font-mono text-2xs text-muted-foreground">{dirty ? t("runtime.sandboxRuntimeSettingsPage.unsavedChanges") : t("workflow.detail.casRevisionValue1", { value1: String(value.revision) })}</span></header>{type === "development" ? <DevelopmentEditor value={value} onChange={onChange} /> : type === "workflow" ? <WorkflowEditor value={value} onChange={onChange} /> : <ServerlessEditor value={value} onChange={onChange} />}{error && <div role="alert" className="mt-3 flex gap-2 rounded-xl border border-border bg-muted px-3 py-2 text-xs text-foreground mx-5 flex-row items-center justify-between"><span>{error}</span><Button variant="outline" size="sm" disabled={reloading} onClick={onReloadLatest}>{reloading ? t("cowork.agentCoworkPage.loading") : t("runtime.sandboxRuntimeSettingsPage.loadLatestConfigurationAndDiscardDraft")}</Button></div>}<footer className="flex min-h-18 justify-between gap-3 border-t border-border py-3 flex-row items-center px-5"><span className="flex text-2xs text-muted-foreground flex-row items-center gap-3">{t("runtime.sandboxRuntimeSettingsPage.savingAffectsOnlyNewInstancesOfThis")}</span><SaveButton pending={saving} className="w-auto" disabled={!dirty || !validCatalog(value)} onClick={onSave}>{t("runtime.sandboxRuntimeSettingsPage.saveValueConfiguration", { value1: typeMeta(t)[type].label })}</SaveButton></footer></div>;
}

type EditorProps = { value: SandboxRuntimeCatalog; onChange: (value: SandboxRuntimeCatalog) => void };
function DevelopmentEditor({ value, onChange }: EditorProps) {
  const { t } = useI18n();
  const data = value.development;
  const setImages = (images: SandboxImageTemplate[]) => onChange({ ...value, development: { ...data, images } });
  const setSizes = (sizes: SandboxResourceTemplate[]) => onChange({ ...value, development: { ...data, sizes } });
  return <div><CatalogSection title={t("runtime.sandboxRuntimeSettingsPage.imagesAndOperatingSystems")} description={t("runtime.sandboxRuntimeSettingsPage.maintainMultipleSystemImagesForDevelopmentMachines")} onAdd={() => setImages([...data.images, { id: "", name: "", operatingSystem: "", image: "" }])}>{data.images.map((image, index) => <div className="grid items-end gap-3 rounded-xl border border-border bg-surface-subtle p-3 grid-cols-4" key={`${image.id}-${index}`}><Field label={t("runtime.sandboxRuntimeSettingsPage.templateId")} value={image.id} onChange={(id) => setImages(replace(data.images, index, { ...image, id }))} /><Field label={t("workflow.flowDesignWorkbench.displayName")} value={image.name} onChange={(name) => setImages(replace(data.images, index, { ...image, name }))} /><Field label={t("environment.personalEnvironmentConfig.operatingSystem")} value={image.operatingSystem} onChange={(operatingSystem) => setImages(replace(data.images, index, { ...image, operatingSystem }))} /><Field label={t("runtime.sandboxRuntimeSettingsPage.pinnedImage")} wide value={image.image} onChange={(imageValue) => setImages(replace(data.images, index, { ...image, image: imageValue }))} /><DeleteButton label={t("runtime.sandboxRuntimeSettingsPage.deleteImageValue", { value1: image.name || t("workflow.detail.draft") })} disabled={data.images.length === 1} onClick={() => setImages(data.images.filter((_, item) => item !== index))} /></div>)}</CatalogSection><CatalogSection title={t("runtime.sandboxRuntimeSettingsPage.computeResourceSizes")} description={t("runtime.sandboxRuntimeSettingsPage.systemImagesCombineIndependentlyWithCpuAnd")} onAdd={() => setSizes([...data.sizes, blankResource()])}>{data.sizes.map((resource, index) => <ResourceRow key={index} value={resource} onChange={(next) => setSizes(replace(data.sizes, index, next))} onDelete={data.sizes.length > 1 ? () => setSizes(data.sizes.filter((_, item) => item !== index)) : undefined} />)}</CatalogSection></div>;
}
export function WorkflowEditor({ value, onChange }: EditorProps) {
  const { t } = useI18n(); return <div><CatalogSection title={t("runtime.sandboxRuntimeSettingsPage.imagesAndResources")} description={t("runtime.sandboxRuntimeSettingsPage.workflowTasksUseAPinnedImageAnd")}><Field label={t("workflow.interface.runnerImage")} wide value={value.workflow.image} onChange={(image) => onChange({ ...value, workflow: { ...value.workflow, image } })} /><ResourceRow value={value.workflow.resources} onChange={(resources) => onChange({ ...value, workflow: { ...value.workflow, resources } })} /></CatalogSection><CatalogSection title={t("runtime.sandboxRuntimeSettingsPage.workflowRuntimePolicy")} description={t("runtime.sandboxRuntimeSettingsPage.affectsOnlyNewWorkflowRuntimes")}><Retention value={value.workflow.maxRetentionSeconds} onChange={(maxRetentionSeconds) => onChange({ ...value, workflow: { ...value.workflow, maxRetentionSeconds } })} /></CatalogSection></div>; }
export function ServerlessEditor({ value, onChange }: EditorProps) {
  const { t } = useI18n(); const data = value.serverless; const setSizes = (sizes: SandboxResourceTemplate[]) => onChange({ ...value, serverless: { ...data, sizes } }); return <div><CatalogSection title={t("runtime.sandboxRuntimeSettingsPage.imagesAndOperatingSystems")} description={t("runtime.sandboxRuntimeSettingsPage.agentSessionPodsShareAPinnedRuntime")}><Field label={t("workflow.interface.agentPodImage")} wide value={data.image} onChange={(image) => onChange({ ...value, serverless: { ...data, image } })} /></CatalogSection><CatalogSection title={t("runtime.sandboxRuntimeSettingsPage.resourceSize")} description={t("runtime.sandboxRuntimeSettingsPage.theSizeIdIsFrozenInThe")} onAdd={() => setSizes([...data.sizes, blankResource()])}>{data.sizes.map((resource, index) => <ResourceRow key={index} value={resource} onChange={(next) => setSizes(replace(data.sizes, index, next))} onDelete={data.sizes.length > 1 ? () => setSizes(data.sizes.filter((_, item) => item !== index)) : undefined} />)}</CatalogSection><CatalogSection title={t("runtime.sandboxRuntimeSettingsPage.sessionPodRuntimePolicy")} description={t("runtime.sandboxRuntimeSettingsPage.affectsOnlyNewAgentSessionPods")}><Retention value={data.maxRetentionSeconds} onChange={(maxRetentionSeconds) => onChange({ ...value, serverless: { ...value.serverless, maxRetentionSeconds } })} /></CatalogSection></div>; }

function CatalogSection({ title, description, onAdd, children }: { title: string; description: string; onAdd?: () => void; children: ReactNode }) {
  const { t } = useI18n(); return <section className="@container min-w-0 border-t border-border py-5 px-5"><div className="mb-4 flex min-w-0 flex-wrap items-start gap-2.5"><Cpu className="mt-0.5 shrink-0 text-muted-foreground" size={16} /><div className="grid min-w-0 flex-1 gap-1"><strong className="text-xs text-console-secondary">{title}</strong><span className="text-2xs leading-relaxed text-muted-foreground">{description}</span></div>{onAdd && <Button variant="outline" size="sm" onClick={onAdd}><Plus size={14} />{t("task.createTaskPage.add")}</Button>}</div><div className="flex min-w-0 flex-col gap-3">{children}</div></section>; }
function Field({ label, value, onChange, wide = false, type = "text" }: { label: string; value: string | number; onChange: (value: string) => void; wide?: boolean; type?: string }) { return <label className={cn("grid min-w-0 gap-1.5", wide && "col-span-full")}><span className="text-2xs font-semibold text-muted-foreground">{label}</span><Input aria-label={label} type={type} value={value} onChange={(event) => onChange(event.target.value)} /></label>; }
function ResourceRow({ value, onChange, onDelete }: { value: SandboxResourceTemplate; onChange: (value: SandboxResourceTemplate) => void; onDelete?: () => void }) {
  const { t } = useI18n();
  const number = (key: keyof SandboxResourceTemplate, next: string) => onChange({ ...value, [key]: Number(next) });
  return <div className="grid min-w-0 grid-cols-1 gap-4 border-t border-border py-4 first:border-t-0 @3xl:grid-cols-[minmax(0,.85fr)_minmax(0,1fr)_minmax(0,1fr)_auto] @3xl:items-end" data-slot="sandbox-resource-row">
    <div className="grid min-w-0 gap-3 @xl:grid-cols-2 grid-cols-1" data-slot="resource-identity">
      <Field label={t("runtime.sandboxRuntimeSettingsPage.sizeId")} value={value.id} onChange={(id) => onChange({ ...value, id })} />
      <Field label={t("workflow.flowDesignWorkbench.displayName")} value={value.name} onChange={(name) => onChange({ ...value, name })} />
    </div>
    <Disclosure className="@3xl:col-span-2" title={t("runtime.sandboxRuntimeSettingsPage.advancedResourceConstraints")} meta={<span className="text-2xs">{t("runtime.sandboxRuntimeSettingsPage.cpuMemoryRequestsAndLimits")}</span>}><div className="grid min-w-0 gap-3 grid-cols-2"><fieldset className="grid min-w-0 grid-cols-2 gap-3 rounded-xl bg-surface-subtle p-3" data-slot="resource-cpu"><legend className="px-1 text-2xs font-semibold text-console-secondary">{t("workflow.interface.cpuMillicores")}</legend><Field label={t("runtime.sandboxRuntimeSettingsPage.cpuRequest")} type="number" value={value.cpuRequestMillis} onChange={(next) => number("cpuRequestMillis", next)} /><Field label={t("runtime.sandboxRuntimeSettingsPage.cpuLimit")} type="number" value={value.cpuLimitMillis} onChange={(next) => number("cpuLimitMillis", next)} /></fieldset><fieldset className="grid min-w-0 grid-cols-2 gap-3 rounded-xl bg-surface-subtle p-3" data-slot="resource-memory"><legend className="px-1 text-2xs font-semibold text-console-secondary">{t("runtime.sandboxRuntimeSettingsPage.memoryMib")}</legend><Field label={t("runtime.sandboxRuntimeSettingsPage.memoryRequest")} type="number" value={value.memoryRequestMiB} onChange={(next) => number("memoryRequestMiB", next)} /><Field label={t("runtime.sandboxRuntimeSettingsPage.memoryLimit")} type="number" value={value.memoryLimitMiB} onChange={(next) => number("memoryLimitMiB", next)} /></fieldset></div></Disclosure>
    {onDelete && <DeleteButton label={t("runtime.sandboxRuntimeSettingsPage.deleteResourceSizeValue", { value1: value.name })} onClick={onDelete} />}
  </div>;
}
function DeleteButton({ label, disabled, onClick }: { label: string; disabled?: boolean; onClick: () => void }) { return <Button className="justify-self-end" variant="ghost" size="icon" type="button" aria-label={label} disabled={disabled} onClick={onClick}><Trash2 size={15} /></Button>; }
function Retention({ value, onChange }: { value: number; onChange: (value: number) => void }) {
  const { t } = useI18n(); return <Field label={t("runtime.runtimeConfiguration.terminalRetentionHours")} type="number" value={value / 3600} onChange={(hours) => onChange(Math.round(Number(hours) * 3600))} />; }

function sameTypeConfiguration(type: SandboxType, left: SandboxRuntimeCatalog, right: SandboxRuntimeCatalog) { return JSON.stringify(left[type]) === JSON.stringify(right[type]); }
function instanceDescription(type: SandboxType, t: Translator = (key, values) => translate("zh-CN", key, values)) { return type === "workflow" ? t("runtime.sandboxRuntimeSettingsPage.temporaryExecutionEnvironmentCreatedAutomaticallyByA") : t("runtime.sandboxRuntimeSettingsPage.elasticSessionPodRecordsCreatedByAgent"); }
function formatResources(cpu?: number, memory?: number, t: Translator = (key, values) => translate("zh-CN", key, values)) { return cpu && memory ? `${cpu}m · ${memory} MiB` : t("runtime.sandboxRuntimeSettingsPage.resourcesNotRecorded"); }
function formatDate(value: string, t: Translator = (key, values) => translate("zh-CN", key, values), locale: string = "zh-CN") { const date = new Date(value); return Number.isNaN(date.valueOf()) ? t("runtime.sandboxRuntimeSettingsPage.timestampNotRecorded") : new Intl.DateTimeFormat(locale, { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false }).format(date); }
function formatAge(value: string, t: Translator = (key, values) => translate("zh-CN", key, values)) { const time = new Date(value).valueOf(); if (!Number.isFinite(time)) return "—"; const seconds = Math.max(0, Math.floor((Date.now() - time) / 1000)); if (seconds < 60) return t("cowork.agentCoworkDashboardPage.valueSeconds", { value1: seconds , count: Number(seconds)}); if (seconds < 3600) return t("cowork.agentCoworkDashboardPage.valueMinutes", { value1: Math.floor(seconds / 60) , count: Number(Math.floor(seconds / 60))}); if (seconds < 86400) return t("cowork.agentCoworkDashboardPage.valueHours", { value1: Math.floor(seconds / 3600) , count: Number(Math.floor(seconds / 3600))}); return t("runtime.sandboxRuntimeSettingsPage.valueDays", { value1: Math.floor(seconds / 86400) , count: Number(Math.floor(seconds / 86400))}); }
function workflowState(value: AgentRuntimeInstance, t: Translator = (key, values) => translate("zh-CN", key, values)) { return { running: t("task.taskListPage.running"), retained: t("runtime.runtimeInstancesPage.retained"), provisioning: t("runtime.runtimeInstancesPage.preparing"), archived: t("runtime.runtimeInstancesPage.archived"), failed: t("runtime.runtimeInstancesPage.unhealthy"), lost: t("runtime.runtimeInstancesPage.lost"), orphan: t("runtime.runtimeInstancesPage.unassigned"), unavailable: t("runtime.runtimeInstancesPage.unavailable"), unknown: t("runtime.runtimeInstancesPage.statusUnknown") }[value.state]; }
function isServerlessIssue(status: string) { return /fail|error|timeout|cancel/i.test(status); }
function serverlessState(status: string, t: Translator = (key, values) => translate("zh-CN", key, values)) { if (isServerlessIssue(status)) return t("runtime.sandboxRuntimeSettingsPage.executionUnhealthy"); if (/running|pending|queued|provision/i.test(status)) return t("task.taskListPage.running"); if (/succeed|complete|done/i.test(status)) return t("environment.agentEnvironmentOnboarding.completed"); return status || t("runtime.runtimeInstancesPage.statusUnknown"); }
function blankResource(): SandboxResourceTemplate { return { id: "", name: "", cpuRequestMillis: 0, memoryRequestMiB: 0, cpuLimitMillis: 0, memoryLimitMiB: 0 }; }
function replace<T>(values: T[], index: number, value: T) { return values.map((item, itemIndex) => itemIndex === index ? value : item); }
function validImage(value: string) { const image = value.trim(); return /@sha256:[a-f0-9]{64}$/.test(image) || /:[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(image) && !image.toLowerCase().endsWith(":latest"); }
function validResource(value: SandboxResourceTemplate) { return /^[a-z0-9][a-z0-9-]{0,62}$/.test(value.id) && value.name.trim() !== "" && value.cpuRequestMillis >= 100 && value.cpuLimitMillis >= value.cpuRequestMillis && value.memoryRequestMiB >= 128 && value.memoryLimitMiB >= value.memoryRequestMiB; }
export function validCatalog(value: SandboxRuntimeCatalog) { return value.development.images.length > 0 && value.development.images.every((item) => item.id && item.name && item.operatingSystem && validImage(item.image)) && value.development.sizes.every((item) => validResource(item)) && validImage(value.workflow.image) && validResource(value.workflow.resources) && validImage(value.serverless.image) && value.serverless.sizes.every((item) => validResource(item)); }
function saveError(error: unknown, t: Translator = (key, values) => translate("zh-CN", key, values)) { return formatTranslatedError(t, error, "runtime.sandboxRuntimeSettingsPage.unableToSaveCheckImagesAndResource"); }
