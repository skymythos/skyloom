import { useState } from "react";
import { Button } from "../ui/button";
import { useI18n } from "../use-i18n";
import { capabilityReferenceKey } from "../../pages/agent-create-capabilities";
import { useEmployeeDraftBinding, type EmployeeDraftBinding, type EmployeeDraftPatch } from "./employee-draft-context";

type AppliedChange = { target: EmployeeDraftBinding; before: EmployeeDraftPatch; after: EmployeeDraftPatch };
export function useEmployeeDraftProposal(workspaceId: string) {
  const draft = useEmployeeDraftBinding(workspaceId);
  const [change, setChange] = useState<AppliedChange>();
  const [undone, setUndone] = useState(false);
  function apply(patch: EmployeeDraftPatch, proposalId?: string) {
    if (!draft) return false;
    const before = { ...draft.read() };
    const applied = proposalId && draft.applyGenerated ? draft.applyGenerated(proposalId, patch) : draft.apply(patch);
    if (!applied) return false;
    if (applied === "unchanged") return true;
    setChange({ target: draft, before, after: { ...before, ...patch } });
    setUndone(false);
    return true;
  }
  function undo() {
    if (!change || change.target !== draft) return;
    const current = draft.read();
    const patch: EmployeeDraftPatch = {};
    for (const key of ["displayName", "description", "instructions"] as const) {
      if (change.before[key] !== change.after[key] && current[key] === change.after[key]) patch[key] = change.before[key] ?? "";
    }
    if (change.after.capabilityRefs) {
      const original = new Set((change.before.capabilityRefs ?? []).map(capabilityReferenceKey));
      const added = new Set(change.after.capabilityRefs.map(capabilityReferenceKey).filter(key => !original.has(key)));
      patch.capabilityRefs = (current.capabilityRefs ?? []).filter(ref => !added.has(capabilityReferenceKey(ref)));
    }
    if (!draft.apply(patch)) return;
    setChange(undefined);
    setUndone(true);
  }
  return { draft, undone, canUndo: Boolean(change && change.target === draft), apply, undo };
}
export type EmployeeDraftProposalState = ReturnType<typeof useEmployeeDraftProposal>;

export function EmployeeDraftUndo({ state }: { state: EmployeeDraftProposalState }) {
  const { t } = useI18n();
  return state.canUndo ? <Button variant="outline" size="sm" onClick={state.undo}>{t("agentCreate.undoDraft")}</Button> : null;
}
