import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, CalendarClock, Pause, Play } from "lucide-react";
import { useMemo } from "react";
import { Link } from "react-router-dom";
import type { SkybotSchedule } from "../api/generated/models";
import {
  skybotScheduleList,
  skybotScheduleUpdate,
} from "../api/generated/skybot-schedules/skybot-schedules";
import {
  formatScheduleCadence,
  scheduleToInput,
} from "../lib/skybot-schedule-cadence";
import type { ChatActionProposal } from "../lib/types";
import { parseSkybotScheduleProposalDraft } from "./skybot-schedule-proposal-controller";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { toast } from "./ui/sonner";
import { useI18n } from "./use-i18n";

export {
  draftToScheduleSeed,
  parseSkybotScheduleProposalDraft,
  SkybotScheduleProposalDialogHost,
  useSkybotScheduleProposalController,
  type SkybotScheduleProposalController,
  type SkybotScheduleProposalDraft,
} from "./skybot-schedule-proposal-controller";

export function SkybotScheduleProposalCard({
  proposal,
  workspaceId,
  rejecting,
  savedPendingReceipt,
  receiptError,
  receiptPending,
  onReview,
  onReject,
  onRetryReceipt,
}: {
  proposal: ChatActionProposal;
  workspaceId: string;
  rejecting?: boolean;
  savedPendingReceipt?: SkybotSchedule;
  receiptError?: boolean;
  receiptPending?: boolean;
  onReview: (proposal: ChatActionProposal) => void;
  onReject: (proposal: ChatActionProposal) => void;
  onRetryReceipt?: (proposal: ChatActionProposal) => void;
}) {
  const { t, language, formatError } = useI18n();
  const queryClient = useQueryClient();
  const draft = useMemo(() => parseSkybotScheduleProposalDraft(proposal), [proposal]);
  const appliedResourceId = proposal.status === "applied" ? proposal.result?.resourceId : undefined;

  const schedulesQuery = useQuery({
    queryKey: ["skybot-schedules", workspaceId],
    queryFn: async () => (await skybotScheduleList(encodeURIComponent(workspaceId))).data?.items ?? [],
    enabled: Boolean(workspaceId && appliedResourceId),
    staleTime: 30_000,
  });

  const liveSchedule = useMemo(() => {
    if (!appliedResourceId) return undefined;
    return schedulesQuery.data?.find((item) => item.id === appliedResourceId);
  }, [appliedResourceId, schedulesQuery.data]);

  const toggleMutation = useMutation({
    mutationFn: async (target: SkybotSchedule) => {
      const response = await skybotScheduleUpdate(
        encodeURIComponent(workspaceId),
        encodeURIComponent(target.id),
        scheduleToInput(target, { enabled: !target.enabled }),
      );
      return response.data;
    },
    onSuccess: (updated) => {
      if (updated) {
        queryClient.setQueryData<SkybotSchedule[]>(["skybot-schedules", workspaceId], (prev) =>
          prev?.map((item) => (item.id === updated.id ? updated : item)),
        );
      }
      void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
    },
    onError: (err) => toast.error(formatError(err, "skybot.schedules.operationFailed")),
  });

  if (!draft) return null;

  const cadenceSource = liveSchedule ?? {
    scheduleKind: draft.scheduleKind,
    cronExpr: draft.cronExpr,
    runAt: draft.runAt,
    timezone: draft.timezone,
  };
  const cadenceText = formatScheduleCadence(cadenceSource, t, language);
  const sessionLabel = t(
    (liveSchedule?.sessionMode ?? draft.sessionMode) === "thread"
      ? "skybot.schedules.sessionThread"
      : "skybot.schedules.sessionFresh",
  );

  if (proposal.status === "rejected") {
    return (
      <section
        data-slot="skybot-schedule-proposal-card"
        data-status="rejected"
        className="my-2 flex min-w-0 items-center justify-between gap-3 rounded-lg border border-border bg-surface-subtle px-3.5 py-2.5 text-xs"
      >
        <div className="flex min-w-0 items-center gap-2.5">
          <CalendarClock className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <span className="truncate font-medium text-muted-foreground">{draft.name}</span>
          <Badge tone="muted">{t("skybot.schedules.proposalRejected")}</Badge>
        </div>
      </section>
    );
  }

  if (proposal.status === "applied") {
    const canToggle = Boolean(liveSchedule && liveSchedule.status !== "completed");
    const detailLink =
      proposal.result?.link ||
      `/w/${encodeURIComponent(workspaceId)}/skybot/schedules${appliedResourceId ? `?schedule=${encodeURIComponent(appliedResourceId)}` : ""}`;
    const appliedBadgeKey = liveSchedule
      ? liveSchedule.status === "completed"
        ? "skybot.schedules.inlineCardCompleted"
        : liveSchedule.enabled
          ? draft.operation === "update"
            ? "skybot.schedules.inlineCardUpdated"
            : "skybot.schedules.inlineCardCreated"
          : "skybot.schedules.inlineCardPaused"
      : draft.operation === "update"
        ? "skybot.schedules.inlineCardUpdated"
        : "skybot.schedules.inlineCardCreated";
    const appliedTone = liveSchedule && !liveSchedule.enabled ? "muted" : "success";

    return (
      <section
        data-slot="skybot-schedule-proposal-card"
        data-status="applied"
        className="my-2 flex min-w-0 flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface-raised px-3.5 py-2.5 text-xs"
      >
        <div className="flex min-w-0 flex-1 items-center gap-2.5">
          <CalendarClock className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="truncate font-medium text-foreground">{liveSchedule?.name ?? draft.name}</span>
              <Badge tone={appliedTone}>{t(appliedBadgeKey)}</Badge>
            </div>
            <p className="m-0 mt-0.5 truncate text-muted-foreground">
              {cadenceText} · {sessionLabel}
            </p>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {canToggle && liveSchedule && (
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
            <Link to={detailLink}>
              {t("skybot.schedules.viewDetail")}
              <ArrowUpRight className="size-3.5" aria-hidden="true" />
            </Link>
          </Button>
        </div>
      </section>
    );
  }

  return (
    <section
      data-slot="skybot-schedule-proposal-card"
      data-status="pending"
      className="my-2 grid min-w-0 gap-2.5 rounded-lg border border-border bg-surface-raised px-3.5 py-3 text-xs"
    >
      <div className="flex min-w-0 items-start justify-between gap-3">
        <div className="flex min-w-0 flex-1 items-start gap-2.5">
          <CalendarClock className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="truncate font-medium text-foreground">{draft.name}</span>
              <Badge tone="warning">
                {t(draft.operation === "update" ? "skybot.schedules.proposalPendingUpdate" : "skybot.schedules.proposalPendingCreate")}
              </Badge>
              {draft.captureMemory && <Badge tone="muted">{t("skybot.schedules.proposalMemoryTag")}</Badge>}
            </div>
            <p className="m-0 mt-0.5 truncate text-muted-foreground">
              {cadenceText} · {draft.timezone} · {sessionLabel}
            </p>
          </div>
        </div>
      </div>

      {draft.prompt && (
        <p className="m-0 line-clamp-2 text-muted-foreground">{draft.prompt}</p>
      )}

      {receiptError && (
        <p role="alert" className="m-0 rounded-md bg-destructive-soft px-2.5 py-1.5 text-destructive">
          {t("skybot.schedules.proposalReceiptFailed")}
        </p>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-muted-foreground">{t("skybot.schedules.proposalHint")}</span>
        <div className="flex shrink-0 items-center gap-1.5">
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={Boolean(rejecting || receiptPending || savedPendingReceipt)}
            onClick={() => onReject(proposal)}
          >
            {t("skybot.schedules.proposalDiscard")}
          </Button>
          {savedPendingReceipt && onRetryReceipt ? (
            <Button
              type="button"
              size="sm"
              disabled={Boolean(receiptPending)}
              onClick={() => onRetryReceipt(proposal)}
            >
              {t("skybot.schedules.proposalRetryReceipt")}
            </Button>
          ) : (
            <Button
              type="button"
              size="sm"
              disabled={Boolean(rejecting)}
              onClick={() => onReview(proposal)}
            >
              {t("skybot.schedules.proposalReviewAndSave")}
            </Button>
          )}
        </div>
      </div>
    </section>
  );
}
