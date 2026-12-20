import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, Plus } from "lucide-react";
import { PersonalEnvironmentFields } from "../components/fusion-agents/personal-environment-fields";
import { PersonalVariableBatchDialog } from "../components/fusion-agents/personal-variable-batch-dialog";
import { PageColumn, PageFrame, PageHeader, PageSearch, PageSection, PageState, PageToolbar } from "../components/product/page";
import { QueryState } from "../components/query-state";
import { Alert, AlertDescription, AlertTitle } from "../components/ui/alert";
import { AlertDialog } from "../components/ui/alert-dialog";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { useCurrentIdentity } from "../lib/auth-api";
import { getPersonalLogicalEnvironment, listEnvironmentVariables, type EnvironmentVariable, type LogicalEnvironment } from "../lib/environment-config-api";
import { personalMCPConnectorPath, type PersonalMCPRequirement } from "../lib/personal-environment-requirements";
import { usePersonalEnvironmentVariables, usePersonalVariableDeletion, type PersonalEnvironmentEditor } from "../lib/use-personal-environment-variables";
import { formatTranslatedError } from "../lib/i18n-errors";
import { usePersonalMCPRequirements } from "./personal-environment-mcps";
import { PersonalEnvironmentTable } from "./personal-environment-table";

export function PersonalEnvironmentPage() {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const userId = identity.data?.userId;
  const personal = useQuery({ queryKey: ["environment-config", "personal", userId], queryFn: getPersonalLogicalEnvironment, enabled: !!userId, staleTime: Infinity, retry: false });
  const variables = useQuery({ queryKey: ["environment-config", "variables", personal.data?.id, userId], queryFn: () => listEnvironmentVariables(personal.data!.id), enabled: !!personal.data && !!userId, retry: false });
  return <PageFrame><PageColumn variant="settings" className="max-w-5xl">
    {(!personal.data || !variables.data) && <PageHeader breadcrumb={t("catalog.paired.productShell.personalAccount")} title={t("environment.bindings.personalTitle")} description={t("environment.bindings.personalDescription")} />}
    <QueryState query={identity} isEmpty={false} empty={{ title: t("environment.bindings.loadFailed") }}><QueryState query={personal} isEmpty={false} empty={{ title: t("environment.bindings.loadFailed") }}><QueryState query={variables} isEmpty={false} empty={{ title: t("environment.bindings.loadFailed") }}>
      {personal.data && variables.data && userId && <PersonalEnvironmentContent key={`${userId}:${personal.data.id}`} environment={personal.data} variables={variables.data} userId={userId} />}
    </QueryState></QueryState></QueryState>
  </PageColumn></PageFrame>;
}

type ContentProps = { environment: LogicalEnvironment; variables: EnvironmentVariable[]; userId: string };
function PersonalEnvironmentContent({ environment, variables, userId }: ContentProps) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<EnvironmentVariable>();
  const editor = usePersonalEnvironmentVariables(workspaceId, userId, environment.id, variables);
  const view = usePersonalEnvironmentView(variables, editor.dirtyKeys);
  const requirements = usePersonalMCPRequirements(workspaceId, userId, view.mcpId);
  const active = view.mcpId ? requirements.active : requirements.groups[0];
  const keys = [...new Set([...requirements.groups.flatMap(group => group.variables.map(variable => variable.key)), ...variables.map(variable => variable.key), ...Object.keys(editor.drafts)])];
  const submission = usePersonalEnvironmentSubmission(view.byMCP, active, editor, requirements);
  return <div className="grid gap-5">
    <PersonalEnvironmentHeader active={active} byMCP={view.byMCP} workspaceId={workspaceId} pending={editor.pending} disabled={submission.disabled} dirtyCount={submission.dirtyCount} onSave={submission.save} />
    <PersonalEnvironmentContext active={view.byMCP ? active : undefined} />
    {editor.error && !adding && <p role="alert" className="text-xs text-destructive">{editor.error}</p>}
    <Tabs value={view.byMCP ? "mcp" : "all"} onValueChange={value => view.tab(value, requirements.groups[0]?.id)}>
      <TabsList variant="underline" aria-label={t("environment.bindings.usedBy")}><TabsTrigger variant="underline" value="mcp">{t("personalEnvironment.byMCP")}</TabsTrigger><TabsTrigger variant="underline" value="all">{t("personalEnvironment.all")}<span className="text-3xs text-muted-foreground">{keys.length}</span></TabsTrigger></TabsList>
      <QueryState query={requirements.catalog} isEmpty={false} empty={{ title: t("environment.bindings.loadFailed") }}>
        <TabsContent value="mcp" className="pt-5">
          <PersonalEnvironmentMCP active={active} mcpId={view.mcpId} requirements={requirements} variables={variables} editor={editor} onChange={id => view.tab("mcp", id)} />
        </TabsContent>
        <TabsContent value="all" className="pt-2"><PersonalEnvironmentAllVariables keys={keys} groups={requirements.groups} variables={variables} editor={editor} workspaceId={workspaceId} view={view} onAdd={() => setAdding(true)} onDelete={setDeleting} /></TabsContent>
      </QueryState>
    </Tabs>
    {adding && <PersonalVariableBatchDialog open existingKeys={keys} onClose={() => setAdding(false)} onSave={editor.create} />}
    <PersonalEnvironmentDelete variable={deleting} workspaceId={workspaceId} userId={userId} environmentId={environment.id} onClose={() => setDeleting(undefined)} />
  </div>;
}

function usePersonalEnvironmentSubmission(byMCP: boolean, active: PersonalMCPRequirement | undefined, editor: PersonalEnvironmentEditor, requirements: ReturnType<typeof usePersonalMCPRequirements>) {
  const navigate = useNavigate();
  const { workspaceId = "" } = useParams();
  const keys = byMCP ? active?.variables.map(variable => variable.key) ?? [] : editor.dirtyKeys;
  const dirtyCount = editor.dirtyKeys.filter(key => keys.includes(key)).length;
  const dirty = dirtyCount > 0;
  const unavailable = byMCP && (!active || requirements.selected.isError);
  return {
    dirtyCount,
    disabled: !dirty || unavailable || !requirements.catalog.isSuccess,
    save: () => editor.save(keys, byMCP && active ? () => navigate(personalMCPConnectorPath(workspaceId, active.id)) : undefined),
  };
}

type HeaderProps = { active?: PersonalMCPRequirement; byMCP: boolean; workspaceId: string; pending: boolean; disabled: boolean; dirtyCount: number; onSave: () => void };
function PersonalEnvironmentHeader({ active, byMCP, workspaceId, pending, disabled, dirtyCount, onSave }: HeaderProps) {
  const { t } = useI18n();
  const current = byMCP ? active : undefined;
  const breadcrumb = current
    ? <Link className="inline-flex items-center gap-1" to={personalMCPConnectorPath(workspaceId, current.id)}><ArrowLeft className="size-3" />{t("personalEnvironment.back", { name: current.name })}</Link>
    : t("catalog.paired.productShell.personalAccount");
  return <PageHeader breadcrumb={breadcrumb} title={t("environment.bindings.personalTitle")} description={t("environment.bindings.personalDescription")} actions={
    <>
      {dirtyCount > 0 && <Badge tone="info">{t("personalEnvironment.unsavedCount", { count: dirtyCount })}</Badge>}
      <SaveButton type="button" pending={pending} disabled={disabled} onClick={onSave}>{current ? t("personalEnvironment.saveReturn", { name: current.name }) : t("personalEnvironment.save")}</SaveButton>
    </>
  } />;
}
function PersonalEnvironmentContext({ active }: { active?: PersonalMCPRequirement }) {
  const { t } = useI18n();
  return active && <Alert><AlertTitle>{t("personalEnvironment.context", { name: active.name })}</AlertTitle><AlertDescription>{t("personalEnvironment.contextHelp")}</AlertDescription></Alert>;
}
type MCPProps = { active?: PersonalMCPRequirement; mcpId: string; requirements: ReturnType<typeof usePersonalMCPRequirements>; variables: EnvironmentVariable[]; editor: PersonalEnvironmentEditor; onChange: (id: string) => void };
function PersonalEnvironmentMCP({ active, mcpId, requirements, variables, editor, onChange }: MCPProps) {
  const { t } = useI18n();
  if (mcpId && requirements.selected.isPending) return <PageState kind="loading" title={t("common.loading")} />;
  if (mcpId && requirements.selected.isError) return <PageState kind="error" title={t("personalEnvironment.notAvailable")} action={<Button variant="outline" onClick={() => void requirements.selected.refetch()}>{t("common.retry")}</Button>} />;
  if (!active) return <PageState kind={mcpId ? "error" : "empty"} title={t(mcpId ? "personalEnvironment.notAvailable" : "personalEnvironment.noMCP")} />;
  return <>
    <div className="mb-5"><SelectControl ariaLabel={t("personalEnvironment.selectMCP")} value={active.id} placeholder={t("personalEnvironment.selectMCP")} options={requirements.groups.map(group => ({ value: group.id, label: group.name }))} onChange={onChange} triggerClassName="w-64" /></div>
    <PageSection title={active.name}><PersonalEnvironmentFields fields={active.variables} variables={variables} editor={editor} /></PageSection>
  </>;
}

function usePersonalEnvironmentView(variables: EnvironmentVariable[], dirtyKeys: string[]) {
  const [params, setParams] = useSearchParams();
  const patch = (change: (next: URLSearchParams) => void) => { const next = new URLSearchParams(params); change(next); setParams(next, { replace: true }); };
  const query = params.get("q") ?? "", status = params.get("status") ?? "all";
  const matches = (key: string, groups: PersonalMCPRequirement[]) => {
    const owners = groups.filter(group => group.variables.some(variable => variable.key === key));
    const ready = variables.find(variable => variable.key === key)?.resolution.status === "resolved";
    const statuses: Record<string, boolean> = { all: true, missing: !ready, saved: ready, dirty: dirtyKeys.includes(key), unused: owners.length === 0 };
    return statuses[status] && `${key} ${owners.map(owner => owner.name).join(" ")}`.toLocaleLowerCase().includes(query.toLocaleLowerCase());
  };
  return { mcpId: params.get("mcp") ?? "", byMCP: Boolean(params.get("mcp")) || params.get("view") === "mcp", query, status, matches,
    search: (value: string) => patch(next => { if (value) next.set("q", value); else next.delete("q"); }),
    filter: (value: string) => patch(next => { if (value === "all") next.delete("status"); else next.set("status", value); }),
    clear: () => patch(next => { next.delete("q"); next.delete("status"); }),
    tab: (value: string, id?: string) => patch(next => { next.delete("mcp"); next.delete("view"); if (value === "mcp") { if (id) next.set("mcp", id); else next.set("view", "mcp"); } }),
  };
}

type AllVariablesProps = { keys: string[]; groups: PersonalMCPRequirement[]; variables: EnvironmentVariable[]; editor: PersonalEnvironmentEditor; workspaceId: string; view: ReturnType<typeof usePersonalEnvironmentView>; onAdd: () => void; onDelete: (variable: EnvironmentVariable) => void };
function PersonalEnvironmentAllVariables({ keys, groups, variables, editor, workspaceId, view, onAdd, onDelete }: AllVariablesProps) {
  const { t } = useI18n();
  const filtered = keys.filter(key => view.matches(key, groups));
  return <><PageToolbar><PageSearch label={t("personalEnvironment.search")} placeholder={t("personalEnvironment.search")} value={view.query} onChange={event => view.search(event.target.value)} /><SelectControl width="auto" ariaLabel={t("personalEnvironment.filter")} value={view.status} placeholder={t("personalEnvironment.filterAll")} options={[{ value: "all", label: t("personalEnvironment.filterAll") }, { value: "missing", label: t("personalEnvironment.missing") }, { value: "saved", label: t("environment.bindings.ready") }, { value: "dirty", label: t("personalEnvironment.dirty") }, { value: "unused", label: t("personalEnvironment.unused") }]} onChange={view.filter} /><Button type="button" variant="outline" size="sm" className="ml-auto" disabled={editor.pending} onClick={onAdd}><Plus className="size-3.5" />{t("personalEnvironment.add")}</Button></PageToolbar>
    {filtered.length ? <PersonalEnvironmentTable keys={filtered} groups={groups} variables={variables} editor={editor} workspaceId={workspaceId} onDelete={onDelete} /> : <PageState kind="empty" title={t("personalEnvironment.noMatch")} description={t("personalEnvironment.noMatchHelp")} action={(view.query || view.status !== "all") ? <Button type="button" variant="outline" size="sm" onClick={view.clear}>{t("feedback.filteredEmpty.clear")}</Button> : undefined} />}
    <p className="mt-4 text-xs leading-5 text-muted-foreground">{t("personalEnvironment.visibleReferences")}</p>
  </>;
}
function PersonalEnvironmentDelete({ variable, workspaceId, userId, environmentId, onClose }: { variable?: EnvironmentVariable; workspaceId: string; userId: string; environmentId: string; onClose: () => void }) {
  const { t } = useI18n();
  const mutation = usePersonalVariableDeletion(workspaceId, userId, environmentId);
  return <AlertDialog open={Boolean(variable)} title={t("personalEnvironment.deleteTitle")} description={t("personalEnvironment.deleteHelp", { key: variable?.key ?? "" })} cancelLabel={t("personalEnvironment.keep")} actionLabel={t("personalEnvironment.deleteValue")} busy={mutation.isPending} onCancel={() => { mutation.reset(); onClose(); }} onAction={() => { if (variable && !mutation.isPending) mutation.mutate(variable, { onSuccess: onClose }); }}>
    {mutation.isError && <p role="alert" className="text-xs text-destructive">{formatTranslatedError(t, mutation.error, "agents.environments.dialog.saveFailed")}</p>}
  </AlertDialog>;
}
