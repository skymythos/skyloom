import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { GitBranch, RefreshCw } from "lucide-react";
import { lazy, Suspense, useState } from "react";
import { getSessionRepositoryChanges, getSessionRepositoryDiff, listSessionRepositories } from "../lib/http-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import type { RepositoryChangeStatus } from "../lib/session-repository-api";
import { Button } from "./ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";

const CodeEditor = lazy(() => import("./session-code-editor").then((module) => ({ default: module.SessionCodeEditor })));
const statusLabels = (t: Translator = fallbackTranslator): Record<RepositoryChangeStatus, string> => ({ added: t("chat.sessionRepositoryChanges.added"), modified: t("chat.sessionRepositoryChanges.modified"), deleted: t("chat.sessionRepositoryChanges.delete"), renamed: t("chat.sessionRepositoryChanges.rename"), untracked: t("chat.sessionRepositoryChanges.untracked"), conflicted: t("chat.sessionRepositoryChanges.conflict"), typechanged: t("chat.sessionRepositoryChanges.typeChanges") });
const ignoreEdit = () => {};
export interface SessionRepositoryAccess {
  cacheScope?: string;
  list: typeof listSessionRepositories;
  changes: typeof getSessionRepositoryChanges;
  diff: typeof getSessionRepositoryDiff;
}
const defaultAccess: SessionRepositoryAccess = {
  list: (...args) => listSessionRepositories(...args),
  changes: (...args) => getSessionRepositoryChanges(...args),
  diff: (...args) => getSessionRepositoryDiff(...args),
};

export function SessionRepositoryChanges({ workspaceId, conversationId, selectedRepository: controlledRepository, onRepositoryChange, access = defaultAccess, pollInterval = 15_000 }: { workspaceId: string; conversationId: string; selectedRepository?: string; onRepositoryChange?: (repository?: string) => void; access?: SessionRepositoryAccess; pollInterval?: number | false }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const scopePart = access.cacheScope ? [access.cacheScope] : [];
  const queryRoot = ["chat-session-git", workspaceId, conversationId, ...scopePart];
  const [localRepository, setLocalRepository] = useState("");
  const selectedRepository = controlledRepository ?? localRepository;
  const setSelectedRepository = (value: string) => { setLocalRepository(value); onRepositoryChange?.(value); };
  const repositories = useQuery({ queryKey: [...queryRoot, "repositories"], queryFn: () => access.list(workspaceId, conversationId), retry: false, refetchInterval: adaptivePollInterval({ baseMs: typeof pollInterval === "number" ? Math.max(pollInterval, 30_000) : 30_000, maxMs: 120_000, when: () => pollInterval !== false }) });
  const repository = repositories.data?.repositories.find((item) => item.path === selectedRepository) ?? (controlledRepository ? undefined : repositories.data?.repositories[0]);
  return <section aria-label={t("chat.sessionRepositoryChanges.repositoryGitChanges")} className="@container/git flex h-full min-h-0 min-w-0 flex-col">
    <div className="flex min-w-0 shrink-0 items-center gap-2 border-b border-border px-3 py-2">
      <GitBranch size={15} className="shrink-0 text-muted-foreground" />
      <Select value={repository?.path ?? ""} onValueChange={setSelectedRepository} disabled={!repository || repositories.isError}>
        <SelectTrigger aria-label={t("chat.sessionRepositoryChanges.selectRepository")} className="min-w-0 flex-1"><SelectValue placeholder={t("chat.sessionRepositoryChanges.selectRepository")} /></SelectTrigger>
        <SelectContent>{repositories.data?.repositories.map((item) => <SelectItem key={item.path} value={item.path}>{item.path}</SelectItem>)}</SelectContent>
      </Select>
      <Button variant="ghost" size="icon" aria-label={t("chat.sessionRepositoryChanges.refreshRepositoryChanges")} disabled={repositories.isFetching} onClick={() => void client.invalidateQueries({ queryKey: ["chat-session-git", workspaceId, conversationId] })}><RefreshCw size={14} /></Button>
    </div>
    {repositories.isPending ? <ReviewState title={t("chat.sessionRepositoryChanges.lookingForGitRepository")} /> : repositories.isError ? <ReviewState title={t("chat.sessionRepositoryChanges.unableToReadRepository")} description={t("chat.sessionRepositoryChanges.pleaseConfirmThatTheDevelopmentMachineIs")} retry={() => void repositories.refetch()} /> : !repository ? <ReviewState title={t("chat.sessionRepositoryChanges.noGitRepositoryYet")} description={t("chat.sessionRepositoryChanges.changesCanBeReviewedHereAfterCloning")} /> : <>
      {repositories.data?.truncated && <p role="status" className="shrink-0 px-3 py-2 text-xs text-warning">{t("chat.sessionRepositoryChanges.theRepositoryDirectoryIsTooLargeAnd")}</p>}
      <RepositoryReview key={`${workspaceId}/${conversationId}/${access.cacheScope ?? "session"}/${repository.path}`} workspaceId={workspaceId} conversationId={conversationId} scopePart={scopePart} repositoryPath={repository.path} access={access} pollInterval={pollInterval} />
    </>}
  </section>;
}

function RepositoryReview({ workspaceId, conversationId, scopePart, repositoryPath, access, pollInterval }: { workspaceId: string; conversationId: string; scopePart: string[]; repositoryPath: string; access: SessionRepositoryAccess; pollInterval: number | false }) {
  const { t } = useI18n();
  const [selectedPath, setSelectedPath] = useState("");
  const changes = useQuery({ queryKey: ["chat-session-git", workspaceId, conversationId, ...scopePart, repositoryPath, "changes"], queryFn: () => access.changes(workspaceId, conversationId, repositoryPath), retry: false, refetchInterval: adaptivePollInterval({ baseMs: typeof pollInterval === "number" ? pollInterval : 15_000, maxMs: 60_000, when: () => pollInterval !== false }) });
  const file = changes.data?.files.find((item) => item.path === selectedPath) ?? changes.data?.files[0];
  if (changes.isPending) return <ReviewState title={t("chat.sessionRepositoryChanges.loadingChanges")} />;
  if (changes.isError) return <ReviewState title={t("chat.sessionRepositoryChanges.unableToReadRepositoryChanges")} description={t("chat.sessionRepositoryChanges.theRepositoryMayHaveMovedOrIs")} retry={() => void changes.refetch()} />;
  const repository = changes.data.repository;
  return <>
    <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b border-border px-3 py-2 text-xs text-muted-foreground">
      <span className="min-w-0 truncate" title={repository.branch}>{repository.branch === "HEAD" || repository.branch === "detached" || !repository.branch ? t("chat.sessionRepositoryChanges.detachedHEAD") : repository.branch}</span>
      <span>{repository.head ? t("chat.sessionRepositoryChanges.headWorkspace", { value1: repository.head.slice(0, 8) }) : t("chat.sessionRepositoryChanges.noCommitsYetWorkspace")}</span>
      <span>{t("chat.sessionRepositoryChanges.changedFiles", { value1: changes.data.files.length })}</span>
      <span className="w-full">{t("chat.sessionRepositoryChanges.containsStagedUnstagedAndUntrackedFilesDoes")}</span>
    </div>
    {changes.data.truncated && <p role="status" className="shrink-0 px-3 py-2 text-xs text-warning">{t("chat.sessionRepositoryChanges.theFileListHasExceededTheUpper")}</p>}
    {!file ? <ReviewState title={t("chat.sessionRepositoryChanges.noChangesToTheWorkspace")} description={t("chat.sessionRepositoryChanges.consistentWithTheCurrentHEADThereAre")} /> : <Tabs orientation="vertical" value={file.path} onValueChange={setSelectedPath} className="grid min-h-0 min-w-0 flex-1 grid-rows-[auto_minmax(0,1fr)] @min-[640px]/git:grid-cols-[220px_minmax(0,1fr)] @min-[640px]/git:grid-rows-1">
      <TabsList variant="list" aria-label={t("chat.sessionRepositoryChanges.changeFile")} className="max-h-36 min-h-0 min-w-0 overflow-y-auto border-b border-border @min-[640px]/git:max-h-none @min-[640px]/git:border-r @min-[640px]/git:border-b-0">
        {changes.data.files.map((item) => <TabsTrigger variant="list" key={item.path} value={item.path} aria-label={`${item.path} ${statusLabels(t)[item.status] ?? item.status}`} title={item.oldPath ? `${item.oldPath} → ${item.path}` : item.path}>
          <span className="min-w-0 flex-1 truncate font-mono">{item.path}</span><span className="shrink-0 text-2xs">{statusLabels(t)[item.status] ?? item.status}</span>
        </TabsTrigger>)}
      </TabsList>
      {changes.data.files.map((item) => <TabsContent key={item.path} value={item.path} className="flex min-h-0 min-w-0 flex-col overflow-hidden data-[state=inactive]:hidden">
        {file.path === item.path && <RepositoryFileDiff workspaceId={workspaceId} conversationId={conversationId} repositoryPath={repositoryPath} path={item.path} access={access} pollInterval={pollInterval} />}
      </TabsContent>)}
    </Tabs>}
  </>;
}

function RepositoryFileDiff({ workspaceId, conversationId, repositoryPath, path, access, pollInterval }: { workspaceId: string; conversationId: string; repositoryPath: string; path: string; access: SessionRepositoryAccess; pollInterval: number | false }) {
  const { t } = useI18n();
  const result = useQuery({ queryKey: ["chat-session-git", workspaceId, conversationId, repositoryPath, "diff", path], queryFn: () => access.diff(workspaceId, conversationId, repositoryPath, path), retry: false, refetchInterval: adaptivePollInterval({ baseMs: typeof pollInterval === "number" ? pollInterval : 15_000, maxMs: 60_000, when: () => pollInterval !== false }) });
  if (result.isPending) return <ReviewState title={t("chat.sessionRepositoryChanges.loadingFileDifferences")} />;
  if (result.isError) return <ReviewState title={t("chat.sessionRepositoryChanges.unableToReadFileDifferences")} description={t("chat.sessionRepositoryChanges.theFileMayHaveChangedPleaseRefresh")} retry={() => void result.refetch()} />;
  const diff = result.data;
  return <>
    <div className="shrink-0 border-b border-border px-3 py-2">
      <p className="truncate font-mono text-xs" title={diff.oldPath ? `${diff.oldPath} → ${diff.path}` : diff.path}>{diff.oldPath ? `${diff.oldPath} → ${diff.path}` : diff.path}</p>
      <p className="mt-1 text-xs text-muted-foreground">{t("chat.sessionRepositoryChanges.headAndWorkspaceReadOnly", { value1: statusLabels(t)[diff.status] ?? diff.status })}</p>
    </div>
    {diff.status === "conflicted" && <p role="status" className="shrink-0 px-3 py-2 text-xs text-warning">{t("chat.sessionRepositoryChanges.theFileHasAMergeConflictHEAD")}</p>}
    {diff.truncated ? <ReviewState title={t("chat.sessionRepositoryChanges.theFileIsTooLargeToFully")} description={t("chat.sessionRepositoryChanges.pleaseViewTheFullDiffOnYour")} /> : diff.binary ? <ReviewState title={t("chat.sessionRepositoryChanges.binaryFileChanged")} description={t("chat.sessionRepositoryChanges.thisFileDoesNotSupportTextDiff")} /> : diff.original === diff.modified ? <ReviewState title={t("chat.sessionRepositoryChanges.textContentIsIdentical")} description={t("chat.sessionRepositoryChanges.theFileMayOnlyHaveAPath")} /> : <div className="min-h-0 min-w-0 flex-1 overflow-hidden" data-slot="repository-diff">
      <Suspense fallback={<ReviewState title={t("chat.sessionRepositoryChanges.loadingDiffEditor")} />}><CodeEditor path={`${workspaceId}/${conversationId}/${repositoryPath}/${path}`} original={diff.original} value={diff.modified} readOnly minimap={false} referencePath={path} onError={ignoreEdit} onChange={ignoreEdit} onSave={ignoreEdit} /></Suspense>
    </div>}
  </>;
}

function ReviewState({ title, description, retry }: { title: string; description?: string; retry?: () => void }) {
  const { t } = useI18n();
  return <div className="min-h-0 min-w-0 flex-1 overflow-auto px-4 py-6 text-sm" role={retry ? "alert" : "status"}><p className="font-medium">{title}</p>{description && <p className="mt-2 text-xs leading-5 text-muted-foreground">{description}</p>}{retry && <Button variant="outline" size="sm" className="mt-3" onClick={retry}>{t("chat.sessionRepositoryChanges.retry")}</Button>}</div>;
}
