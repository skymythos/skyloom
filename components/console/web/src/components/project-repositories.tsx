import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Info } from "lucide-react";
import type { Translator } from "../lib/i18n";
import type { ChatProject } from "../api/chat-projects";
import type { ChatRepositoryBinding } from "../lib/types";
import type { RepositoryCloneJob } from "../lib/http-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import { listProjectRepositories, listProjectRepositoryClones } from "../api/chat-project-repositories";
import { ConnectorStatusLabel } from "../pages/connector-presentation";
import { useI18n } from "./use-i18n";
import { useGitCatalog } from "./git-repositories-editor";
import { ProjectRepositoryAddPanel } from "./project-repository-add-panel";
import { ProjectRepositoryList } from "./project-repository-list";
import { ProjectRepositoryRetry } from "./project-repository-retry";
import { ProjectRepositoryRow } from "./project-repository-row";
import { cloneErrorMessage } from "./session-repository-clone-errors";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";

type Props = {
  workspaceId: string; projectId: string; environmentKey: string; archived: boolean;
  onBusyChange: (busy: boolean) => void; resourceKind?: "project" | "repository";
  project?: ChatProject; onProjectUpdated?: (project: ChatProject) => void; actionContainer?: HTMLElement | null;
};
type Checkout = Awaited<ReturnType<typeof listProjectRepositories>>["repositories"][number];

// 完整目录是唯一合并键，同名仓库与无目录证据的历史绑定不能相互覆盖。
function latestClonesByPath(jobs: RepositoryCloneJob[]) {
  const latest = new Map<string, RepositoryCloneJob>();
  for (const job of jobs) {
    const previous = latest.get(job.path);
    if (!previous || Date.parse(job.createdAt) > Date.parse(previous.createdAt) || (job.createdAt === previous.createdAt && Date.parse(job.updatedAt) > Date.parse(previous.updatedAt))) latest.set(job.path, job);
  }
  return latest;
}

function activeClone(job?: RepositoryCloneJob) { return job?.state === "queued" || job?.state === "running"; }
function failedClone(job?: RepositoryCloneJob) { return job?.state === "failed" || job?.state === "interrupted"; }
function cloneTargetBranch(t: Translator, job: RepositoryCloneJob) {
  return job.retryInput ? t("catalog.projectRepositories.targetBranch", { value0: job.retryInput.branch || t("catalog.repository.defaultBranch") }) : t("catalog.projectRepositories.targetBranchUnconfirmed");
}
function checkoutBranch(t: Translator, repository: Checkout, job?: RepositoryCloneJob) {
  if (job && (activeClone(job) || failedClone(job))) return cloneTargetBranch(t, job);
  return repository.head ? repository.branch || t("catalog.projectRepositories.noBranch") : t("catalog.projectRepositories.noCommitsYet");
}

function useRepositoryData(props: Props) {
  const { workspaceId, environmentKey, projectId } = props;
  const jobs = useQuery({ queryKey: ["project-repository-clones", workspaceId, environmentKey, projectId], queryFn: () => listProjectRepositoryClones(workspaceId, projectId, environmentKey), retry: false, refetchInterval: adaptivePollInterval({ baseMs: 2_000, idleMs: props.archived ? undefined : 10_000, maxMs: 40_000, when: (query) => Boolean(query.state.data?.jobs.some(activeClone)) }) });
  const repositories = useQuery({ queryKey: ["project-repositories", workspaceId, environmentKey, projectId], queryFn: () => listProjectRepositories(workspaceId, projectId, environmentKey), retry: false, refetchInterval: adaptivePollInterval({ baseMs: 2_000, idleMs: props.archived ? undefined : 15_000, maxMs: 60_000, when: () => Boolean(jobs.data?.jobs.some(activeClone)) }) });
  const latest = latestClonesByPath(jobs.data?.jobs ?? []);
  const checkouts = repositories.data?.repositories ?? [];
  const paths = new Set(checkouts.map(repository => repository.path));
  const pending = [...latest.values()].filter(job => !paths.has(job.path.replace(/^repositories\//, "")));
  const bindings = props.project?.repositories ?? [];
  const configured = bindings.filter(binding => !binding.directory || (!paths.has(binding.directory) && !latest.has(`repositories/${binding.directory}`)));
  const catalog = useGitCatalog(workspaceId, props.project?.userId ?? "", bindings.length ? undefined : []);
  return { jobs, repositories, latest, checkouts, pending, configured, bindings, catalog, count: checkouts.length + pending.length + configured.length };
}
type RepositoryData = ReturnType<typeof useRepositoryData>;

function BindingConnection({ binding, data }: { binding: ChatRepositoryBinding; data: RepositoryData }) {
  const { t } = useI18n();
  const entry = data.catalog.entries.find(item => item.site.id === binding.connectorId);
  return <><span>{entry?.name || binding.connectorId}</span>{entry ? <ConnectorStatusLabel status={entry.status} /> : <span>{t(data.catalog.loading ? "common.loading" : "gitRepositories.bindingUnavailable")}</span>}</>;
}

function CloneRecovery({ job, props, data, busy, setBusy }: { job: RepositoryCloneJob; props: Props; data: RepositoryData; busy: boolean; setBusy: (value: boolean) => void }) {
  return <><p className="text-xs text-destructive">{cloneErrorMessage(job.errorCode)}</p>{!props.archived && <ProjectRepositoryRetry workspaceId={props.workspaceId} projectId={props.projectId} environmentKey={props.environmentKey} job={job} existingDirectories={data.checkouts.map(repository => repository.path)} disabled={busy} onBusyChange={setBusy} />}</>;
}

function RepositoryItems({ props, data, busy, setBusy }: { props: Props; data: RepositoryData; busy: boolean; setBusy: (value: boolean) => void }) {
  const { t } = useI18n();
  const bindingFor = (path: string) => data.bindings.find(binding => binding.directory === path);
  const progressFor = (job?: RepositoryCloneJob) => activeClone(job) ? data.repositories.data?.cloneProgress?.find(progress => progress.id === job!.id && progress.path === job!.path) : undefined;
  const additionalRows = [...data.pending.map(job => {
    const directory = job.path.replace(/^repositories\//, "");
    const binding = bindingFor(directory);
    return { path: directory, content: <ProjectRepositoryRow name={directory.split("/").at(-1)!} path={job.path} url={binding?.repositoryUrl || job.retryInput?.url} branch={cloneTargetBranch(t, job)} state={job.state} progress={progressFor(job)} connection={binding && <BindingConnection binding={binding} data={data} />}>{failedClone(job) && <CloneRecovery job={job} props={props} data={data} busy={busy} setBusy={setBusy} />}</ProjectRepositoryRow> };
  }), ...data.configured.map((binding, index) => ({ path: binding.directory ?? `binding:${binding.connectorId}:${index}`, content: <ProjectRepositoryRow name={binding.fullName || binding.repositoryUrl} path={binding.directory ? `repositories/${binding.directory}` : undefined} url={binding.repositoryUrl} branch={t("catalog.projectRepositories.targetBranch", { value0: t("catalog.repository.defaultBranch") })} state="configured" connection={<BindingConnection binding={binding} data={data} />} /> }))];
  return <>
    <ProjectRepositoryList key={`${props.workspaceId}:${props.environmentKey}:${props.projectId}`} workspaceId={props.workspaceId} projectId={props.projectId} environmentKey={props.environmentKey} repositories={data.checkouts} additionalRows={additionalRows} detachedRepositories={data.repositories.data?.detachedRepositories ?? props.project?.detachedRepositories ?? []} project={props.project} onUpdated={props.onProjectUpdated} onBusyChange={setBusy} disabled={busy || props.archived} renderStatus={() => null} renderRow={(repository, action) => {
      const job = data.latest.get(`repositories/${repository.path}`);
      const binding = bindingFor(repository.path);
      const state = activeClone(job) || failedClone(job) ? job!.state : repository.head && data.jobs.isSuccess ? "available" : undefined;
      return <ProjectRepositoryRow name={repository.name} path={`repositories/${repository.path}`} url={binding?.repositoryUrl || job?.retryInput?.url} branch={checkoutBranch(t, repository, job)} state={state} progress={progressFor(job)} connection={binding && <BindingConnection binding={binding} data={data} />} actions={action}>{job && failedClone(job) && <CloneRecovery job={job} props={props} data={data} busy={busy} setBusy={setBusy} />}</ProjectRepositoryRow>;
    }} />
  </>;
}

export function ProjectRepositories(props: Props) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [triggerContainer, setTriggerContainer] = useState<HTMLDivElement | null>(null);
  const setSubmitting = (value: boolean) => { setBusy(value); props.onBusyChange(value); };
  const data = useRepositoryData(props);
  const loaded = data.repositories.isSuccess && data.jobs.isSuccess;
  const active = [...data.latest.values()].some(activeClone);
  return <section className="grid min-w-0 gap-4" aria-label={t(props.resourceKind === "repository" ? "chat.navigation.groupGitRepositories" : "catalog.projectRepositories.projectGitRepositories")}>
    <div><div className="flex items-center justify-between gap-3"><div className="flex items-center gap-2"><h3 className="text-sm font-semibold">{t(props.resourceKind === "repository" ? "catalog.projectRepositories.groupTitle" : "catalog.projectRepositories.title")}</h3>{loaded && !data.repositories.data?.truncated && <Badge tone="muted">{data.count}</Badge>}</div><div ref={setTriggerContainer} className="shrink-0" /></div><p className="mt-2 text-xs text-muted-foreground">{t(props.resourceKind === "repository" ? "catalog.projectRepositories.groupHint" : "catalog.projectRepositories.projectHint")}</p></div>
    {props.archived && <p className="text-xs text-muted-foreground">{t(props.resourceKind === "repository" ? "chat.navigation.restoreRepositoryGroup" : "catalog.projectRepositories.restoreTheProjectBeforeAddingMoreRepositories")}</p>}
    {data.repositories.isPending || data.jobs.isPending ? <p role="status" className="text-xs text-muted-foreground">{t("catalog.projectRepositories.loadingRepositories")}</p> : null}
    {data.repositories.isError && <div role="alert" className="flex items-center gap-2 text-xs text-destructive">{t("catalog.projectRepositories.unableToLoadRepositories")}<Button variant="ghost" size="sm" onClick={() => void data.repositories.refetch()}>{t("catalog.projectRepositories.retryLoadingRepositories")}</Button></div>}
    {data.jobs.isError && <div role="alert" className="flex items-center gap-2 text-xs text-destructive">{t("catalog.projectRepositories.unableToLoadCloneStatusSubmittedTasksWillContinue")}<Button variant="ghost" size="sm" onClick={() => void data.jobs.refetch()}>{t("catalog.projectRepositories.retryLoadingStatus")}</Button></div>}
    {loaded && !data.count && <div className="grid min-h-36 place-content-center gap-2 text-center"><p className="text-sm font-medium">{t("catalog.projectRepositories.noGitRepositoriesAddedYet")}</p>{!props.archived && <p className="text-xs text-muted-foreground">{t("chat.repositoryAssociation.empty")}</p>}</div>}
    <RepositoryItems props={props} data={data} busy={busy} setBusy={setSubmitting} />
    {data.repositories.data?.truncated && <p className="text-xs text-muted-foreground">{t("catalog.projectRepositories.thereAreMoreRepositoriesOnlySomeResultsAreShown")}</p>}
    {active && <p className="flex items-start gap-1.5 text-xs text-muted-foreground"><Info className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />{t("catalog.projectRepositories.backgroundCloneHint")}</p>}
    {!props.archived && <ProjectRepositoryAddPanel workspaceId={props.workspaceId} userId={props.project?.userId} projectId={props.projectId} resourceKind={props.resourceKind} environmentKey={props.environmentKey} existingDirectories={data.checkouts.map(repository => repository.path)} onBusyChange={setSubmitting} disabled={busy} triggerContainer={triggerContainer} actionContainer={props.actionContainer} />}
  </section>;
}
