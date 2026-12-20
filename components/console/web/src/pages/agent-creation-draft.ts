import { splitToolPolicies, withToolPolicies } from "../lib/employee/mcp-policies";
import type { EmployeeConfiguration } from "../store/colleague-store";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useState, useSyncExternalStore } from "react";
import { randomEmployeeAvatar, type EmployeeAvatarPreset } from "../components/employee/employee-avatar";
import { type ClientDraftScope, useClientDraftScope } from "../lib/client-draft-scope";
import { createRequestId } from "../lib/request-id";
import type { BuiltinAgentRoleID } from "../lib/agent-roles";
import type { MarketplaceVisibility, ModelRef } from "../lib/types";
import type { FusionManagedCapabilityRef, FusionManagedRole } from "./fusion-managed-role";

export type AgentForm = { avatarPreset: EmployeeAvatarPreset; name: string; summary: string; instructions: string; scope: MarketplaceVisibility; model?: ModelRef; capabilities: FusionManagedCapabilityRef[]; roles: BuiltinAgentRoleID[] };

export function employeeConfiguration(form: AgentForm, model?: ModelRef): EmployeeConfiguration {
  return {
    responsibility: form.summary.trim(),
    instructions: form.instructions.trim(),
    ...splitToolPolicies(form.capabilities),
    ...(model ? { defaultModel: model } : {}),
    roles: form.roles,
  };
}

type DraftState = { requestId: string; form: AgentForm; pending: boolean };
type DraftStore = { state: DraftState; live: boolean; appliedProposals: Set<string>; listeners: Set<() => void>; release?: () => void };
const stores = new WeakMap<ClientDraftScope, WeakMap<QueryClient, DraftStore>>();
function newStore(role?: FusionManagedRole): DraftStore {
  return { live: true, appliedProposals: new Set(), listeners: new Set(), state: { requestId: createRequestId(), pending: false, form: { avatarPreset: role?.avatarPreset ?? randomEmployeeAvatar(), name: role?.displayName ?? "", summary: role?.description ?? "", instructions: role?.instructions ?? "", scope: "workspace", model: role?.defaultModel, capabilities: withToolPolicies(role?.capabilityRefs ?? [], role?.mcpToolPolicies), roles: role?.roles ?? [] } } };
}
function notify(store: DraftStore) { store.listeners.forEach(listener => listener()); }
function discard(scope: ClientDraftScope, client: QueryClient, store: DraftStore) {
  store.live = false;
  store.release?.();
  if (stores.get(scope)?.get(client) === store) stores.get(scope)?.delete(client);
  store.state = { ...store.state, pending: false, form: { ...store.state.form, name: "", summary: "", instructions: "", capabilities: [], roles: [], model: undefined } };
  notify(store);
}
function storeFor(scope: ClientDraftScope, client: QueryClient, role?: FusionManagedRole) {
  let partition = stores.get(scope);
  if (!partition) { partition = new WeakMap(); stores.set(scope, partition); }
  let store = partition.get(client);
  if (!store) {
    store = newStore(role);
    const current = store;
    store.release = scope.onClear(() => discard(scope, client, current));
    partition.set(client, store);
  }
  return store;
}

/** 页面草稿随同 owner/workspace 的访问作用域保留；字段与幂等身份同时清理。 */
export function useAgentCreationDraft(workspaceId: string, initialRole: FusionManagedRole | undefined, persistent: boolean) {
  const scope = useClientDraftScope(workspaceId);
  const client = useQueryClient();
  const [local] = useState(() => newStore(initialRole));
  const store = persistent && scope.isActive && scope.workspaceId === workspaceId ? storeFor(scope, client, initialRole) : local;
  const valid = scope.capture();
  const isCurrent = () => valid() && scope.workspaceId === workspaceId && store.live;
  const state = useSyncExternalStore(listener => { store.listeners.add(listener); return () => { store.listeners.delete(listener); }; }, () => store.state);
  function updateForm(update: (form: AgentForm) => AgentForm) {
    if (!isCurrent() || store.state.pending) return false;
    store.state = { ...store.state, form: update(store.state.form) };
    notify(store);
    return true;
  }
  function updateGenerated(proposalId: string, update: (form: AgentForm) => AgentForm) {
    if (!isCurrent()) return false;
    if (store.appliedProposals.has(proposalId)) return "unchanged" as const;
    if (!updateForm(update)) return false;
    store.appliedProposals.add(proposalId);
    return true;
  }
  function beginSubmit() {
    if (!isCurrent() || store.state.pending) return false;
    store.state = { ...store.state, pending: true }; notify(store);
    return true;
  }
  function endSubmit() {
    if (!isCurrent()) return;
    store.state = { ...store.state, pending: false }; notify(store);
  }
  return { ...state, isCurrent, updateForm, updateGenerated, beginSubmit, endSubmit, clear: () => { if (isCurrent()) discard(scope, client, store); } };
}
