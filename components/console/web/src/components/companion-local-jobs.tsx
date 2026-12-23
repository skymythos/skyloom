import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, RefreshCw, Terminal } from "lucide-react";
import {
  listLocalConnectorJobs,
  localConnectorJobsQueryKey,
  type LocalConnectorJobEntry,
} from "../lib/local-connector-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import { cn } from "../lib/utils";
import { AgentToolOutput } from "./agent-tool-activity";
import { useI18n } from "./use-i18n";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";

export interface CompanionLocalJobsProps {
  directoryId?: string;
  active: boolean;
  turnRunning?: boolean;
}

const JOB_POLL_INTERVAL_MS = 2_000;

function formatCommandLine(job: LocalConnectorJobEntry): string {
  const args = (job.args ?? []).map((arg) => (/\s/.test(arg) ? JSON.stringify(arg) : arg));
  return args.length > 0 ? `${job.command} ${args.join(" ")}` : job.command;
}

function jobStatePresentation(
  state: LocalConnectorJobEntry["state"],
  t: ReturnType<typeof useI18n>["t"],
): { label: string; tone: "info" | "success" | "destructive" | "warning" | "muted" } {
  switch (state) {
    case "running":
      return { label: t("skybot.localConnector.jobStateRunning"), tone: "info" };
    case "waiting_online":
      return { label: t("skybot.localConnector.jobStateWaitingOnline"), tone: "warning" };
    case "succeeded":
      return { label: t("skybot.localConnector.jobStateSucceeded"), tone: "success" };
    case "failed":
      return { label: t("skybot.localConnector.jobStateFailed"), tone: "destructive" };
    case "cancelled":
      return { label: t("skybot.localConnector.jobStateCancelled"), tone: "muted" };
  }
}

export function CompanionLocalJobs({ directoryId, active, turnRunning = false }: CompanionLocalJobsProps) {
  const { t, formatDateTime } = useI18n();
  const [manualRefreshing, setManualRefreshing] = useState(false);
  const query = useQuery({
    queryKey: [...localConnectorJobsQueryKey, directoryId || "all"],
    queryFn: () => listLocalConnectorJobs({ directoryId: directoryId || undefined, limit: 30 }),
    enabled: active,
    retry: false,
    refetchInterval: adaptivePollInterval<{ jobs: LocalConnectorJobEntry[] }>({
      baseMs: JOB_POLL_INTERVAL_MS,
      maxMs: Math.max(JOB_POLL_INTERVAL_MS * 4, 30_000),
      when: (current) => {
        if (!active) return false;
        const hasActiveJob = current.state.data?.jobs.some(
          (job) => job.state === "running" || job.state === "waiting_online",
        );
        return Boolean(turnRunning || hasActiveJob);
      },
    }),
  });

  const prevTurnRunning = useRef(turnRunning);
  useEffect(() => {
    const wasRunning = prevTurnRunning.current;
    prevTurnRunning.current = turnRunning;
    if (wasRunning && !turnRunning && active) {
      void query.refetch();
    }
  }, [turnRunning, active, query]);

  const jobs = query.data?.jobs ?? [];

  return (
    <section
      aria-label={t("skybot.localConnector.jobsTitle")}
      data-slot="companion-local-jobs"
      className="flex h-full min-h-0 min-w-0 flex-col bg-surface-raised"
    >
      <div className="flex min-w-0 shrink-0 items-center justify-between gap-2 border-b border-border px-3 py-2">
        <div className="min-w-0">
          <h3 className="truncate text-xs font-semibold text-foreground">{t("skybot.localConnector.jobsTitle")}</h3>
          <p className="truncate text-2xs text-muted-foreground">{t("skybot.localConnector.jobsSubtitle")}</p>
        </div>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={t("skybot.localConnector.jobsRefresh")}
          disabled={query.isPending || manualRefreshing}
          onClick={() => {
            setManualRefreshing(true);
            void query.refetch().finally(() => setManualRefreshing(false));
          }}
        >
          <RefreshCw className={cn("size-3.5", (query.isFetching || manualRefreshing) && "motion-safe:animate-spin")} aria-hidden="true" />
        </Button>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-3">
        {query.isPending ? (
          <p role="status" className="py-6 text-center text-xs text-muted-foreground">
            {t("skybot.localConnector.jobsLoading")}
          </p>
        ) : query.isError ? (
          <div role="alert" className="grid justify-items-center gap-2 py-6 text-center">
            <p className="text-xs text-destructive">{t("skybot.localConnector.jobsLoadFailed")}</p>
            <Button type="button" variant="outline" size="xs" onClick={() => void query.refetch()}>
              {t("skybot.localConnector.jobsRetry")}
            </Button>
          </div>
        ) : jobs.length === 0 ? (
          <div className="grid justify-items-center gap-1.5 py-8 text-center">
            <Terminal className="size-6 text-muted-foreground" aria-hidden="true" />
            <p className="text-xs font-medium text-foreground">{t("skybot.localConnector.jobsEmpty")}</p>
            <p className="max-w-xs text-2xs leading-5 text-muted-foreground">{t("skybot.localConnector.jobsEmptyDesc")}</p>
          </div>
        ) : (
          <ul className="grid min-w-0 gap-2">
            {jobs.map((job, index) => (
              <li key={job.jobId} className="min-w-0">
                <LocalJobCard
                  job={job}
                  defaultOpen={job.state === "running" || job.state === "waiting_online" || index === 0}
                  updatedLabel={formatDateTime(job.updatedAt, { hour: "2-digit", minute: "2-digit", second: "2-digit" })}
                />
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}

function LocalJobCard({
  job,
  defaultOpen,
  updatedLabel,
}: {
  job: LocalConnectorJobEntry;
  defaultOpen: boolean;
  updatedLabel: string;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(defaultOpen);
  const commandLine = formatCommandLine(job);
  const status = jobStatePresentation(job.state, t);
  const terminal = job.state === "succeeded" || job.state === "failed" || job.state === "cancelled";

  return (
    <DisclosureRoot
      open={open}
      onOpenChange={setOpen}
      className="group/job min-w-0 rounded-lg border border-border bg-surface-subtle"
      data-slot="local-connector-job-card"
      data-job-id={job.jobId}
      data-job-state={job.state}
    >
      <DisclosureTrigger
        className="flex min-h-10 w-full min-w-0 items-center gap-2 rounded-lg px-3 py-2 text-left text-xs outline-none transition-colors hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring"
        aria-label={`${commandLine} · ${status.label}`}
      >
        <Terminal className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span className="min-w-0 flex-1 truncate font-mono text-foreground" title={commandLine}>
          {commandLine}
        </span>
        <Badge tone={status.tone} className="shrink-0">
          {status.label}
        </Badge>
        {terminal && (
          <span className="shrink-0 font-mono text-2xs tabular-nums text-muted-foreground">
            {t("skybot.localConnector.jobExitCode", { code: job.exitCode })}
          </span>
        )}
        <ChevronDown
          className="size-3.5 shrink-0 text-muted-foreground transition-transform group-data-[state=open]/job:rotate-180 motion-reduce:transition-none"
          aria-hidden="true"
        />
      </DisclosureTrigger>

      <DisclosureContent className="grid min-w-0 gap-2 border-t border-border/60 p-3">
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 text-2xs text-muted-foreground">
          <span className="min-w-0 truncate font-mono">{job.jobId.slice(0, 12)}</span>
          <time dateTime={job.updatedAt} className="tabular-nums">
            {updatedLabel}
          </time>
        </div>
        {job.errorMessage && (
          <p role="alert" className="break-words rounded-md bg-destructive-soft px-2.5 py-1.5 text-xs text-destructive">
            {job.errorMessage}
          </p>
        )}
        {job.stdoutTail && (
          <AgentToolOutput label={t("skybot.localConnector.jobStdoutLabel")} text={job.stdoutTail} />
        )}
        {job.stderrTail && (
          <AgentToolOutput label={t("skybot.localConnector.jobStderrLabel")} text={job.stderrTail} />
        )}
        {!job.stdoutTail && !job.stderrTail && !job.errorMessage && (
          <p className="text-xs text-muted-foreground">
            {job.state === "running"
              ? t("skybot.localConnector.liveOutputStatusRunning")
              : t("skybot.localConnector.jobNoOutputYet")}
          </p>
        )}
      </DisclosureContent>
    </DisclosureRoot>
  );
}
