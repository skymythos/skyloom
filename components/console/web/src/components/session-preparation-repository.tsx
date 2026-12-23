import type { MessageKey, Translator } from "../lib/i18n";
import { ChevronRight } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { ChatConversationPreparationResource } from "../api/chat-conversation-preparation";
import { cloneErrorMessage } from "./session-repository-clone-errors";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";

type TerminalLineKind = "git" | "done" | "error" | "status";
type TerminalLogLine = {
  key: string;
  kind: TerminalLineKind;
  stage?: string;
  text: string;
  done: boolean;
  updatedAt: number;
};

const maxEntries = 40;
const autoFollowThresholdPx = 12;
const stageLabels = new Map<string, MessageKey>([
  ["connecting", "chat.preparation.stage.connecting"], ["enumerating", "chat.preparation.stage.enumerating"],
  ["counting", "chat.preparation.stage.counting"], ["compressing", "chat.preparation.stage.compressing"],
  ["receiving", "chat.preparation.stage.receiving"], ["resolving", "chat.preparation.stage.resolving"], ["checkout", "chat.preparation.stage.checkout"],
]);
const gitStagePrefixes = new Map<string, string>([
  ["enumerating", "remote: Enumerating objects"],
  ["counting", "remote: Counting objects"],
  ["compressing", "remote: Compressing objects"],
  ["receiving", "Receiving objects"],
  ["resolving", "Resolving deltas"],
  ["checkout", "Updating files"],
]);

/** 新服务端阶段使用通用状态；未识别的阶段不生成不存在的翻译键。 */
export function preparationStageLabel(stage: string, t: Translator): string {
  return t(stageLabels.get(stage) ?? "chat.preparation.running");
}

export function preparationRepositoryName(name: string): string {
  try {
    const url = new URL(name);
    return decodeURIComponent(url.pathname).replace(/^\/+|\/+$/g, "").replace(/\.git$/, "") || url.hostname;
  } catch {
    return name;
  }
}

function parseLineTimestamp(value: string | undefined, fallback: number): number {
  if (!value) return fallback;
  const parsed = Date.parse(value);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function safeCloneTargetLeaf(resource: ChatConversationPreparationResource): string {
  const candidate = resource.path || resource.job?.path || resource.progress?.path || preparationRepositoryName(resource.name);
  const rawLeaf = candidate.split("/").filter(Boolean).at(-1) ?? "";
  const cleaned = rawLeaf.replace(/[^A-Za-z0-9._-]/g, "");
  return cleaned && cleaned !== "." && cleaned !== ".." ? cleaned : "repository";
}

function formatFallbackStageLine(resource: ChatConversationPreparationResource, t: Translator): { kind: TerminalLineKind; text: string } {
  const progress = resource.progress!;
  if (progress.stage === "connecting") {
    const base = `Cloning into '${safeCloneTargetLeaf(resource)}'...`;
    return { kind: "git", text: typeof progress.percent === "number" ? `${base} ${progress.percent}%` : base };
  }
  const gitPrefix = gitStagePrefixes.get(progress.stage);
  if (gitPrefix) {
    if (typeof progress.percent !== "number") return { kind: "git", text: `${gitPrefix}...` };
    const percentText = String(Math.round(progress.percent)).padStart(3, " ");
    return { kind: "git", text: `${gitPrefix}: ${percentText}%` };
  }
  const stageText = preparationStageLabel(progress.stage, t);
  return { kind: "status", text: typeof progress.percent === "number" ? `${stageText} ${progress.percent}%` : stageText };
}

function formatTerminalStateLine(resource: ChatConversationPreparationResource, isClone: boolean, t: Translator, now: number): TerminalLogLine {
  if (resource.state === "failed") {
    const text = resource.errorCode?.startsWith("thread_")
      ? t("chat.preparation.restoreWorkspace")
      : cloneErrorMessage(resource.errorCode, t("chat.preparation.failed"), t);
    return { key: "state:failed", kind: "error", text, done: false, updatedAt: now };
  }
  if (resource.state === "ready") {
    return isClone
      ? { key: "state:ready", kind: "done", text: "Clone completed.", done: true, updatedAt: now }
      : { key: "state:ready", kind: "status", text: t("chat.preparation.ready"), done: true, updatedAt: now };
  }
  const labelKey: MessageKey = isClone ? "chat.preparation.cloneState.running" : "chat.preparation.running";
  const pendingKey: MessageKey = isClone ? "chat.preparation.cloneState.pending" : "chat.preparation.pending";
  return {
    key: `state:${resource.state}`,
    kind: "status",
    text: t(resource.state === "pending" ? pendingKey : labelKey),
    done: false,
    updatedAt: now,
  };
}

function mergeStageLine(previous: TerminalLogLine[], incoming: TerminalLogLine, markPriorDone: boolean): TerminalLogLine[] {
  let updated = false;
  const next = previous.map(entry => {
    if (entry.key === incoming.key) {
      updated = true;
      return entry.text === incoming.text && entry.kind === incoming.kind && entry.done === incoming.done
        ? entry
        : incoming;
    }
    return markPriorDone && entry.stage && !entry.done ? { ...entry, done: true } : entry;
  });
  return updated ? next : [...next, incoming];
}

function mergeObservedEntries(previous: TerminalLogLine[], resource: ChatConversationPreparationResource, t: Translator, now: number): TerminalLogLine[] {
  const isClone = Boolean(resource.job || resource.progress || previous.some(entry => entry.kind === "git" || Boolean(entry.stage)));

  if (resource.state === "running" && resource.progress) {
    const serverLines = resource.progress.lines;
    const withoutState = previous.filter(entry => !entry.key.startsWith("state:"));
    if (serverLines && serverLines.length > 0) {
      const existingByKey = new Map(withoutState.map(entry => [entry.key, entry]));
      return serverLines.slice(-maxEntries).map(line => {
        const key = `stage:${line.stage}`;
        const existing = existingByKey.get(key);
        const done = Boolean(line.done);
        const updatedAt = parseLineTimestamp(line.updatedAt, now);
        if (existing && existing.text === line.text && existing.done === done && existing.updatedAt === updatedAt) {
          return existing;
        }
        return { key, kind: "git" as const, stage: line.stage, text: line.text, done, updatedAt };
      });
    }
    const fallback = formatFallbackStageLine(resource, t);
    return mergeStageLine(withoutState, {
      key: `stage:${resource.progress.stage}`,
      kind: fallback.kind,
      stage: resource.progress.stage,
      text: fallback.text,
      done: false,
      updatedAt: now,
    }, true).slice(-maxEntries);
  }

  const base = previous.filter(entry => {
    if (resource.state === "pending" && previous.some(item => Boolean(item.stage))) {
      return !entry.key.startsWith("state:");
    }
    return entry.key === `state:${resource.state}` || Boolean(entry.stage);
  });
  const markDone = resource.state === "ready" || resource.state === "failed";
  const statusLine = formatTerminalStateLine(resource, isClone, t, now);
  return mergeStageLine(base, statusLine, markDone).slice(-maxEntries);
}

function sameEntries(left: TerminalLogLine[], right: TerminalLogLine[]): boolean {
  if (left.length !== right.length) return false;
  return left.every((entry, index) => {
    const other = right[index];
    return entry.key === other.key && entry.kind === other.kind && entry.text === other.text && entry.done === other.done && entry.updatedAt === other.updatedAt;
  });
}

/** 仅记录当前挂载期间收到的权威快照变化；按阶段原地刷新，不伪造未观测输出。 */
function useObservedProgress(resource: ChatConversationPreparationResource, t: Translator): TerminalLogLine[] {
  const [entries, setEntries] = useState<TerminalLogLine[]>(() => mergeObservedEntries([], resource, t, Date.now()));
  useEffect(() => {
    setEntries(previous => {
      const next = mergeObservedEntries(previous, resource, t, Date.now());
      return sameEntries(previous, next) ? previous : next;
    });
  }, [resource, t]);
  return entries;
}

export function RepositoryPreparationDetails({ resource }: { resource: ChatConversationPreparationResource }) {
  const { t, formatDateTime } = useI18n();
  const entries = useObservedProgress(resource, t);
  const job = resource.job;
  const path = resource.path || job?.path || resource.progress?.path;
  const jobId = job?.id || resource.progress?.id;
  return <DisclosureRoot className="group min-w-0">
    <DisclosureTrigger asChild>
      <Button variant="ghost" size="xs" className="-ml-1.5 text-muted-foreground" aria-label={t("chat.preparation.detailsFor", { name: preparationRepositoryName(resource.name) })}>
        <ChevronRight aria-hidden="true" className="size-3 transition-transform group-data-[state=open]:rotate-90 motion-reduce:transition-none" />
        {t("chat.preparation.details")}
      </Button>
    </DisclosureTrigger>
    <DisclosureContent className="space-y-3 pt-2">
      <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-xs">
        <dt className="text-muted-foreground">{t("chat.preparation.repositoryUrl")}</dt><dd className="min-w-0 break-all text-foreground">{resource.name}</dd>
        {job?.retryInput?.branch && <><dt className="text-muted-foreground">{t("chat.preparation.branch")}</dt><dd className="min-w-0 break-all text-foreground">{job.retryInput.branch}</dd></>}
        {path && <><dt className="text-muted-foreground">{t("chat.preparation.directory")}</dt><dd className="min-w-0 break-all font-mono text-foreground">{path}</dd></>}
        {jobId && <><dt className="text-muted-foreground">{t("chat.preparation.jobId")}</dt><dd className="min-w-0 break-all font-mono text-foreground">{jobId}</dd></>}
        {job?.createdAt && <><dt className="text-muted-foreground">{t("chat.preparation.createdAt")}</dt><dd className="text-foreground">{formatDateTime(job.createdAt)}</dd></>}
      </dl>
      <ProgressTerminalLog entries={entries} label={t("chat.preparation.progressLog")} formatDateTime={formatDateTime} />
    </DisclosureContent>
  </DisclosureRoot>;
}

function ProgressTerminalLog({
  entries,
  label,
  formatDateTime,
}: {
  entries: TerminalLogLine[];
  label: string;
  formatDateTime: (value: number, options?: Intl.DateTimeFormatOptions) => string;
}) {
  const listRef = useRef<HTMLOListElement | null>(null);
  const pinnedToBottomRef = useRef(true);

  const handleScroll = () => {
    const element = listRef.current;
    if (!element) return;
    const distanceFromBottom = element.scrollHeight - element.clientHeight - element.scrollTop;
    pinnedToBottomRef.current = distanceFromBottom <= autoFollowThresholdPx;
  };

  useEffect(() => {
    const element = listRef.current;
    if (!element) return;
    if (pinnedToBottomRef.current) {
      element.scrollTop = element.scrollHeight;
    }
  }, [entries]);

  useEffect(() => {
    const element = listRef.current;
    if (!element || typeof ResizeObserver !== "function") return;
    const observer = new ResizeObserver(() => {
      if (element.clientHeight > 0 && pinnedToBottomRef.current) {
        element.scrollTop = element.scrollHeight;
      }
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  return <div className="min-w-0 space-y-2">
    <p className="text-xs font-medium text-foreground">{label}</p>
    <ol
      ref={listRef}
      role="list"
      aria-label={label}
      onScroll={handleScroll}
      className="max-h-32 min-w-0 max-w-full space-y-1 overflow-auto overscroll-contain rounded-lg border border-border-soft bg-background px-3 py-2 font-mono text-xs tabular-nums"
    >
      {entries.map(entry => <li key={entry.key} className="flex items-baseline gap-3">
        <time
          dateTime={new Date(entry.updatedAt).toISOString()}
          className="shrink-0 text-muted-foreground"
        >
          {formatDateTime(entry.updatedAt, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false })}
        </time>
        <span
          lang={entry.kind === "git" || entry.kind === "done" ? "en" : undefined}
          className={entry.kind === "git" || entry.kind === "done" ? "whitespace-pre text-foreground" : "min-w-0 break-words text-foreground"}
        >
          {entry.text}
        </span>
      </li>)}
    </ol>
  </div>;
}
