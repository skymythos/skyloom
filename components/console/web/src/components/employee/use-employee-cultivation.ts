import { useEffect, useRef, useState } from "react";
import { CancelledError } from "@tanstack/react-query";
import { useConsoleStateGuard, useConsoleStateMutation, useConsoleStateQuery, useConsoleStateQueryClient } from "../console-state-provider";
import { colleagueQueryKey, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";
import type { EmployeeCapabilityChange, EmployeeCultivationState } from "../../lib/employee-cultivation";
import type { EmployeeMaterial } from "../../lib/employee-materials";
import { createRequestId } from "../../lib/request-id";
import { LocalizedError } from "../../lib/i18n-errors";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { useCultivationRecovery, type CultivationDraft as Draft } from "./employee-cultivation-recovery";

type Action = { kind: "prepare" | "verify" | "apply" } | { kind: "edit"; changes: EmployeeCapabilityChange[] };

/** 草稿持有起始 CAS；后台刷新不能把旧输入悄悄应用到新基础。 */
function useCultivationDraft(scope: ColleagueScope, employee: Employee, api: ColleagueApi) {
  const client = useConsoleStateQueryClient();
  const guard = useConsoleStateGuard();
  const queryKey = colleagueQueryKey(scope, "cultivation", employee.id);
  const target = { ...scope, employeeId: employee.id };
  const [draft, setDraft] = useState<Draft>();
  const locked = useRef(false);
  const active = useRef(true);
  const keys = useRef(new Map<string, string>());
  useEffect(() => { active.current = true; return () => { active.current = false; }; }, []);
  const assertActive = () => {
    guard();
    if (!active.current) throw new CancelledError({ silent: true });
  };
  const query = useConsoleStateQuery({ queryKey, queryFn: async ({ signal }) => { assertActive(); const value = await api.cultivation!(target, signal); assertActive(); return value; }, enabled: Boolean(api.cultivation && employee.canTrain), retry: false });
  const state = query.data;
  const materials = draft?.materials ?? state?.materials ?? [];
  const guidance = draft?.guidance ?? state?.guidance ?? "";
  const command = (revision: number, action: string) => {
    assertActive();
    const fingerprint = JSON.stringify([revision, action]);
    if (!keys.current.has(fingerprint)) keys.current.set(fingerprint, createRequestId());
    return { ...target, expectedRevision: revision, idempotencyKey: keys.current.get(fingerprint)! };
  };
  const receive = async (value: EmployeeCultivationState) => {
    assertActive();
    await client.cancelQueries({ queryKey });
    assertActive();
    client.setQueryData(queryKey, value);
    setDraft(undefined);
  };
  const persist = async (value: Draft) => {
    if (new TextEncoder().encode(value.guidance).length > 16 * 1024) throw new LocalizedError("employee.cultivation.guidanceSize");
    const saved = await api.saveCultivation!({ ...command(value.baseRevision, JSON.stringify(value)), materials: value.materials, guidance: value.guidance });
    await receive(saved);
    return saved;
  };
  const refreshMaterials = (items: EmployeeMaterial[]) => {
    if (active.current && items.some(item => item.kind !== "markdown")) { guard(); void client.invalidateQueries({ queryKey }); }
  };
  return { client, queryKey, draft, setDraft, locked, active, assertActive, query, state, materials, guidance, command, receive, persist, refreshMaterials };
}

/** 员工与身份由宿主 key 隔离；保存和业务动作共用锁与稳定幂等键。 */
export function useEmployeeCultivation(scope: ColleagueScope, employee: Employee, api: ColleagueApi, onApplied?: () => void) {
  const { client, queryKey, draft, setDraft, locked, active, assertActive, query, state, materials, guidance, command, receive, persist, refreshMaterials } = useCultivationDraft(scope, employee, api);
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: persist, onError: (error, input) => recovery.capture(error, { ...state!, ...input }, true), onSettled: (_value, _error, input) => { locked.current = false; refreshMaterials(input.materials); } });
  const action = useConsoleStateMutation({
    meta: { feedback: { error: "inline", success: false } },
    mutationFn: async (input: Action) => {
      await client.cancelQueries({ queryKey });
      assertActive();
      const base = draft ? await persist(draft) : state!;
      const expectedEmployeeRevision = input.kind === "prepare" ? Math.max(recovery.employeeRevision, base.baseEmployeeRevision) : base.baseEmployeeRevision;
      const request = command(base.revision, JSON.stringify([input, expectedEmployeeRevision]));
      if (input.kind === "edit") return api.editCultivation!({ ...request, changes: input.changes });
      if (input.kind === "verify") return api.verifyCultivation!(request);
      if (input.kind === "prepare") return api.prepareCultivation!({ ...request, expectedEmployeeRevision });
      return api.applyCultivation!({ ...request, expectedEmployeeRevision });
    },
    onSuccess: async (value, input) => {
      await receive(value);
      if (input.kind === "apply") {
        void client.invalidateQueries({ queryKey: colleagueQueryKey(scope) });
        void client.invalidateQueries({ queryKey: ["marketplace-assets"] });
        if (active.current) onApplied?.();
      }
      if (input.kind === "prepare") recovery.prepared();
    },
    onError: (error, input) => recovery.capture(error, { ...state!, materials, guidance, ...(input.kind === "edit" ? { changes: input.changes } : {}) }, Boolean(draft)),
    onSettled: (_value, _error, input) => { locked.current = false; if (input.kind === "prepare") refreshMaterials(materials); },
  });
  const recovery = useCultivationRecovery({ scope, employee, api, assertActive, receive, setDraft, resetErrors: () => { save.reset(); action.reset(); } });
  function update(next: { materials?: EmployeeMaterial[]; guidance?: string }) {
    if (!state || locked.current) return;
    setDraft(current => ({ baseRevision: current?.baseRevision ?? state.revision, materials: current?.materials ?? state.materials, guidance: current?.guidance ?? state.guidance, ...next }));
    save.reset(); action.reset();
  }
  async function run(input: Action) {
    if (!state || locked.current) return;
    locked.current = true;
    save.reset();
    return action.mutateAsync(input);
  }
  async function saveDraft(next?: { materials?: EmployeeMaterial[]; guidance?: string }) {
    if (!state || locked.current) return;
    locked.current = true;
    action.reset();
    const input = { baseRevision: draft?.baseRevision ?? state.revision, materials, guidance, ...next };
    setDraft(input);
    await save.mutateAsync(input);
  }
  return { query, state, materials, guidance, update, saveDraft, run, recovery, busy: save.isPending || action.isPending, saving: save.isPending, pendingAction: action.isPending ? action.variables?.kind : undefined, error: save.error ?? action.error, dirty: Boolean(draft), applied: action.isSuccess && action.variables?.kind === "apply" };
}
