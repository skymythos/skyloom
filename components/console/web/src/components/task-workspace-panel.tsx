import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { LocalizedError, formatTranslatedError } from "../lib/i18n-errors";
import { ExternalLink, RefreshCw } from "lucide-react";
import { resolveTaskWorkspace, taskWorkspaceRequest, taskWorkspaceAccess, type TaskWorkspaceArea } from "../lib/task-workspace-api";
import { addTaskWorkspaceReference } from "../lib/task-workspace-references";
import type { StageSnapshot } from "../lib/types";
import { SessionFilesPanel } from "./session-files-panel";
import { TaskWorkspaceChanges } from "./task-workspace-changes";
import { TaskIDEWorkspace } from "./task-workspace-ide";
import { Button } from "./ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";

type Props = { workspaceId: string; taskId: string; runtimeGeneration: number; executionGeneration?: number; stage: StageSnapshot; active?: boolean };
export function TaskWorkspacePanel(props: Props) {
  return <TaskNativeWorkspace key={`${props.workspaceId}/${props.taskId}/${props.runtimeGeneration}/${props.executionGeneration ?? 1}/${props.stage.id}/${props.stage.attempt ?? 1}`} {...props} />;
}

function TaskNativeWorkspace(props: Props) {
  const { t } = useI18n();
  const { workspaceId, taskId, stage } = props;
  const target = useQuery({ queryKey: ["task-workspace-target", workspaceId, taskId, stage.id, props.runtimeGeneration, props.executionGeneration, stage.attempt],
    queryFn: () => resolveTaskWorkspace(workspaceId, taskId, stage.id), retry: false, refetchOnWindowFocus: false, refetchOnReconnect: false });
  const [view, setView] = useState("code");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const area: TaskWorkspaceArea = view === "inputs" || view === "artifacts" ? view : "code";
  const access = useMemo(() => target.data ? taskWorkspaceAccess(target.data, area) : undefined, [target.data, area]);
  const change = async (next: string) => {
    if (busy || next === view) return;
    setBusy(true); setError(undefined);
    try { if (view === "ide" && target.data) await taskWorkspaceRequest(target.data, "code", "close_ide", {}); setView(next); }
    catch (cause) { setError(new LocalizedError("taskWorkspace.operationUnconfirmed", {}, { cause })); }
    finally { setBusy(false); }
  };
  if (!target.data || !access) return <div role={target.error ? "alert" : "status"} className="flex min-h-0 flex-1 flex-col items-center justify-center gap-3 p-6 text-xs">
    <p>{target.error ? t("taskWorkspace.unavailable") : t("taskWorkspace.resolving")}</p>
    {target.error && <Button variant="outline" size="sm" onClick={() => void target.refetch()}><RefreshCw size={14} />{t("taskWorkspace.verifyAgain")}</Button>}
  </div>;
  const identity = `task:${JSON.stringify(target.data)}:${area}`;
  return <Tabs value={view} onValueChange={value => void change(value)} className="flex size-full min-h-0 min-w-0 flex-col overflow-hidden" data-slot="task-workspace-panel">
    <header className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border px-3 py-2">
      <TabsList aria-label={t("taskWorkspace.title")} className="min-w-0">
        <TabsTrigger value="code" disabled={busy}>{t("taskWorkspace.code")}</TabsTrigger><TabsTrigger value="artifacts" disabled={busy}>{t("taskWorkspace.currentArtifacts")}</TabsTrigger><TabsTrigger value="inputs" disabled={busy}>{t("taskWorkspace.userMaterials")}</TabsTrigger><TabsTrigger value="changes" disabled={busy}>{t("taskWorkspace.fileChanges")}</TabsTrigger>
      </TabsList>
      <Button variant="ghost" size="sm" disabled={busy} onClick={() => { setBusy(true); void target.refetch().then(() => setError(undefined), cause => setError(cause)).finally(() => setBusy(false)); }} aria-label={t("taskWorkspace.verifyAgain")}><RefreshCw size={14} /></Button>
      {view !== "ide" && <Button variant="ghost" size="sm" disabled={busy} onClick={() => { setBusy(true); void taskWorkspaceRequest(target.data, "code", "close_ide", {}).then(() => setError(undefined), cause => setError(cause)).finally(() => setBusy(false)); }}>{t("taskWorkspace.closeRunningIDE")}</Button>}
      <Button variant="ghost" size="sm" disabled={busy} onClick={() => void change(view === "ide" ? "code" : "ide")}><ExternalLink size={14} />{view === "ide" ? t("taskWorkspace.returnToNativeWorkspace") : t("taskWorkspace.openInVSCode")}</Button>
    </header>
    {error !== undefined && <p role="alert" className="shrink-0 px-3 py-2 text-xs text-destructive">{formatTranslatedError(t, error, "taskWorkspace.operationUnconfirmed")}</p>}
    <div className="shrink-0 border-b border-border px-3 py-1 text-3xs text-muted-foreground">{stage.title} {t("taskWorkspace.attempt", { attempt: target.data.attempt })} · {area === "inputs" ? t("taskWorkspace.materialsBelongToTask") : t("taskWorkspace.codeAndArtifactsBelongToStage")} {t("taskWorkspace.selectionAddsToDraft")}</div>
    {["code", "artifacts", "inputs"].map(value => <TabsContent key={value} value={value} className="min-h-0 min-w-0 flex-1 overflow-hidden data-[state=inactive]:hidden">
      {view === value && <SessionFilesPanel key={area} workspaceId={workspaceId} conversationId={identity} projectId={taskId} scope={area === "inputs" ? "inputs" : "project"} fixedScope access={access}
        onReference={reference => { void addTaskWorkspaceReference(target.data, area, reference).then(() => setError(undefined), reason => setError(reason)); }} />}
    </TabsContent>)}
    <TabsContent value="changes" className="min-h-0 min-w-0 flex-1 overflow-hidden">{view === "changes" && <TaskWorkspaceChanges target={target.data} active={props.active ?? true} />}</TabsContent>
    <TabsContent value="ide" className="min-h-0 min-w-0 flex-1 overflow-hidden">{view === "ide" && <TaskIDEWorkspace {...props} />}</TabsContent>
  </Tabs>;
}
