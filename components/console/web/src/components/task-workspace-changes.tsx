import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useState } from "react";
import { taskWorkspaceRequest, taskTargetKey, type TaskWorkspaceTarget } from "../lib/task-workspace-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import type { RepositoryChanges, RepositoryDiff } from "../lib/session-repository-api";
import { Button } from "./ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";
const CodeEditor = lazy(() => import("./session-code-editor").then(module => ({ default: module.SessionCodeEditor })));
const ignore = () => {};

export function TaskWorkspaceChanges({ target, active = true }: { target: TaskWorkspaceTarget; active?: boolean }) {
  const { t } = useI18n();
  const [selected, setSelected] = useState("");
  const changes = useQuery({ queryKey: ["task-workspace-diff", taskTargetKey(target)], queryFn: async () => (await taskWorkspaceRequest<RepositoryChanges>(target, "code", "changes", {})).payload, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => active }) });
  if (!changes.data) return <div className="p-4 text-xs" role={changes.error ? "alert" : "status"}>{changes.error ? t("taskWorkspace.changesReadFailed") : t("taskWorkspace.readingChanges")}{changes.error && <Button variant="ghost" size="sm" onClick={() => void changes.refetch()}>{t("taskWorkspace.retry")}</Button>}</div>;
  const file = changes.data.files.find(row => row.path === selected) ?? changes.data.files[0];
  if (!file) return <p role="status" className="p-4 text-xs text-muted-foreground">{t("taskWorkspace.clean")}</p>;
  return <div className="flex h-full min-h-0 flex-col">
    <p className="shrink-0 border-b border-border px-3 py-2 text-xs text-muted-foreground">{t("taskWorkspace.currentHeadAndWorkspace")}</p>
    <Tabs orientation="vertical" value={file.path} onValueChange={setSelected} className="grid min-h-0 min-w-0 flex-1 grid-cols-[minmax(0,1fr)_minmax(0,3fr)]">
      <TabsList variant="list" aria-label={t("taskWorkspace.changedFiles")} className="min-h-0 min-w-0 overflow-auto border-r border-border">{changes.data.files.map(row => <TabsTrigger variant="list" key={row.path} value={row.path} title={row.path}><span className="min-w-0 flex-1 truncate font-mono">{row.path}</span><span className="text-3xs">{row.status}</span></TabsTrigger>)}</TabsList>
      <TabsContent value={file.path} className="min-h-0 min-w-0 overflow-hidden"><TaskFileDiff key={file.path} target={target} path={file.path} active={active} /></TabsContent>
    </Tabs>
  </div>;
}
function TaskFileDiff({ target, path, active }: { target: TaskWorkspaceTarget; path: string; active: boolean }) {
  const { t } = useI18n();
  const diff = useQuery({ queryKey: ["task-workspace-diff", taskTargetKey(target), path], queryFn: async () => (await taskWorkspaceRequest<RepositoryDiff>(target, "code", "diff", { path })).payload, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => active }) });
  if (!diff.data) return <p role={diff.error ? "alert" : "status"} className="p-4 text-xs">{diff.error ? t("taskWorkspace.diffReadFailed") : t("taskWorkspace.readingDiff")}</p>;
  if (diff.data.binary || diff.data.truncated) return <p role="status" className="p-4 text-xs">{t("taskWorkspace.binaryDiff")}</p>;
  return <Suspense fallback={<p role="status" className="p-4 text-xs">{t("taskWorkspace.loadingDiff")}</p>}><CodeEditor path={path} original={diff.data.original} value={diff.data.modified} readOnly minimap={false} referencePath={path} onChange={ignore} onSave={ignore} onError={ignore} /></Suspense>;
}
