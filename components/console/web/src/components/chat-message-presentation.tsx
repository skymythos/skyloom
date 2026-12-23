import { useI18n } from "./use-i18n";
import { copyTextOrThrow } from "../lib/clipboard";
import { lazy, Suspense, useEffect, useState, type ComponentProps, type ReactNode } from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "../lib/utils";
import { Check, Copy, Fingerprint, UserRound } from "lucide-react";
import type { ChatConversationEvent } from "../lib/types";
import { Button } from "./ui/button";
import { AgentReasoning } from "./agent-reasoning";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";

const Markdown = lazy(() => import("./chat-markdown").then(m => ({ default: m.ChatMarkdown })));

const replyVariants = cva("mb-7 min-w-0", {
  variants: {
    layout: {
      document: "",
      slack: "group relative mr-auto grid w-full max-w-full grid-cols-[1.75rem_minmax(0,1fr)] items-start gap-x-3 gap-y-1 py-1.5 hover:bg-muted/25 focus-within:bg-muted/25",
      bubble: "group relative mr-auto grid w-fit max-w-full grid-cols-[1.75rem_minmax(0,1fr)] items-start gap-x-2 gap-y-1",
    },
  },
  defaultVariants: { layout: "document" },
});

type ChatReplyProps = ComponentProps<"article"> & VariantProps<typeof replyVariants> & {
  avatar?: ReactNode;
  heading?: ReactNode;
  headerClassName?: string;
  actions?: ReactNode;
  time?: string;
  continued?: boolean;
};

export function ChatReply({ layout, className, avatar, heading, headerClassName, actions, time, continued, children, ...props }: ChatReplyProps) {
  const bubble = layout === "bubble";
  const slack = layout === "slack";
  const conversational = bubble || slack;
  return <article {...props} data-chat-layout={conversational ? layout : undefined} className={cn(replyVariants({ layout }), conversational && continued && "-mt-3", className)}>
    {conversational ? <>
      <div data-slot="chat-reply-avatar" className="col-start-1 row-start-1 flex shrink-0">{!continued ? avatar : slack && time ? <time className="mt-1 text-3xs font-normal text-muted-foreground opacity-0 group-hover:opacity-100 group-focus-within:opacity-100">{time}</time> : null}</div>
      {!continued && (heading || time) && <header className={cn("col-start-2 row-start-1 flex min-w-0 flex-wrap items-center gap-2 text-sm font-semibold text-foreground", headerClassName)}>{heading}{time && <time className="text-2xs font-normal text-muted-foreground">{time}</time>}</header>}
      <div data-slot={slack ? "chat-reply-content" : "chat-reply-bubble"} className={cn("col-start-2 min-w-0 text-foreground wrap-anywhere", slack ? "row-start-2 w-full [&_[data-slot=chat-markdown]>:first-child]:mt-0" : "row-start-2 rounded-xl rounded-tl-sm bg-muted/50 px-3.5 py-2.5", slack && continued && "row-start-1")}>{children}</div>
      {actions && <div data-slot="chat-reply-actions" className="absolute right-0 top-0 z-10 flex min-w-0 max-w-full -translate-y-1/2 items-center rounded-xl border border-border bg-surface-raised px-1 opacity-0 shadow-console-card transition-opacity group-hover:opacity-100 group-focus-within:opacity-100">{actions}</div>}
    </> : <>
      {(avatar || heading) && <header className={cn("mb-3 flex flex-wrap items-center gap-2 text-sm font-semibold text-foreground", headerClassName)}>{avatar}{heading}</header>}
      {children}{actions}
    </>}
  </article>;
}

export function ChatUserMessage({ children, heading, avatar, time, continued = false, className, ...props }: ComponentProps<"article"> & { heading?: ReactNode; avatar?: ReactNode; time?: string; continued?: boolean }) {
  const { t } = useI18n();
  return <article {...props} className={cn("mb-7 flex min-w-0 justify-end gap-2", continued && "-mt-3", className)}><div className="min-w-0 max-w-[85%]">{!continued && <header className="mb-1 flex items-center justify-end gap-2 text-sm font-semibold">{heading ?? t("chat.groupchatPage.you")}{time && <time className="text-2xs font-normal text-muted-foreground">{time}</time>}</header>}{children}</div><div className={cn("flex size-7 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground", continued && "invisible")}>{!continued && (avatar ?? <UserRound size={16} aria-hidden="true" />)}</div></article>;
}

export type ChatTurnPresentation = {
  reasoning?: string;
  traceIds?: string[];
  reasoningTruncated?: boolean;
  failureStage?: string;
  failureStatusCode?: number;
  failureTransportCode?: string;
  failureReason?: string;
  failureMessage?: string;
  toolArgumentFailure?: ToolArgumentFailurePresentation;
};

type ToolArgumentFailurePresentation = {
  toolName: string;
  issue: "empty" | "too_large" | "invalid_json" | "schema_mismatch";
  argumentBytes: number;
  jsonOffset?: number;
};

function nonBlankString(value: unknown) {
  return typeof value === "string" && value.trim() ? value : undefined;
}

function toolArgumentFailure(value: unknown): ToolArgumentFailurePresentation | undefined {
  if (!value || typeof value !== "object") return undefined;
  const candidate = value as Record<string, unknown>;
  const toolName = nonBlankString(candidate.toolName)?.trim();
  const issue = candidate.issue;
  const argumentBytes = candidate.argumentBytes;
  const jsonOffset = candidate.jsonOffset;
  if (!toolName || toolName.length > 256
    || (issue !== "empty" && issue !== "too_large" && issue !== "invalid_json" && issue !== "schema_mismatch")
    || typeof argumentBytes !== "number" || !Number.isSafeInteger(argumentBytes) || argumentBytes < 0
    || (jsonOffset !== undefined && (typeof jsonOffset !== "number" || !Number.isSafeInteger(jsonOffset) || jsonOffset < 0))) return undefined;
  return { toolName, issue, argumentBytes, ...(jsonOffset === undefined ? {} : { jsonOffset }) };
}

export function turnPresentation(events: ChatConversationEvent[] | undefined, turnId: string | undefined): ChatTurnPresentation {
  if (!turnId || !events?.length) return {};
  let event: ChatConversationEvent | undefined;
  for (let index = events.length - 1; index >= 0; index--) {
    const candidate = events[index]!;
    if (candidate.turnId === turnId && (candidate.type === "turn.succeeded" || candidate.type === "turn.failed")) {
      event = candidate;
      break;
    }
  }
  if (!event?.data || typeof event.data !== "object") return {};
  const value = (event.data as { presentation?: ChatTurnPresentation }).presentation;
  if (!value || typeof value !== "object") return {};
  return {
    reasoning: nonBlankString(value.reasoning),
    traceIds: Array.isArray(value.traceIds) ? value.traceIds.filter(id => typeof id === "string" && id.trim().length > 0) : [],
    reasoningTruncated: value.reasoningTruncated === true,
    failureStage: nonBlankString(value.failureStage),
    failureStatusCode: typeof value.failureStatusCode === "number" && Number.isFinite(value.failureStatusCode) ? value.failureStatusCode : undefined,
    failureTransportCode: nonBlankString(value.failureTransportCode),
    failureReason: nonBlankString(value.failureReason),
    failureMessage: nonBlankString(value.failureMessage),
    toolArgumentFailure: toolArgumentFailure(value.toolArgumentFailure),
  };
}

export function ChatCopyButton({ text, label, trace = false }: { text: string; label: string; trace?: boolean }) {
  const { t } = useI18n();
  const [status, setStatus] = useState<"idle" | "copied" | "failed">("idle");
  useEffect(() => { setStatus("idle"); }, [text]);
  useEffect(() => { if (status !== "idle") { const timer = setTimeout(() => setStatus("idle"), 2000); return () => clearTimeout(timer); } }, [status]);
  const feedback = status === "copied" ? t("chat.chatMessagePresentation.copied") : status === "failed" ? t("chat.chatMessagePresentation.copyFailedPleaseTryAgain") : label;
  return <TooltipProvider delayDuration={250}><Tooltip><TooltipTrigger asChild>
    <Button variant="ghost" size="icon" type="button" aria-label={label} onClick={async () => {
      try { await copyTextOrThrow(text); setStatus("copied"); } catch { setStatus("failed"); }
    }}>
      {status === "copied" ? <Check className="size-4" /> : trace ? <Fingerprint className="size-4" /> : <Copy className="size-4" />}
      <span className="sr-only" role="status">{status === "idle" ? "" : feedback}</span>
    </Button>
  </TooltipTrigger><TooltipContent>{feedback}</TooltipContent></Tooltip></TooltipProvider>;
}

export function ChatReasoning({ events, turnId }: { events?: ChatConversationEvent[]; turnId?: string }) {
  const { t } = useI18n();
  const { reasoning, reasoningTruncated } = turnPresentation(events, turnId);
  if (!reasoning) return null;
  return <div className="mb-4 min-w-0" data-slot="chat-reasoning">
    <AgentReasoning>
      <Suspense fallback={<p className="whitespace-pre-wrap break-words">{reasoning}</p>}><Markdown content={reasoning} /></Suspense>
      {reasoningTruncated && <p className="mt-2 text-xs">{t("chat.chatMessagePresentation.reasoningIsLongOnlyTheFirst32")}</p>}
    </AgentReasoning>
  </div>;
}

export function ChatMessageActions({ text, events, turnId, children }: { text?: string; events?: ChatConversationEvent[]; turnId?: string; children?: ReactNode }) {
  const { t } = useI18n();
  const { traceIds = [] } = turnPresentation(events, turnId);
  if (!text && !traceIds.length && !children) return null;
  return <div className="mt-2 flex min-w-0 flex-wrap items-center gap-0.5 text-muted-foreground" aria-label={t("chat.chatMessagePresentation.messageOperations")}>
    {text && <ChatCopyButton text={text} label={t("chat.chatMessagePresentation.copyMarkdown")} />}
    {!!traceIds.length && <ChatCopyButton text={[...new Set(traceIds)].join("\n")} label={t("chat.chatMessagePresentation.copyTraceId")} trace />}
    {children}
  </div>;
}
