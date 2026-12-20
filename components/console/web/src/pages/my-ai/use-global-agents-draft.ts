import { useEffect, useRef, useState, type RefObject } from "react";
import { useQuery } from "@tanstack/react-query";
import { ApiClientError, isResourceAccessError } from "../../api/errors";
import type { PersonalInstructions } from "../../api/generated/models";
import { useClientDraftScope, type ClientDraftScope } from "../../lib/client-draft-scope";
import { getPersonalInstructions, savePersonalInstructions } from "../../lib/personal-instructions";
import { useSettingsMutation } from "../../lib/settings-mutation";

type Draft = { text: string; savedText: string; revision: number; enabled: boolean; conflict: boolean };
const drafts = new WeakMap<ClientDraftScope, Map<string, Draft>>();
function storeFor(scope: ClientDraftScope) {
  let store = drafts.get(scope);
  if (!store) {
    store = new Map();
    drafts.set(scope, store);
    const beforeUnload = (event: BeforeUnloadEvent) => {
      if ([...store!.values()].some(draft => draft.text !== draft.savedText)) { event.preventDefault(); event.returnValue = ""; }
    };
    window.addEventListener("beforeunload", beforeUnload);
    scope.onClear(() => { window.removeEventListener("beforeunload", beforeUnload); store!.clear(); drafts.delete(scope); });
  }
  return store;
}
function fromSaved(value: PersonalInstructions): Draft {
  return { text: value.text, savedText: value.text, revision: value.revision, enabled: value.enabled, conflict: false };
}

export function useGlobalAgentsDraft(ownerId: string, workspaceId: string) {
  const scope = useClientDraftScope(workspaceId);
  const store = storeFor(scope);
  const [draft, setDraft] = useState<Draft | undefined>(() => store.get(ownerId));
  const [limitError, setLimitError] = useState(false);
  const submitting = useRef(false);
  useEffect(() => scope.subscribe(() => { if (!scope.isActive) setDraft(undefined); }), [scope]);
  const validScope = scope.isActive && (scope.userId === ownerId || scope.userId === "standalone");
  const query = useQuery({
    queryKey: ["personal-instructions", ownerId, workspaceId, scope.getSnapshot()],
    queryFn: async ({ signal }) => {
      const valid = scope.capture();
      const value = await getPersonalInstructions(ownerId, signal);
      scope.assertCurrent(valid);
      return value;
    },
    enabled: Boolean(ownerId && validScope), retry: false, gcTime: 0,
  });
  function update(next: Draft) { store.set(ownerId, next); setDraft(next); }
  useEffect(() => {
    const current = store.get(ownerId);
    if (query.data && !current) update(fromSaved(query.data));
    else if (query.data && current && current.revision !== query.data.revision && !current.conflict) update({ ...current, conflict: true });
    if (query.error && isResourceAccessError(query.error)) { store.delete(ownerId); setDraft(undefined); scope.clear(); }
    // The store is scoped to the access lifecycle and remains stable until cleared.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query.data, query.error, ownerId, store]);
  const save = useDraftSave(ownerId, scope, store, update, submitting);
  function submit() {
    const current = store.get(ownerId);
    if (!validScope || query.isError || !current || current.conflict || submitting.current || save.isPending) return;
    if (Array.from(current.text).length > 6000) { setLimitError(true); return; }
    setLimitError(false);
    submitting.current = true;
    save.mutate(current);
  }
  async function reload() {
    const result = await query.refetch();
    const current = store.get(ownerId);
    if (result.isSuccess && result.data && current && scope.isActive) {
      update({ ...current, revision: result.data.revision, savedText: result.data.text, enabled: result.data.enabled, conflict: false });
      save.reset();
    }
  }
  return { query, draft: validScope ? draft : undefined, save, limitError, submit, reload,
    change: (text: string) => { const current = store.get(ownerId); if (current) update({ ...current, text }); setLimitError(false); if (save.isError && !current?.conflict) save.reset(); },
  };
}

function useDraftSave(ownerId: string, scope: ClientDraftScope, store: Map<string, Draft>, update: (draft: Draft) => void, submitting: RefObject<boolean>) {
  return useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: async (current: Draft) => {
      const valid = scope.capture();
      const result = await savePersonalInstructions(ownerId, { text: current.text, enabled: true, expectedRevision: current.revision });
      scope.assertCurrent(valid);
      return result;
    },
    onSuccess: (result, sent) => {
      const current = store.get(ownerId);
      if (current) update({ ...fromSaved(result), text: current.text === sent.text ? result.text : current.text });
    },
    onSettled: () => { submitting.current = false; },
    onError: error => {
      if (isResourceAccessError(error)) { store.delete(ownerId); scope.clear(); }
      else if (error instanceof ApiClientError && error.status === 409) {
        const current = store.get(ownerId);
        if (current) update({ ...current, conflict: true });
      }
    },
  });
}
