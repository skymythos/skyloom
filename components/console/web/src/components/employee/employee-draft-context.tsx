import { useClientDraftScope } from "../../lib/client-draft-scope";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";

export type EmployeeDraftPatch = { displayName?: string; description?: string; instructions?: string; capabilityRefs?: FusionManagedCapabilityRef[] };
export type EmployeeDraftBinding = {
  workspaceId: string;
  draftId?: string;
  read: () => EmployeeDraftPatch;
  apply: (patch: EmployeeDraftPatch) => boolean;
  applyGenerated?: (proposalId: string, patch: EmployeeDraftPatch) => boolean | "unchanged";
};
type Registration = { token: symbol; binding: EmployeeDraftBinding };
type DraftContext = { binding?: EmployeeDraftBinding; register: (binding: EmployeeDraftBinding) => () => void; refresh: () => void };
const Context = createContext<DraftContext | null>(null);

/** 当前页面拥有草稿；创建页可直接填入生成内容，离开后的回调不能修改新草稿。 */
export function EmployeeDraftBindingProvider({ children }: { children: ReactNode }) {
  const [registrations, setRegistrations] = useState<Registration[]>([]);
  const register = useCallback((binding: EmployeeDraftBinding) => {
    const token = Symbol("employee-draft");
    let active = true;
    setRegistrations(current => [...current, { token, binding: { ...binding, apply: (...args) => active && binding.apply(...args), ...(binding.applyGenerated ? { applyGenerated: (...args: Parameters<NonNullable<EmployeeDraftBinding["applyGenerated"]>>) => active && binding.applyGenerated!(...args) } : {}) } }]);
    return () => { active = false; setRegistrations(current => current.filter(item => item.token !== token)); };
  }, []);
  const binding = registrations.at(-1)?.binding;
  const refresh = useCallback(() => setRegistrations(current => [...current]), []);
  const value = useMemo(() => ({ binding, register, refresh }), [binding, register, refresh, registrations]);
  return <Context.Provider value={value}>{children}</Context.Provider>;
}

export function useEmployeeDraftBinding(workspaceId: string) {
  const binding = useContext(Context)?.binding;
  return binding?.workspaceId === workspaceId ? binding : undefined;
}

export function useRegisterEmployeeDraftBinding(binding?: EmployeeDraftBinding) {
  const context = useContext(Context);
  const register = context?.register;
  const refresh = context?.refresh;
  const snapshot = JSON.stringify(binding?.read());
  const workspaceId = binding?.workspaceId;
  const draftId = binding?.draftId;
  const scope = useClientDraftScope(workspaceId ?? "");
  const epoch = scope.getSnapshot();
  const latest = useRef(binding);
  latest.current = binding;
  useEffect(() => { refresh?.(); }, [refresh, snapshot]);
  useEffect(() => {
    if (!register || !workspaceId || !scope.isActive || scope.workspaceId !== workspaceId) return;
    const valid = scope.capture();
    return register({ workspaceId, draftId, read: () => valid() ? latest.current?.read() ?? {} : {}, apply: (...args) => valid() && (latest.current?.apply(...args) ?? false), ...(binding?.applyGenerated ? { applyGenerated: (...args: Parameters<NonNullable<EmployeeDraftBinding["applyGenerated"]>>) => valid() && (latest.current?.applyGenerated?.(...args) ?? false) } : {}) });
  }, [register, workspaceId, draftId, scope, epoch]);
}
