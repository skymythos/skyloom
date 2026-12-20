import { useMutation, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { SkybotSchedule, SkybotScheduleInput } from "../api/generated/models";
import {
  skybotScheduleCreate,
  skybotScheduleRunNow,
  skybotScheduleUpdate,
} from "../api/generated/skybot-schedules/skybot-schedules";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import { completeChatActionForm } from "../lib/http-api";
import { createCadenceDraft } from "../lib/skybot-schedule-cadence";
import type { ChatActionProposal } from "../lib/types";
import type { SkybotScheduleFormSeed } from "./skybot-schedule-dialogs";

const LazySkybotScheduleFormDialog = lazy(() =>
  import("./skybot-schedule-dialogs").then((module) => ({
    default: module.SkybotScheduleFormDialog,
  })),
);
import { toast } from "./ui/sonner";
import { useI18n } from "./use-i18n";

export interface SkybotScheduleProposalDraft {
  workspaceId: string;
  operation: "create" | "update";
  scheduleId?: string;
  projectId?: string;
  conversationId?: string;
  name: string;
  prompt: string;
  scheduleKind: "once" | "recurring";
  cronExpr?: string;
  runAt?: string;
  untilAt?: string;
  timezone: string;
  sessionMode: "fresh" | "thread";
  autoArchive: boolean;
  captureMemory: boolean;
  maxDurationSeconds?: number;
  enabled?: boolean;
  actionMode?: SkybotScheduleInput["actionMode"];
  runtimeId?: string;
  modelGatewayId?: string;
  modelId?: string;
  graceSeconds?: number;
  retentionKeepRuns?: number;
}

function readString(record: Record<string, unknown>, key: string): string | undefined {
  const value = record[key];
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

function readBoolean(record: Record<string, unknown>, key: string): boolean | undefined {
  const value = record[key];
  return typeof value === "boolean" ? value : undefined;
}

function readNumber(record: Record<string, unknown>, key: string): number | undefined {
  const value = record[key];
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

export function parseSkybotScheduleProposalDraft(
  proposal: ChatActionProposal,
): SkybotScheduleProposalDraft | null {
  if (proposal.kind !== "skybot_schedule.upsert" || !proposal.payload || typeof proposal.payload !== "object") {
    return null;
  }
  const p = proposal.payload;
  const op = p.operation === "update" ? "update" : "create";
  const scheduleKind = p.scheduleKind === "once" ? "once" : "recurring";
  const sessionMode = p.sessionMode === "fresh" ? "fresh" : "thread";
  const actionModeRaw = readString(p, "actionMode");
  const actionMode: SkybotScheduleInput["actionMode"] =
    actionModeRaw === "smart_approval" || actionModeRaw === "automatic"
      ? actionModeRaw
      : undefined;

  return {
    workspaceId: readString(p, "workspaceId") ?? proposal.workspaceId,
    operation: op,
    scheduleId: readString(p, "scheduleId"),
    projectId: readString(p, "projectId"),
    conversationId: readString(p, "conversationId"),
    name: readString(p, "name") ?? proposal.summary,
    prompt: readString(p, "prompt") ?? "",
    scheduleKind,
    cronExpr: readString(p, "cronExpr"),
    runAt: readString(p, "runAt"),
    untilAt: readString(p, "untilAt"),
    timezone: readString(p, "timezone") ?? "UTC",
    sessionMode,
    autoArchive: readBoolean(p, "autoArchive") ?? false,
    captureMemory: readBoolean(p, "captureMemory") ?? false,
    maxDurationSeconds: readNumber(p, "maxDurationSeconds"),
    enabled: readBoolean(p, "enabled"),
    actionMode,
    runtimeId: readString(p, "runtimeId"),
    modelGatewayId: readString(p, "modelGatewayId"),
    modelId: readString(p, "modelId"),
    graceSeconds: readNumber(p, "graceSeconds"),
    retentionKeepRuns: readNumber(p, "retentionKeepRuns"),
  };
}

export function draftToScheduleSeed(draft: SkybotScheduleProposalDraft): SkybotScheduleFormSeed {
  const cadence = createCadenceDraft({
    scheduleKind: draft.scheduleKind,
    cronExpr: draft.cronExpr,
    runAt: draft.runAt,
    untilAt: draft.untilAt,
    timezone: draft.timezone,
  });
  return {
    operation: draft.operation,
    scheduleId: draft.scheduleId,
    name: draft.name,
    prompt: draft.prompt,
    cadence,
    sessionMode: draft.sessionMode,
    conversationId: draft.conversationId,
    projectId: draft.projectId,
    autoArchive: draft.autoArchive,
    captureMemory: draft.captureMemory,
    maxDurationSeconds: draft.maxDurationSeconds,
    enabled: draft.enabled,
    actionMode: draft.actionMode,
    runtimeId: draft.runtimeId,
    modelGatewayId: draft.modelGatewayId,
    modelId: draft.modelId,
    graceSeconds: draft.graceSeconds,
    retentionKeepRuns: draft.retentionKeepRuns,
  };
}

export interface SkybotScheduleProposalController {
  activeProposal: ChatActionProposal | null;
  openProposal: (proposal: ChatActionProposal) => void;
  closeProposal: () => void;
  submitActiveProposal: (input: SkybotScheduleInput, runImmediately: boolean) => void;
  retryReceipt: (proposal: ChatActionProposal) => void;
  savedPendingReceiptById: Record<string, SkybotSchedule>;
  receiptFailedId: string | null;
  busy: boolean;
  submitError: unknown;
}

export function useSkybotScheduleProposalController({
  workspaceId,
  conversationId,
  proposals,
  conversationLoaded,
  liveProposalIds,
  viewingPast,
  executionEnvironment,
  onCompleted,
}: {
  workspaceId: string;
  conversationId: string;
  proposals: readonly ChatActionProposal[];
  conversationLoaded: boolean;
  liveProposalIds: ReadonlySet<string>;
  viewingPast: boolean;
  executionEnvironment?: ExecutionEnvironment;
  onCompleted: (applied?: ChatActionProposal) => void;
}): SkybotScheduleProposalController {
  const { t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const [activeProposalId, setActiveProposalId] = useState<string | null>(null);
  const [savedPendingReceiptById, setSavedPendingReceiptById] = useState<Record<string, SkybotSchedule>>({});
  const [receiptFailedId, setReceiptFailedId] = useState<string | null>(null);
  const [submitError, setSubmitError] = useState<unknown>(null);

  const hydratedConversationRef = useRef<string | null>(null);
  const seenProposalIdsRef = useRef<Set<string>>(new Set());

  const scheduleProposals = useMemo(
    () => proposals.filter((proposal) => proposal.kind === "skybot_schedule.upsert"),
    [proposals],
  );

  useEffect(() => {
    setActiveProposalId(null);
    setSubmitError(null);
    setReceiptFailedId(null);
    hydratedConversationRef.current = null;
    seenProposalIdsRef.current = new Set();
  }, [conversationId]);

  // 仅在实时首次收到新 pending 提案时自动拉起弹窗；刷新或切会话回放的历史提案不自动弹，保留卡片供用户手动打开。
  useEffect(() => {
    if (!conversationId || !conversationLoaded) return;
    if (hydratedConversationRef.current !== conversationId) {
      hydratedConversationRef.current = conversationId;
      for (const proposal of scheduleProposals) {
        if (!liveProposalIds.has(proposal.id)) {
          seenProposalIdsRef.current.add(proposal.id);
        }
      }
    }
    if (viewingPast) return;
    const freshPending = [...scheduleProposals]
      .reverse()
      .find((proposal) => proposal.status === "pending" && !seenProposalIdsRef.current.has(proposal.id));
    if (freshPending) {
      seenProposalIdsRef.current.add(freshPending.id);
      setSubmitError(null);
      setActiveProposalId(freshPending.id);
    }
  }, [conversationId, conversationLoaded, liveProposalIds, scheduleProposals, viewingPast]);

  const activeProposal = useMemo(() => {
    if (!activeProposalId) return null;
    const found = scheduleProposals.find((proposal) => proposal.id === activeProposalId);
    return found?.status === "pending" ? found : null;
  }, [activeProposalId, scheduleProposals]);

  const syncSavedScheduleToCache = useCallback(
    (saved: SkybotSchedule) => {
      if (!workspaceId) return;
      queryClient.setQueryData<SkybotSchedule[]>(["skybot-schedules", workspaceId], (prev) => {
        if (!prev) return [saved];
        const exists = prev.some((item) => item.id === saved.id);
        return exists ? prev.map((item) => (item.id === saved.id ? saved : item)) : [saved, ...prev];
      });
      void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-triage", workspaceId] });
    },
    [queryClient, workspaceId],
  );

  const completeReceipt = useCallback(
    async (proposal: ChatActionProposal, saved: SkybotSchedule) => {
      const link = `/w/${encodeURIComponent(workspaceId)}/skybot/schedules?schedule=${encodeURIComponent(saved.id)}`;
      return await completeChatActionForm(
        workspaceId,
        proposal.id,
        proposal.revision,
        `skybot-schedule-proposal:${proposal.id}:v${proposal.revision}`,
        { resourceKind: "skybot_schedule", resourceId: saved.id, link },
        executionEnvironment,
      );
    },
    [executionEnvironment, workspaceId],
  );

  const saveMutation = useMutation({
    mutationFn: async ({
      proposal,
      input,
      runImmediately,
    }: {
      proposal: ChatActionProposal;
      input: SkybotScheduleInput;
      runImmediately: boolean;
    }) => {
      const draft = parseSkybotScheduleProposalDraft(proposal);
      let saved = savedPendingReceiptById[proposal.id];
      if (!saved) {
        const res =
          draft?.operation === "update" && draft.scheduleId
            ? await skybotScheduleUpdate(encodeURIComponent(workspaceId), encodeURIComponent(draft.scheduleId), input)
            : await skybotScheduleCreate(encodeURIComponent(workspaceId), input);
        saved = res.data;
        if (!saved?.id) {
          throw new Error("missing saved schedule id");
        }
        if (runImmediately) {
          await skybotScheduleRunNow(encodeURIComponent(workspaceId), encodeURIComponent(saved.id));
        }
        syncSavedScheduleToCache(saved);
        setSavedPendingReceiptById((prev) => ({ ...prev, [proposal.id]: saved! }));
      }
      let applied: ChatActionProposal;
      try {
        applied = await completeReceipt(proposal, saved);
      } catch (err) {
        setReceiptFailedId(proposal.id);
        throw err;
      }
      return { proposalId: proposal.id, applied, operation: draft?.operation ?? "create" };
    },
    onSuccess: ({ proposalId, applied, operation }) => {
      setSubmitError(null);
      setReceiptFailedId((prev) => (prev === proposalId ? null : prev));
      setSavedPendingReceiptById((prev) => {
        if (!(proposalId in prev)) return prev;
        const next = { ...prev };
        delete next[proposalId];
        return next;
      });
      setActiveProposalId(null);
      onCompleted(applied);
      toast.success(t(operation === "update" ? "skybot.schedules.inlineCardUpdated" : "skybot.schedules.inlineCardCreated"));
    },
    onError: (err) => {
      setSubmitError(err);
      toast.error(formatError(err, "skybot.schedules.operationFailed"));
    },
  });

  const retryReceiptMutation = useMutation({
    mutationFn: async (proposal: ChatActionProposal) => {
      const saved = savedPendingReceiptById[proposal.id];
      if (!saved) throw new Error("missing saved schedule for receipt retry");
      const applied = await completeReceipt(proposal, saved);
      return { proposalId: proposal.id, applied };
    },
    onSuccess: ({ proposalId, applied }) => {
      setReceiptFailedId((prev) => (prev === proposalId ? null : prev));
      setSavedPendingReceiptById((prev) => {
        if (!(proposalId in prev)) return prev;
        const next = { ...prev };
        delete next[proposalId];
        return next;
      });
      setActiveProposalId(null);
      onCompleted(applied);
    },
    onError: (err) => {
      setSubmitError(err);
      toast.error(formatError(err, "skybot.schedules.operationFailed"));
    },
  });

  const openProposal = useCallback((proposal: ChatActionProposal) => {
    seenProposalIdsRef.current.add(proposal.id);
    setSubmitError(null);
    setActiveProposalId(proposal.id);
  }, []);

  const closeProposal = useCallback(() => {
    setSubmitError(null);
    setActiveProposalId(null);
  }, []);

  const submitActiveProposal = useCallback(
    (input: SkybotScheduleInput, runImmediately: boolean) => {
      if (!activeProposal) return;
      saveMutation.mutate({ proposal: activeProposal, input, runImmediately });
    },
    [activeProposal, saveMutation],
  );

  const retryReceipt = useCallback(
    (proposal: ChatActionProposal) => {
      retryReceiptMutation.mutate(proposal);
    },
    [retryReceiptMutation],
  );

  return {
    activeProposal,
    openProposal,
    closeProposal,
    submitActiveProposal,
    retryReceipt,
    savedPendingReceiptById,
    receiptFailedId,
    busy: saveMutation.isPending || retryReceiptMutation.isPending,
    submitError,
  };
}

export function SkybotScheduleProposalDialogHost({
  controller,
}: {
  controller: SkybotScheduleProposalController;
}) {
  const proposal = controller.activeProposal;
  const draft = useMemo(() => (proposal ? parseSkybotScheduleProposalDraft(proposal) : null), [proposal]);
  const seed = useMemo(() => (draft ? draftToScheduleSeed(draft) : undefined), [draft]);
  if (!proposal || !seed) return null;
  return (
    <Suspense fallback={null}>
      <LazySkybotScheduleFormDialog
        key={`${proposal.id}:${proposal.revision}`}
        workspaceId={proposal.workspaceId}
        seed={seed}
        busy={controller.busy}
        error={controller.submitError}
        onClose={controller.closeProposal}
        onSubmit={controller.submitActiveProposal}
      />
    </Suspense>
  );
}
