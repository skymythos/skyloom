import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useClientDraftScope } from "../lib/client-draft-scope";
import type { TaskCreationKind } from "../lib/task-creation-assistant";
import type { AssistantCreationStageOneConfig } from "../pages/workspace-chat-page";

type TaskCreationStageOne = {
  element: HTMLElement | null;
  config: AssistantCreationStageOneConfig;
};

type TaskCreationSnapshot = { revision: number; scope: "workspace_private" | "public"; source: string; status: string; inventory: unknown; configurationInventory?: unknown; receipts: unknown; pending?: unknown; conversationId?: string; request?: { id: string; text: string } };
export type TaskCreationBinding = {
  id: string; kind: TaskCreationKind; workspaceId: string;
  read: () => TaskCreationSnapshot;
  receive: (source: string, revision: number, turnId: string) => void;
  consume: (id: string) => void;
  conversation: (id: string) => void;
  finish: () => void;
  stageOne?: () => TaskCreationStageOne | undefined;
};
type Registration = { token: symbol; binding: TaskCreationBinding };
type ContextValue = { binding?: TaskCreationBinding; register: (binding: TaskCreationBinding) => () => void; refresh: () => void; stageOneHostCount: number; registerStageOneHost: () => () => void };
const Context = createContext<ContextValue | null>(null);

export function TaskCreationProvider({ children }: { children: ReactNode }) {
  const [registration, setRegistration] = useState<Registration>();
  const [stageOneHostCount, setStageOneHostCount] = useState(0);
  const register = useCallback((binding: TaskCreationBinding) => {
    const token = Symbol("task-creation");
    let active = true;
    setRegistration({ token, binding: { ...binding, receive: (...args) => { if (active) binding.receive(...args); }, consume: id => { if (active) binding.consume(id); }, conversation: id => { if (active) binding.conversation(id); }, finish: () => { if (active) binding.finish(); } } });
    return () => { active = false; setRegistration(current => current?.token === token ? undefined : current); };
  }, []);
  const refresh = useCallback(() => setRegistration(current => current && ({ ...current })), []);
  const registerStageOneHost = useCallback(() => {
    setStageOneHostCount(count => count + 1);
    return () => setStageOneHostCount(count => Math.max(0, count - 1));
  }, []);
  const value = useMemo(() => ({ binding: registration?.binding, register, refresh, stageOneHostCount, registerStageOneHost }), [registration, register, refresh, stageOneHostCount, registerStageOneHost]);
  return <Context.Provider value={value}>{children}</Context.Provider>;
}

export function useTaskCreationBinding(workspaceId: string) {
  const binding = useContext(Context)?.binding;
  return binding?.workspaceId === workspaceId ? binding : undefined;
}

export function useRegisterTaskCreationStageOneHost() {
  const register = useContext(Context)?.registerStageOneHost;
  useEffect(() => register?.(), [register]);
}

export function useHasTaskCreationStageOneHost() {
  return (useContext(Context)?.stageOneHostCount ?? 0) > 0;
}

/** 回调绑定草稿及登录生命周期，离页、撤权和旧轮次不会回填另一份草稿。 */
export function useRegisterTaskCreationBinding(binding: TaskCreationBinding) {
  const context = useContext(Context);
  const register = context?.register;
  const refresh = context?.refresh;
  const latest = useRef(binding); latest.current = binding;
  const snapshot = JSON.stringify(binding.read());
  const stageOne = binding.stageOne?.();
  const stageOneKey = `${Boolean(stageOne)}:${Boolean(stageOne?.element)}`;
  const scope = useClientDraftScope(binding.workspaceId);
  const epoch = scope.getSnapshot();
  useEffect(() => { refresh?.(); }, [refresh, snapshot, stageOneKey]);
  useEffect(() => {
    if (!register || !scope.isActive) return;
    const valid = scope.capture();
    return register({ ...binding, read: () => latest.current.read(), receive: (...args) => { if (valid()) latest.current.receive(...args); }, consume: id => { if (valid()) latest.current.consume(id); }, conversation: id => { if (valid()) latest.current.conversation(id); }, finish: () => { if (valid()) latest.current.finish(); }, stageOne: () => latest.current.stageOne?.() });
  }, [register, binding.id, binding.workspaceId, scope, epoch]);
}
