import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { adaptivePollInterval } from "../lib/query-feedback";
import { CircleAlert, CircleCheck, CircleX, LoaderCircle, RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { listChatSessionRepositoryClones } from "../lib/http-api";
import type { RepositoryCloneJob } from "../lib/http-api";
import { cloneErrorMessage } from "./session-repository-clone-errors";
import { Button } from "./ui/button";

interface Props { workspaceId: string; conversationId: string; onRetryClone?: (input?: RepositoryCloneJob["retryInput"]) => void; list?: typeof listChatSessionRepositoryClones; }
const activeStates = new Set<RepositoryCloneJob["state"]>(["queued", "running"]);

export function SessionRepositoryCloneJobs({ workspaceId, conversationId, onRetryClone, list = listChatSessionRepositoryClones }: Props) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [, refreshVisibility] = useState(0);
  const previousStates = useRef(new Map<string, RepositoryCloneJob["state"]>());
  const jobs = useQuery({ queryKey: ["chat-session-repository-clones", workspaceId, conversationId], queryFn: () => list(workspaceId, conversationId), enabled: Boolean(workspaceId && conversationId), retry: false, refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000, when: (query) => Boolean(query.state.data?.jobs.some((job: RepositoryCloneJob) => activeStates.has(job.state))) }) });
  useEffect(() => {
    for (const job of jobs.data?.jobs ?? []) if (job.state === "succeeded" && previousStates.current.get(job.id) !== "succeeded") {
      void client.invalidateQueries({ queryKey: ["chat-session-files", workspaceId, conversationId, "repositories"] });
      void client.invalidateQueries({ queryKey: ["chat-session-git", workspaceId, conversationId, "repositories"] });
    }
    previousStates.current = new Map(jobs.data?.jobs.map((job) => [job.id, job.state]) ?? []);
  }, [client, conversationId, jobs.data?.jobs, workspaceId]);
  const now = Date.now();
  const visibleJobs = latestCloneAttempts(jobs.data?.jobs ?? []).filter(job => job.state !== "succeeded" || resultExpiresAt(job) > now);
  const nextExpiry = Math.min(...visibleJobs.filter((job) => job.state === "succeeded").map(resultExpiresAt));
  useEffect(() => {
    if (!Number.isFinite(nextExpiry)) return;
    const timer = window.setTimeout(() => refreshVisibility((value) => value + 1), Math.max(0, nextExpiry - Date.now()));
    return () => window.clearTimeout(timer);
  }, [nextExpiry]);
  const errorNotice = jobs.isError && <div className="flex flex-wrap items-center gap-2 text-xs text-console-secondary" role="alert"><CircleAlert size={14} className="text-warning" /><span className="min-w-0 flex-1">{t("chat.sessionRepositoryCloneJobs.theStatusOfTheBackgroundCloningTask")}</span><Button variant="outline" size="sm" type="button" onClick={() => void jobs.refetch()}><RefreshCw size={13} />{t("chat.sessionRepositoryCloneJobs.retry")}</Button></div>;
  if (!visibleJobs.length && !errorNotice) return null;
  return <div className="mx-2 mb-2 space-y-2 border-b border-console-separator-soft px-2 pb-3" aria-label={t("chat.sessionRepositoryCloneJobs.repositoryCloningTask")}>{errorNotice}{visibleJobs.map((job) => <CloneJobCard key={job.id} job={job} onRetryClone={onRetryClone} />)}</div>;
}

// Use the persisted completion time so polling and remounting cannot replay old results.
function resultExpiresAt(job: RepositoryCloneJob): number {
  return Date.parse(job.updatedAt) + 5_000;
}

function CloneJobCard({ job, onRetryClone }: { job: RepositoryCloneJob; onRetryClone?: (input?: RepositoryCloneJob["retryInput"]) => void }) {
  const { t } = useI18n();
  const active = activeStates.has(job.state);
  const Icon = active ? LoaderCircle : job.state === "succeeded" ? CircleCheck : CircleX;
  return <article className="flex min-w-0 items-start gap-2 rounded-lg bg-surface-subtle px-3 py-2.5" aria-label={t("chat.sessionRepositoryCloneJobs.cloneTask", { value1: job.path })}><Icon size={16} className={active ? "mt-0.5 shrink-0 animate-spin text-console-secondary motion-reduce:animate-none" : job.state === "succeeded" ? "mt-0.5 shrink-0 text-success" : "mt-0.5 shrink-0 text-destructive"} /><div className="min-w-0 flex-1"><p className="m-0 break-all font-mono text-2xs text-console-secondary">{job.path}</p><p className="mt-1 text-xs text-muted-foreground">{cloneJobDetail(job, t)}</p>{onRetryClone && !active && job.state !== "succeeded" && <Button className="mt-2" variant="outline" size="sm" type="button" onClick={() => onRetryClone(job.retryInput)}>{t("chat.sessionRepositoryCloneJobs.refillAndClone")}</Button>}</div></article>;
}

function cloneJobDetail(job: RepositoryCloneJob, t: Translator = fallbackTranslator): string {
  if (job.state === "queued") return t("chat.sessionRepositoryCloneJobs.queuedWaitingForTheDevelopmentMachineTo");
  if (job.state === "running") return t("chat.sessionRepositoryCloneJobs.codeIsBeingPulledFromTheRemote");
  if (job.state === "succeeded") return t("chat.sessionRepositoryCloneJobs.cloningIsComplete");
  if (job.state === "interrupted") return t("chat.sessionRepositoryCloneJobs.cloningWasInterruptedAndTheCodeDirectory");
  return cloneErrorMessage(job.errorCode, undefined, t);
}

/** 同一路径只呈现最新尝试；时间相同按服务端返回次序选择最后一项。 */
function latestCloneAttempts(jobs: RepositoryCloneJob[]) {
  const latest = new Map<string, RepositoryCloneJob>();
  for (const job of jobs) {
    const previous = latest.get(job.path);
    if (!previous || Date.parse(job.createdAt) > Date.parse(previous.createdAt) || job.createdAt === previous.createdAt && Date.parse(job.updatedAt) >= Date.parse(previous.updatedAt)) latest.set(job.path, job);
  }
  return [...latest.values()];
}
