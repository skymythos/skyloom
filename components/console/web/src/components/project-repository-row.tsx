import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { CheckCircle2, ChevronDown, CircleAlert, FolderGit2, GitBranch, LoaderCircle } from "lucide-react";
import type { RepositoryCloneJob } from "../lib/http-api";
import type { ChatRepositoryCloneProgress } from "../api/generated/models";
import { cn } from "../lib/utils";
import { useI18n } from "./use-i18n";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";

type RowState = RepositoryCloneJob["state"] | "available" | "configured";
type Props = {
  name: string; path?: string; url?: string; branch: string; state?: RowState;
  progress?: ChatRepositoryCloneProgress; connection?: ReactNode; actions?: ReactNode; children?: ReactNode;
};

function projectCloneStage(t: ReturnType<typeof useI18n>["t"], stage: ChatRepositoryCloneProgress["stage"]) {
  return ({ connecting: t("catalog.projectRepositories.connecting"), enumerating: t("catalog.projectRepositories.enumeratingObjects"), counting: t("catalog.projectRepositories.countingObjects"), compressing: t("catalog.projectRepositories.compressingObjects"), receiving: t("catalog.projectRepositories.receivingObjects"), resolving: t("catalog.projectRepositories.resolvingDeltas"), checkout: t("catalog.projectRepositories.checkingOutFiles") })[stage];
}

function RepositoryState({ state }: { state?: RowState }) {
  const { t } = useI18n();
  if (!state) return null;
  if (state === "available") return <Badge tone="success"><CheckCircle2 className="size-3" aria-hidden="true" />{t("catalog.projectRepositories.available")}</Badge>;
  if (state === "queued" || state === "running") return <span className="inline-flex items-center gap-1.5 text-xs text-console-action"><LoaderCircle className="size-3.5 motion-safe:animate-spin" aria-hidden="true" />{t(state === "queued" ? "catalog.projectRepositories.queued" : "catalog.projectRepositories.cloning")}</span>;
  if (state === "failed" || state === "interrupted") return <span className="inline-flex items-center gap-1.5 text-xs text-destructive"><CircleAlert className="size-3.5" aria-hidden="true" />{t(state === "failed" ? "catalog.projectRepositories.cloneFailed" : "catalog.projectRepositories.interrupted")}</span>;
  return <Badge tone="muted">{t(state === "configured" ? "catalog.projectRepositories.configured" : "catalog.projectRepositories.cloneComplete")}</Badge>;
}

function RepositoryProgress({ name, progress }: Pick<Props, "name" | "progress">) {
  const { t } = useI18n();
  const stage = progress ? projectCloneStage(t, progress.stage) : t("catalog.projectRepositories.cloning");
  return <div className="mt-3 grid gap-1.5">
    {progress && <p className="text-xs text-muted-foreground">{stage}{progress.percent === undefined ? "" : ` ${progress.percent}%`}</p>}
    <progress className="h-1.5 w-full accent-console-action-fill" max={100} value={progress?.percent} aria-label={t("catalog.projectRepositories.progressLabel", { name, stage })} />
  </div>;
}

/** 目录、克隆与配置共用一行；百分比只属于服务端当前阶段，终态反馈不移动焦点。 */
export function ProjectRepositoryRow({ name, path, url, branch, state, progress, connection, actions, children }: Props) {
  const { t } = useI18n();
  const id = useId();
  const [details, setDetails] = useState(false);
  const [announcement, setAnnouncement] = useState("");
  const previous = useRef(state);
  useEffect(() => {
    if ((previous.current === "queued" || previous.current === "running") && state && ["available", "succeeded", "failed", "interrupted"].includes(state)) {
      setAnnouncement(`${name} · ${t(state === "failed" ? "catalog.projectRepositories.cloneFailed" : state === "interrupted" ? "catalog.projectRepositories.interrupted" : "catalog.projectRepositories.cloneComplete")}`);
    }
    previous.current = state;
  }, [name, state, t]);
  const active = state === "queued" || state === "running";
  return <li className="min-w-0 py-4" data-slot="project-repository-row" data-repository-path={path}>
    <DisclosureRoot open={details} onOpenChange={setDetails}>
      <div className="flex min-w-0 items-start gap-3">
        <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-lg bg-muted/50 text-muted-foreground"><FolderGit2 className="size-4.5" aria-hidden="true" /></span>
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5"><span className="break-all text-sm font-semibold">{name}</span><RepositoryState state={state} /></div>
          <p className="mt-1 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground"><span className="min-w-0 break-all">{url ? url.replace(/^https?:\/\//, "").replace(/\.git$/, "") : path}</span><span className="inline-flex min-w-0 items-center gap-1"><GitBranch className="size-3 shrink-0" aria-hidden="true" /><span className="break-all">{branch}</span></span></p>
          {connection && <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-muted-foreground">{connection}</div>}
          {active && <RepositoryProgress name={name} progress={progress} />}
        </div>
        <div className="flex shrink-0 items-center gap-1">{actions}{url && <DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm" aria-label={t(details ? "catalog.projectRepositories.hideDetails" : "catalog.projectRepositories.showDetails", { name })} aria-controls={id}><ChevronDown className={cn("size-4", details && "rotate-180")} aria-hidden="true" /></Button></DisclosureTrigger>}</div>
      </div>
      {url && <DisclosureContent id={id} forceMount className="mt-3 ml-12 data-[state=closed]:hidden"><dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-5 gap-y-2 text-xs"><dt className="text-muted-foreground">{t("catalog.projectRepositories.repositoryURL")}</dt><dd className="break-all">{url}</dd>{path && <><dt className="text-muted-foreground">{t("catalog.projectRepositories.localDirectory")}</dt><dd className="break-all font-mono">{path}</dd></>}</dl></DisclosureContent>}
    </DisclosureRoot>
    {children && <div className="mt-3 ml-12 min-w-0">{children}</div>}
    <span className="sr-only" role="status">{announcement}</span>
  </li>;
}
