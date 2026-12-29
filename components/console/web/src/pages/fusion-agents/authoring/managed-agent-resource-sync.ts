import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { useSearchParams } from "react-router-dom";
import type { AutopilotManagedAgent } from "../../../api/generated/models";
import { useRegisterResourceCreationPage } from "../../../components/resource-creation-session";
import {
  applyManagedAgentCandidate,
  parseManagedAgentProposalSource,
  serializeManagedAgentDraftSource,
  type ManagedAgentProposalPatch,
} from "../../../lib/autopilot/managed-agent-draft";

export function hasLocalManagedAgentDraft(draft: AutopilotManagedAgent): boolean {
  return Boolean(
    draft.name.trim()
      || draft.responsibility?.trim()
      || draft.instructions?.trim()
      || draft.employeeRefId?.trim()
      || (draft.skills?.length ?? 0) > 0
      || (draft.mcpBindings?.length ?? 0) > 0,
  );
}

export function useManagedAgentResourceSync({
  workspaceId,
  isNew,
  draft,
  setDraft,
}: {
  workspaceId: string;
  isNew: boolean;
  draft: AutopilotManagedAgent;
  setDraft: Dispatch<SetStateAction<AutopilotManagedAgent>>;
}) {
  const [params, setParams] = useSearchParams();
  const [manualStage, setManualStage] = useState(() => params.get("method") !== "assistant");
  const hasLocalDraft = isNew && hasLocalManagedAgentDraft(draft);
  const enterManualForm = useCallback(() => {
    setManualStage(true);
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      next.set("method", "form");
      return next;
    }, { replace: true });
  }, [setParams]);

  const returnToAssistantForm = useCallback(() => {
    setManualStage(false);
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      next.set("method", "assistant");
      return next;
    }, { replace: true });
  }, [setParams]);

  const resourceSession = useRegisterResourceCreationPage({
    enabled: isNew,
    instanceKey: `${workspaceId}:managed-agent-create`,
    kind: "managed_agent",
    scope: "workspace",
    hasLocalDraft: hasLocalDraft || manualStage || params.get("method") !== "assistant",
    onEnterManual: enterManualForm,
    onReturnToAssistant: returnToAssistantForm,
  });

  const handledDraftVersion = useRef("");
  const applyingCandidateRef = useRef(false);
  const manualEditedRef = useRef(false);
  const previousSnapshotRef = useRef("");
  const [conflictCandidate, setConflictCandidate] = useState<{
    draftId: string;
    source: string;
    patch: ManagedAgentProposalPatch;
  }>();

  const draftSnapshot = serializeManagedAgentDraftSource(draft);
  useEffect(() => {
    if (!previousSnapshotRef.current) {
      previousSnapshotRef.current = draftSnapshot;
      return;
    }
    if (previousSnapshotRef.current === draftSnapshot) return;
    previousSnapshotRef.current = draftSnapshot;
    if (!applyingCandidateRef.current && resourceSession?.primaryDraft) {
      manualEditedRef.current = true;
    }
  }, [draftSnapshot, Boolean(resourceSession?.primaryDraft)]);

  useEffect(() => {
    const primary = resourceSession?.primaryDraft;
    if (!isNew || !primary || primary.resourceKind !== "managed_agent") {
      handledDraftVersion.current = "";
      manualEditedRef.current = false;
      setConflictCandidate(undefined);
      return;
    }
    const candidateSource = primary.pending ? primary.pending.candidate.source : primary.source;
    const versionKey = `${primary.draftId}:${primary.revision}:${primary.pending?.proposalId ?? ""}`;
    if (handledDraftVersion.current === versionKey) return;
    const hadPreviousVersion = handledDraftVersion.current !== "";
    handledDraftVersion.current = versionKey;
    const candidate = parseManagedAgentProposalSource(candidateSource);
    if (!candidate) return;
    if (primary.pending || (hadPreviousVersion && manualEditedRef.current)) {
      setConflictCandidate({ draftId: primary.draftId, source: candidateSource, patch: candidate });
      return;
    }
    applyingCandidateRef.current = true;
    setDraft((prev) => applyManagedAgentCandidate(prev, candidate));
    manualEditedRef.current = false;
    setConflictCandidate(undefined);
    queueMicrotask(() => { applyingCandidateRef.current = false; });
  }, [isNew, resourceSession?.primaryDraft, setDraft]);

  const inStageOne = isNew && !manualStage && params.get("method") === "assistant" && !hasLocalDraft && (!resourceSession || resourceSession.stage === "stage1");
  const selectedChildDraft = isNew && resourceSession?.active && resourceSession.selectedDraftId !== "primary"
    ? resourceSession.childDrafts.find((item) => item.draftId === resourceSession.selectedDraftId)
    : undefined;

  const adoptConflictCandidate = () => {
    if (!conflictCandidate) return;
    applyingCandidateRef.current = true;
    setDraft((prev) => applyManagedAgentCandidate(prev, conflictCandidate.patch));
    manualEditedRef.current = false;
    if (resourceSession?.primaryDraft?.pending) resourceSession.controller.store.review(conflictCandidate.draftId, true);
    setConflictCandidate(undefined);
    queueMicrotask(() => { applyingCandidateRef.current = false; });
  };

  const keepManualDraft = () => {
    if (!conflictCandidate) return;
    if (resourceSession?.primaryDraft?.pending) resourceSession.controller.store.review(conflictCandidate.draftId, false);
    setConflictCandidate(undefined);
  };

  const returnToAssistant = () => {
    if (resourceSession) resourceSession.returnToAssistantMode();
    else returnToAssistantForm();
  };

  return {
    resourceSession,
    inStageOne,
    selectedChildDraft,
    conflictCandidate,
    draftSnapshot,
    enterManualForm,
    returnToAssistant,
    adoptConflictCandidate,
    keepManualDraft,
  };
}
