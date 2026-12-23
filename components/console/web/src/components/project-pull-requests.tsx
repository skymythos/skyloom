import { useState } from "react";
import { GitPullRequest, Search } from "lucide-react";
import type { ChatProjectThread } from "../api/chat-projects";
import { isResourceAccessError } from "../api/errors";
import { listProjectPullRequests } from "../api/project-pull-requests";
import type { ProjectPullRequest } from "../lib/project-pull-requests";
import { executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useConsoleStateQuery as useQuery } from "./console-state-provider";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { useI18n } from "./use-i18n";

type Props = { workspaceId: string; projectId: string; threads: ChatProjectThread[]; environment: ExecutionEnvironment; onOpen: (thread: ChatProjectThread, workspace: boolean) => void };
export function ProjectPullRequests(props: Props) {
  const { t } = useI18n();
  const [search, setSearch] = useState("");
  const [searchOpen, setSearchOpen] = useState(false);
  const query = useQuery({ queryKey: ["project-pull-requests", props.workspaceId, executionEnvironmentKey(props.environment), props.projectId, props.threads.map(thread => `${thread.id}:${thread.updatedAt}`).sort().join("|")], queryFn: () => listProjectPullRequests(props), retry: false });
  const data = isResourceAccessError(query.error) ? undefined : query.data;
  const items = (data?.items ?? []).filter(item => `${item.title} ${item.repository} ${item.number}`.toLocaleLowerCase().includes(search.toLocaleLowerCase()));
  return <div className="min-w-0 space-y-2 p-3" data-slot="project-pull-requests">
    <div className="flex items-center gap-2 text-2xs text-muted-foreground"><span className="mr-auto">{data && t("chat.threadHub.prCount", { count: data.items.length })}</span><Button size="icon" variant="ghost" className="size-7" aria-label={t("chat.threadHub.prSearch")} aria-expanded={searchOpen} onClick={() => setSearchOpen(value => !value)}><Search className="size-3.5" /></Button><Button size="xs" variant="ghost" disabled={query.isFetching} onClick={() => void query.refetch()}>{t("chat.threads.refresh")}</Button></div>
    {searchOpen && <Input autoFocus aria-label={t("chat.threadHub.prSearch")} placeholder={t("chat.threadHub.prSearch")} value={search} onChange={event => setSearch(event.target.value)} />}
    {query.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
    {query.isError && <p role="alert" className="text-xs text-destructive">{formatTranslatedError(t, query.error)}</p>}
    {Boolean(data?.failedThreadIds.length) && <p role="status" className="text-xs text-warning">{t("chat.threadHub.prPartial")}</p>}
    {data && <>{(["open", "merged", "closed", "unknown"] as const).map(status => { const group = items.filter(item => item.status === status); return group.length ? <section key={status} aria-label={t(`chat.threadHub.prStatus.${status}`)}><p className="rounded-lg bg-muted/40 px-2 py-1 text-xs">{t(`chat.threadHub.prStatus.${status}`)} <span className="text-muted-foreground">{group.length}</span></p>{group.map(item => <PullRequestRow key={item.url} item={item} threads={props.threads} onOpen={props.onOpen} />)}</section> : null; })}{!items.length && <p className="px-2 py-3 text-xs text-muted-foreground">{t(search ? "chat.threadHub.prNoResults" : "chat.threadHub.prEmpty")}</p>}<p className="px-2 pt-2 text-2xs leading-5 text-muted-foreground">{t("chat.threadHub.prSourceHint")}</p></>}
  </div>;
}
function PullRequestRow({ item, threads, onOpen }: { item: ProjectPullRequest; threads: ChatProjectThread[]; onOpen: Props["onOpen"] }) {
  const { t } = useI18n();
  return <article aria-label={item.title} className="min-w-0 border-b border-border px-2 py-3 last:border-0">
    <div className="flex min-w-0 items-start gap-2"><GitPullRequest className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" /><div className="min-w-0 flex-1 space-y-1">
      <div className="flex min-w-0 items-center gap-2"><a href={item.url} target="_blank" rel="noopener noreferrer" className="block min-w-0 flex-1 truncate rounded text-xs font-medium hover:underline focus-visible:ring-2 focus-visible:ring-ring" title={item.title}>{item.title}</a>{item.additions !== undefined && <span className="shrink-0 text-2xs text-success">+{item.additions}</span>}{item.deletions !== undefined && <span className="shrink-0 text-2xs text-destructive">−{item.deletions}</span>}</div>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-2xs text-muted-foreground"><span className="break-all">{item.repository} #{item.number}</span><span>{t(`chat.threadHub.prStatus.${item.status}`)}</span>{item.checks && <span>{t(`chat.threadHub.checks.${item.checks}`)}</span>}{item.review && <span>{t(`chat.threadHub.review.${item.review}`)}</span>}</div>
      {(item.sourceBranch || item.targetBranch) && <p className="truncate text-2xs text-muted-foreground">{item.sourceBranch} → {item.targetBranch}</p>}
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-2xs"><span className="text-muted-foreground">{t("chat.threadHub.prSources")}</span>{item.sourceThreadIds.map(id => { const thread = threads.find(candidate => candidate.id === id); return thread ? <Button key={id} variant="ghost" size="xs" className="h-auto max-w-full justify-start px-1 py-0 text-2xs font-normal" onClick={() => onOpen(thread, false)}><span className="truncate">↗ {thread.title}{thread.archived ? ` · ${t("chat.threads.closed")}` : ""}</span></Button> : null; })}
      {item.files && <details className="text-2xs"><summary className="cursor-pointer">{t("chat.threadHub.changes", { count: item.files.length })}</summary><ul className="space-y-1 pt-2">{item.files.map(file => <li key={file.path} className="flex gap-2"><span className="min-w-0 flex-1 break-all font-mono">{file.path}</span><span className="text-success">+{file.additions}</span><span className="text-destructive">−{file.deletions}</span></li>)}</ul></details>}</div>
    </div></div>
  </article>;
}
