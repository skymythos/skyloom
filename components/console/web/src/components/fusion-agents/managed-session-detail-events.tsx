import { useRef } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Badge } from "../ui/badge";
import type { SessionStreamEvent } from "../../lib/autopilot/queries";
import { formatDateTime, type Translator } from "../../lib/i18n";

import { MANAGED_SESSION_TERMINAL_STATUSES } from "../../lib/autopilot/session-status";

export const TERMINAL_STATUSES = MANAGED_SESSION_TERMINAL_STATUSES;
const SESSION_EVENT_VIRTUALIZE_THRESHOLD = 40;

export type ProjectedSessionEvent = {
  key: string;
  seq?: number;
  kind: string;
  createdAt?: string;
  preview: string | null;
  payload: unknown;
  isLive: boolean;
};

function extractDeltaText(payload: unknown): string | null {
  if (typeof payload === "string") return payload;
  if (payload && typeof payload === "object") {
    const record = payload as Record<string, unknown>;
    const candidate = record.text ?? record.delta ?? record.content ?? record.message;
    if (typeof candidate === "string") return candidate;
  }
  return null;
}

export function projectSessionEvents(
  persisted: ReadonlyArray<{ id: string; seq: number; kind: string; payload?: unknown; createdAt: string }>,
  live: ReadonlyArray<SessionStreamEvent>,
): ProjectedSessionEvent[] {
  const result: ProjectedSessionEvent[] = [];
  const pushItem = (item: ProjectedSessionEvent) => {
    const previous = result.at(-1);
    if (item.kind === "assistant.delta" && previous?.kind === "assistant.delta") {
      const nextChunk = extractDeltaText(item.payload);
      const prevChunk = previous.preview ?? extractDeltaText(previous.payload);
      if (nextChunk !== null && prevChunk !== null) {
        previous.preview = `${prevChunk}${nextChunk}`;
        previous.createdAt = item.createdAt ?? previous.createdAt;
        previous.isLive = previous.isLive || item.isLive;
        return;
      }
    }
    result.push(item);
  };
  for (const ev of persisted) {
    pushItem({
      key: ev.id,
      seq: ev.seq,
      kind: ev.kind,
      createdAt: ev.createdAt,
      preview: ev.kind === "assistant.delta" ? extractDeltaText(ev.payload) : extractEventPreview(ev.payload),
      payload: ev.payload,
      isLive: false,
    });
  }
  live.forEach((ev, idx) => {
    pushItem({
      key: `live-${idx}`,
      kind: ev.kind,
      preview: ev.kind === "assistant.delta" ? extractDeltaText(ev.data) : extractEventPreview(ev.data),
      payload: ev.data,
      isLive: true,
    });
  });
  return result;
}

export function SessionEventList({
  items,
  mode,
  language,
  t,
}: {
  items: readonly ProjectedSessionEvent[];
  mode: "conversation" | "raw";
  language: "zh-CN" | "en";
  t: Translator;
}) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualized = items.length > SESSION_EVENT_VIRTUALIZE_THRESHOLD;
  const virtualizer = useVirtualizer({
    count: virtualized ? items.length : 0,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 68,
    overscan: 8,
    initialRect: { width: 960, height: 640 },
  });

  const renderItem = (item: ProjectedSessionEvent, index?: number) => {
    const headerTitle = item.seq !== undefined ? `#${item.seq} ${item.kind}` : item.kind;
    return (
      <li
        key={item.key}
        data-index={index}
        data-session-event-kind={item.kind}
        ref={index !== undefined ? virtualizer.measureElement : undefined}
        className={`rounded-md border border-border px-3 py-2 text-xs${item.isLive ? " bg-muted/30" : ""}`}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            {mode === "conversation" && (
              <Badge tone={item.isLive ? "info" : "default"}>{eventKindLabel(item.kind, t)}</Badge>
            )}
            <span className="font-semibold">{headerTitle}</span>
          </div>
          {item.createdAt && <span className="text-muted-foreground">{formatDateTime(language, item.createdAt)}</span>}
        </div>
        {mode === "conversation" && item.preview ? (
          <p className="mt-1.5 whitespace-pre-wrap break-words text-sm text-foreground">{item.preview}</p>
        ) : (
          item.payload != null && (
            <pre className="mt-1 overflow-x-auto font-mono text-xs text-muted-foreground">{JSON.stringify(item.payload)}</pre>
          )
        )}
      </li>
    );
  };

  if (!virtualized) {
    return <ul className="grid gap-2">{items.map((item) => renderItem(item))}</ul>;
  }

  const measuredItems = virtualizer.getVirtualItems();
  const virtualItems = measuredItems.length > 0
    ? measuredItems
    : items.slice(0, Math.min(items.length, 24)).map((_, index) => ({
        index,
        start: index * 68,
        end: (index + 1) * 68,
      }));
  const topSpacer = virtualItems.length > 0 ? virtualItems[0]!.start : 0;
  const bottomSpacer = virtualItems.length > 0
    ? Math.max(0, virtualizer.getTotalSize() - virtualItems[virtualItems.length - 1]!.end)
    : 0;

  return (
    <div ref={scrollRef} className="max-h-160 overflow-y-auto" data-slot="session-events-virtual-list">
      <ul className="grid gap-2">
        {topSpacer > 0 && <li aria-hidden="true" ref={(node) => { if (node) node.style.blockSize = `${topSpacer}px`; }} />}
        {virtualItems.map((row) => renderItem(items[row.index]!, row.index))}
        {bottomSpacer > 0 && <li aria-hidden="true" ref={(node) => { if (node) node.style.blockSize = `${bottomSpacer}px`; }} />}
      </ul>
    </div>
  );
}

export function formatElapsed(ms?: number): string {
  if (!ms || ms <= 0) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  return `${(ms / 60_000).toFixed(1)}m`;
}

function eventKindLabel(kind: string, t: Translator): string {
  if (kind.startsWith("user.")) return t("autopilot.sessionDetail.eventUser");
  if (kind.startsWith("assistant.")) return t("autopilot.sessionDetail.eventAssistant");
  if (kind.includes("approval")) return t("autopilot.sessionDetail.eventApproval");
  if (kind.includes("tool.call") || kind.includes("tool_use")) return t("autopilot.sessionDetail.eventToolCall");
  if (kind.includes("tool.result") || kind.includes("tool_result")) return t("autopilot.sessionDetail.eventToolResult");
  return t("autopilot.sessionDetail.eventSystem");
}

function extractEventPreview(payload: unknown): string | null {
  if (payload == null) return null;
  if (typeof payload === "string") return payload;
  if (typeof payload === "object") {
    const record = payload as Record<string, unknown>;
    const candidate = record.text ?? record.message ?? record.content ?? record.toolName ?? record.summary ?? record.reason;
    if (typeof candidate === "string" && candidate.trim()) return candidate;
  }
  return null;
}
