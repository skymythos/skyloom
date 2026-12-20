import { useEffect, useMemo, useRef, useSyncExternalStore } from "react";
import { useConsoleStateMutation as useMutation } from "./console-state-provider";
import { useClientDraftScope } from "../lib/client-draft-scope";
import { platformResourceStore } from "../lib/platform-resource-store";
import { completeChatActionForm } from "../lib/http-api";
import type { ChatActionProposal } from "../lib/types";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import type { CandidateSourceNormalizer, PlatformResourceDraft, PlatformResourceResult } from "../lib/platform-resource-draft";

let loadedNormalizer: CandidateSourceNormalizer | undefined;
let normalizerPromise: Promise<CandidateSourceNormalizer> | undefined;
function loadCandidateNormalizer() {
  if (loadedNormalizer) return Promise.resolve(loadedNormalizer);
  normalizerPromise ??= import("../lib/marketplace-candidate-normalize").then(m => {
    loadedNormalizer = m.normalizeCreationCandidateSource;
    return loadedNormalizer;
  });
  return normalizerPromise;
}

type Input = { userId: string; workspaceId: string; conversationId: string; enabled: boolean; proposals: ChatActionProposal[]; environment?: ExecutionEnvironment; onCompleted: () => void };

export function usePlatformResourceDrafts(input: Input) {
  const scope = useClientDraftScope(input.workspaceId);
  const epoch = scope.getSnapshot();
  const store = useMemo(() => platformResourceStore(scope, input.userId, input.conversationId), [scope, epoch, input.userId, input.conversationId]);
  const receiptLocks = useRef(new Set<string>());
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  useEffect(() => {
    if (!input.enabled || !input.userId || !input.conversationId) return;
    const trusted = input.proposals.filter(p => p.workspaceId === input.workspaceId && p.userId === input.userId && p.conversationId === input.conversationId);
    const needsNormalizer = trusted.some(p => p.kind === "resource.create" && (p.payload.resourceKind === "worknode" || p.payload.resourceKind === "flow"));
    if (!needsNormalizer || loadedNormalizer) {
      store.sync(trusted, loadedNormalizer);
      return;
    }
    let active = true;
    void loadCandidateNormalizer().then(normalize => {
      if (active) store.sync(trusted, normalize);
    });
    return () => { active = false; };
  }, [store, input.enabled, input.userId, input.workspaceId, input.conversationId, input.proposals, snapshot.busy]);
  const complete = useMutation({
    mutationFn: async (draft: PlatformResourceDraft) => {
      const valid = scope.capture();
      if (!valid() || !input.enabled || !draft.result || receiptLocks.current.has(draft.draftId)) return;
      receiptLocks.current.add(draft.draftId);
      store.busy(draft.draftId, true, "receipt");
      try {
        const proposal = await completeChatActionForm(input.workspaceId, draft.originProposalId, draft.originRevision, `resource-receipt:${draft.originProposalId}`, draft.result, input.environment);
        if (valid()) store.sync([proposal]);
      } finally { receiptLocks.current.delete(draft.draftId); store.busy(draft.draftId, false, "receipt"); }
    },
    onSettled: () => input.onCompleted(),
  });
  const created = (id: string, result: PlatformResourceResult) => {
    store.created(id, result);
    const draft = store.getSnapshot().drafts.find(item => item.draftId === id);
    if (draft?.status === "receipt_pending") complete.mutate(draft);
  };
  return {
    ...snapshot, drafts: input.enabled ? snapshot.drafts : [], store, created,
    active: input.enabled ? snapshot.drafts.find(item => item.draftId === snapshot.activeId) : undefined,
    contextDraft: input.enabled ? snapshot.drafts.find(item => item.draftId === snapshot.contextId && item.status === "editing") : undefined,
    receiptErrorId: complete.isError ? complete.variables?.draftId : undefined,
    retryReceipt: (draft: PlatformResourceDraft) => { if (!store.getSnapshot().busy.includes(draft.draftId)) complete.mutate(draft); },
  };
}

export type PlatformResourceController = ReturnType<typeof usePlatformResourceDrafts>;
