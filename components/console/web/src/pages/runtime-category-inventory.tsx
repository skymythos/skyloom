import { useI18n } from "../components/use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { useMemo, useState } from "react";
import { useConsoleStateQuery as useQuery } from "../components/console-state-provider";
import { Link, useSearchParams } from "react-router-dom";
import { Eye, RefreshCw } from "lucide-react";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { PageHeader } from "../components/product/page";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { listCoworkRuns } from "../api/cowork";
import { listDevelopmentEnvironments, listAgentRuntimes } from "../lib/http-api";
import type { AgentRuntimeInstance } from "../lib/types";

type Category = "cloud" | "workflow" | "agents";
type Row = { id: string; name: string; owner: string; relation: string; state: string; detail: string; href?: string };
function categories(t: Translator = (key, values) => translate("zh-CN", key, values)): Array<{id: Category; label: string; description: string; scope: string}> { return [
  { id: "cloud", label: t("product.skybot"), description: t("runtime.runtimeCategoryInventory.personalPersistentDevelopmentEnvironmentDataIsPreserved"), scope: t("runtime.runtimeCategoryInventory.onlyMachinesVisibleToTheSignedIn") },
  { id: "workflow", label: t("settings.console.taskFlow"), description: t("runtime.runtimeCategoryInventory.viewRuntimeResourcesTaskStatusAndRetention"), scope: t("runtime.runtimeCategoryInventory.onlyTaskResourcesInTheCurrentWorkspace") },
  { id: "agents", label: t("product.automations"), description: t("runtime.runtimeCategoryInventory.viewExecutionStatusAndEnvironmentReferencesBy"), scope: t("runtime.runtimeCategoryInventory.onlyOrchestrationRunsInTheCurrentWorkspace") },
]; }

export function RuntimeCategoryInventory({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const raw = params.get("category");
  const category = categories(t).find((item) => item.id === raw)?.id ?? "cloud";
  const [filters, setFilters] = useState<{ category: Category; search: string; state: string }>({ category, search: "", state: "all" });
  const search = filters.category === category ? filters.search : "";
  const state = filters.category === category ? filters.state : "all";
  const cloud = useQuery({ queryKey: ["runtime-inventory", "cloud"], queryFn: listDevelopmentEnvironments, enabled: category === "cloud", retry: false });
  const workflow = useQuery({ queryKey: ["agent-runtimes", workspaceId], queryFn: () => listAgentRuntimes(workspaceId), enabled: category === "workflow", retry: false });
  const agents = useQuery({ queryKey: ["runtime-inventory", "agents", workspaceId], queryFn: () => listCoworkRuns(workspaceId), enabled: category === "agents", retry: false });
  const current = categories(t).find((item) => item.id === category)!;
  const rows = useMemo<Row[]>(() => {
    if (category === "cloud") return (cloud.data ?? []).map((item) => ({
      id: item.id, name: item.name, owner: item.ownerId || t("runtime.runtimeCategoryInventory.notReported"), relation: t("task.createTaskPage.valueValue", { value1: item.size || t("workflow.detail.resourceSizeNotReported"), value2: Number.isFinite(item.storageGiB) ? t("workflow.detail.value1GibPersistentVolume", { value1: item.storageGiB }) : t("workflow.detail.persistentVolumeCapacityNotReported") }),
      state: item.status || t("runtime.runtimeCategoryInventory.statusNotReported"), detail: item.pvcName ? `PVC ${item.pvcName}` : t("runtime.runtimeCategoryInventory.persistentVolumeNotReported"),
    }));
    if (category === "workflow") return (workflow.data ?? []).map((item: AgentRuntimeInstance) => ({
      id: item.runtimeId || item.taskId, name: item.runtimeId || t("runtime.runtimeCategoryInventory.runtimeResourcesNotAllocated"), owner: item.ownerUserId || t("runtime.runtimeCategoryInventory.notReported"),
      relation: t("task.createTaskPage.valueValue", { value1: item.taskTitle || item.taskId, value2: item.currentStage?.title ?? t("workflow.detail.worknodeNotReported") }), state: item.state,
      detail: t("runtime.runtimeCategoryInventory.taskValueClusterValueRetainedUntilValue", { value1: item.taskStatus ?? t("workflow.detail.statusNotReported"), value2: item.providerInstanceId ?? t("workflow.detail.notReported2"), value3: item.retainUntil ?? t("workflow.detail.notReported2") }),
      href: item.taskId ? `/w/${encodeURIComponent(workspaceId)}/runtimes/${encodeURIComponent(item.taskId)}` : undefined,
    }));
    return (agents.data ?? []).map((item) => ({
      id: item.id, name: item.definitionId, owner: item.createdBy || t("runtime.runtimeCategoryInventory.notReported"),
      relation: t("runtime.runtimeCategoryInventory.runValueVersionValue", { value1: item.id, value2: String(item.revision) }), state: item.status, detail: t("runtime.runtimeCategoryInventory.environmentValueResourceInstanceNotReported", { value1: item.environment?.environmentId ?? t("workflow.detail.notReported2") }),
    }));
  }, [category, cloud.data, workflow.data, agents.data, workspaceId, t]);
  const query = category === "cloud" ? cloud : category === "workflow" ? workflow : agents;
  const states = Array.from(new Set(rows.map((item) => item.state)));
  const selectedState = states.includes(state) ? state : "all";
  const visible = rows.filter((item) => (selectedState === "all" || item.state === selectedState) && [item.id, item.name, item.owner, item.relation, item.detail].some((value) => String(value ?? "").toLowerCase().includes(search.toLowerCase())));
  const choose = (next: string) => { const updated = new URLSearchParams(params); updated.set("category", next); setParams(updated); setFilters({ category: next as Category, search: "", state: "all" }); };
  const refresh = async () => {
    await query.refetch();
  };
  return <section className="min-w-0 space-y-5" aria-label={t("runtime.runtimeCategoryInventory.runtimeInstancesByCategory")} data-slot="runtime-category-inventory">
    <PageHeader title={t("runtime.runtimeCategoryInventory.runtimeInstances")} description={t("runtime.runtimeCategoryInventory.viewResourceOwnershipBusinessAssociationsAndRuntime")} />
    <Tabs value={category} onValueChange={choose}>
      <TabsList variant="underline" aria-label={t("runtime.runtimeCategoryInventory.runtimeInstanceType")} className="h-auto w-full grid-cols-2 flex">
        {categories(t).map((item) => <TabsTrigger key={item.id} value={item.id} variant="underline">{item.label}</TabsTrigger>)}
      </TabsList>
      <TabsContent value={category} className="min-w-0 space-y-4 pt-4">
        <div><h2 className="text-base font-semibold">{current.label}</h2><p className="mt-1 text-xs text-muted-foreground">{current.description}</p><p className="mt-1 text-xs text-muted-foreground">{current.scope}</p></div>
        <div className="flex flex-wrap items-center gap-2"><Input aria-label={t("runtime.runtimeCategoryInventory.searchRuntimeResources")} placeholder={t("runtime.runtimeCategoryInventory.searchNameIdOrRelatedInformation")} className="w-72" value={search} onChange={(event) => setFilters({ category, search: event.target.value, state: selectedState })} /><div className="w-40"><SelectControl ariaLabel={t("runtime.runtimeCategoryInventory.resourceStatusFilter")} value={selectedState} placeholder={t("cowork.agentCoworkRunsPage.allStatuses")} options={[{ value: "all", label: t("cowork.agentCoworkRunsPage.allStatuses") }, ...states.map((value) => ({ value, label: value }))]} onChange={(value) => setFilters({ category, search, state: value })} /></div><Button variant="outline" size="sm" onClick={() => void refresh()} disabled={query.isFetching}><RefreshCw size={14} />{t("cowork.agentCoworkDashboardPage.refresh")}</Button><span role="status" className="text-xs text-muted-foreground">{visible.length} / {rows.length}</span></div>
        {query.isPending ? <p role="status" className="py-8 text-sm text-muted-foreground">{t("runtime.runtimeCategoryInventory.loading")}{current.label}…</p> : query.isError ? <p role="alert" className="py-8 text-sm text-foreground">{t("workflow.worknodeInspector.read")}{current.label}{t("runtime.runtimeCategoryInventory.failedRefreshToRetry")}</p> : <div className="border-y border-border"><Table className="w-full min-w-200 table-fixed text-xs" aria-label={t("runtime.runtimeCategoryInventory.valueList", { value1: current.label })}><TableHeader><TableRow><TableHead className="w-3/12 whitespace-normal">{t("runtime.runtimeCategoryInventory.nameId")}</TableHead><TableHead className="w-20 whitespace-normal">{category === "cloud" ? t("environment.developmentEnvironmentsPage.ownership") : t("runtime.runtimeCategoryInventory.initiator")}</TableHead><TableHead className="w-2/12 whitespace-normal">{category === "workflow" ? t("runtime.runtimeCategoryInventory.linkedTask") : category === "agents" ? t("runtime.runtimeCategoryInventory.orchestrationRun") : t("runtime.runtimeCategoryInventory.configurationRegistration")}</TableHead><TableHead className="w-2/12 whitespace-normal">{category === "workflow" || category === "agents" ? t("runtime.runtimeCategoryInventory.resourceStatusRunStatus") : t("workflow.worknodeInspector.status")}</TableHead><TableHead className="w-3/12 whitespace-normal">{t("runtime.runtimeCategoryInventory.additionalDetails")}</TableHead><TableHead className="w-28 whitespace-normal text-right">{t("cowork.agentCoworkPage.actions")}</TableHead></TableRow></TableHeader><TableBody>{visible.map((item) => <TableRow key={item.id}><TableCell className="min-w-0 overflow-hidden"><span className="block truncate font-medium" title={item.name}>{item.name}</span><code className="block truncate text-2xs text-muted-foreground" title={item.id}>{item.id}</code></TableCell><TableCell className="min-w-0 overflow-hidden"><span className="block truncate" title={item.owner}>{item.owner}</span></TableCell><TableCell className="min-w-0 overflow-hidden"><span className="block truncate" title={item.relation}>{item.relation}</span></TableCell><TableCell className="min-w-0 overflow-hidden"><span className="block truncate" title={item.state}>{item.state}</span></TableCell><TableCell className="min-w-0 overflow-hidden"><span className="block truncate" title={item.detail}>{item.detail}</span></TableCell><TableCell className="text-right">{item.href ? <TableActions><TableActionButton asChild><Link to={item.href}><Eye aria-hidden="true" />{t("runtime.runtimeCategoryInventory.viewTaskRuntimeDetails")}</Link></TableActionButton></TableActions> : <span className="text-xs text-muted-foreground">—</span>}</TableCell></TableRow>)}</TableBody></Table>{!visible.length && <p className="p-8 text-center text-sm text-muted-foreground">{rows.length ? t("runtime.runtimeCategoryInventory.noMatchingRuntimeResources") : t("runtime.runtimeCategoryInventory.noValueRecordsInTheCurrentScope", { value1: current.label })}</p>}</div>}
      </TabsContent>
    </Tabs>
  </section>;
}
