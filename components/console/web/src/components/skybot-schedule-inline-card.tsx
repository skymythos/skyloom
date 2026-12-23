import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, CalendarClock, Pause, Play } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import type { SkybotSchedule, SkybotScheduleRun } from "../api/generated/models";
import { skybotScheduleUpdate } from "../api/generated/skybot-schedules/skybot-schedules";
import { formatScheduleCadence, scheduleToInput } from "../lib/skybot-schedule-cadence";
import type { ChatConversationEvent } from "../lib/types";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { toast } from "./ui/sonner";
import { useI18n } from "./use-i18n";

export interface SkybotScheduleCardPayload {
  action?: string;
  cancelled?: boolean;
  deleted?: boolean;
  schedule?: SkybotSchedule;
  run?: SkybotScheduleRun;
}

const VALID_SCHEDULE_ACTIONS = new Set([
  "create",
  "update",
  "pause",
  "resume",
  "complete",
  "delete",
  "run_now",
  "report",
]);

function parseScheduleEventPayload(raw: unknown): SkybotScheduleCardPayload | null {
  let candidate = raw;
  if (typeof candidate === "string") {
    try {
      candidate = JSON.parse(candidate);
    } catch {
      return null;
    }
  }
  if (!candidate || typeof candidate !== "object") return null;
  const record = candidate as Partial<SkybotScheduleCardPayload>;
  if (typeof record.action !== "string" || !VALID_SCHEDULE_ACTIONS.has(record.action)) return null;
  if (!record.cancelled && (!record.schedule || typeof record.schedule !== "object" || !record.schedule.id)) {
    return null;
  }
  return record as SkybotScheduleCardPayload;
}

/** 仅从服务端持久化平台事件 skybot.schedule.updated 投影定时任务卡片，绝不从助手正文或工具返回文本猜测渲染。 */
export function extractSkybotScheduleEvents(
  events: readonly ChatConversationEvent[],
  turnId: string,
): { id: string; payload: SkybotScheduleCardPayload }[] {
  if (!turnId || !events.length) return [];
  const byKey = new Map<string, { id: string; payload: SkybotScheduleCardPayload }>();
  for (const event of events) {
    if (event.type !== "skybot.schedule.updated" || event.turnId !== turnId) continue;
    const payload = parseScheduleEventPayload(event.data);
    if (!payload) continue;
    const dedupKey = payload.schedule?.id ?? `event:${event.cursor}:${event.sequence}`;
    byKey.set(dedupKey, { id: dedupKey, payload });
  }
  return [...byKey.values()];
}

export function SkybotScheduleTurnCards({
  events,
  turnId,
  workspaceId,
}: {
  events: readonly ChatConversationEvent[];
  turnId?: string;
  workspaceId?: string;
}) {
  const cards = useMemo(
    () => (turnId ? extractSkybotScheduleEvents(events, turnId) : []),
    [events, turnId],
  );
  if (!cards.length) return null;
  return (
    <div className="space-y-1.5">
      {cards.map((card) => (
        <SkybotScheduleInlineCard key={card.id} workspaceId={workspaceId} payload={card.payload} />
      ))}
    </div>
  );
}

function actionLabelKey(payload: SkybotScheduleCardPayload) {
  if (payload.cancelled) return "skybot.schedules.inlineCardCancelled" as const;
  if (payload.deleted) return "skybot.schedules.inlineCardDeleted" as const;
  if (payload.action === "report") {
    if (payload.run?.outcome === "finding") return "skybot.schedules.outcomeFinding" as const;
    if (payload.run?.outcome === "no_update") return "skybot.schedules.outcomeNoUpdate" as const;
    return "skybot.schedules.inlineCardReported" as const;
  }
  switch (payload.action) {
    case "create":
      return "skybot.schedules.inlineCardCreated" as const;
    case "pause":
      return "skybot.schedules.inlineCardPaused" as const;
    case "resume":
      return "skybot.schedules.inlineCardResumed" as const;
    case "complete":
      return "skybot.schedules.inlineCardCompleted" as const;
    default:
      return "skybot.schedules.inlineCardUpdated" as const;
  }
}

export function SkybotScheduleInlineCard({
  workspaceId,
  payload,
}: {
  workspaceId?: string;
  payload: SkybotScheduleCardPayload;
}) {
  const { t, language, formatError } = useI18n();
  const queryClient = useQueryClient();
  const [schedule, setSchedule] = useState<SkybotSchedule | undefined>(payload.schedule);

  useEffect(() => {
    setSchedule(payload.schedule);
  }, [payload.schedule]);

  const cachedList = workspaceId
    ? queryClient.getQueryData<SkybotSchedule[]>(["skybot-schedules", workspaceId])
    : undefined;
  const liveSchedule = schedule?.id
    ? (cachedList?.find((item) => item.id === schedule.id) ?? schedule)
    : schedule;

  const toggleMutation = useMutation({
    mutationFn: async (target: SkybotSchedule) => {
      if (!workspaceId) return target;
      const response = await skybotScheduleUpdate(
        encodeURIComponent(workspaceId),
        encodeURIComponent(target.id),
        scheduleToInput(target, { enabled: !target.enabled }),
      );
      return response.data;
    },
    onSuccess: (updated) => {
      if (updated) {
        setSchedule(updated);
        if (workspaceId) {
          queryClient.setQueryData<SkybotSchedule[]>(["skybot-schedules", workspaceId], (prev) =>
            prev?.map((item) => (item.id === updated.id ? updated : item)),
          );
        }
      }
      if (workspaceId) {
        void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
      }
    },
    onError: (err) => toast.error(formatError(err, "skybot.schedules.operationFailed")),
  });

  const resolvedWorkspace = workspaceId || liveSchedule?.workspaceId || "";
  const isReport = payload.action === "report";
  const canToggle = Boolean(liveSchedule && resolvedWorkspace && !isReport && !payload.deleted && !payload.cancelled && liveSchedule.status !== "completed");
  const cadenceText = liveSchedule ? formatScheduleCadence(liveSchedule, t, language) : "";
  const badgeTone =
    payload.deleted || payload.cancelled
      ? "muted"
      : isReport
        ? payload.run?.outcome === "finding"
          ? "info"
          : "muted"
        : liveSchedule?.enabled
          ? "success"
          : "muted";

  return (
    <div
      data-slot="skybot-schedule-inline-card"
      className="my-2 flex min-w-0 flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface-raised px-3.5 py-2.5 text-xs"
    >
      <div className="flex min-w-0 flex-1 items-center gap-2.5">
        <CalendarClock className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="truncate font-medium text-foreground">
              {(isReport && payload.run?.inboxTitle) || liveSchedule?.name || t("skybot.schedules.inlineCardTitle")}
            </span>
            <Badge tone={badgeTone}>{t(actionLabelKey(payload))}</Badge>
          </div>
          {isReport && payload.run?.inboxSummary ? (
            <p className="m-0 mt-0.5 line-clamp-2 text-muted-foreground">
              {payload.run.inboxSummary}
            </p>
          ) : liveSchedule ? (
            <p className="m-0 mt-0.5 truncate text-muted-foreground">
              {cadenceText} · {t(liveSchedule.sessionMode === "thread" ? "skybot.schedules.sessionThread" : "skybot.schedules.sessionFresh")}
            </p>
          ) : null}
        </div>
      </div>

      {liveSchedule && resolvedWorkspace && !payload.deleted && (
        <div className="flex shrink-0 items-center gap-1.5">
          {canToggle && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={toggleMutation.isPending}
              onClick={() => toggleMutation.mutate(liveSchedule)}
            >
              {liveSchedule.enabled ? <Pause className="size-3.5" aria-hidden="true" /> : <Play className="size-3.5" aria-hidden="true" />}
              {t(liveSchedule.enabled ? "skybot.schedules.pauseAction" : "skybot.schedules.resumeAction")}
            </Button>
          )}
          <Button asChild size="sm" variant="ghost">
            <Link to={`/w/${encodeURIComponent(resolvedWorkspace)}/skybot/schedules?schedule=${encodeURIComponent(liveSchedule.id)}`}>
              {t("skybot.schedules.viewDetail")}
              <ArrowUpRight className="size-3.5" aria-hidden="true" />
            </Link>
          </Button>
        </div>
      )}
    </div>
  );
}
