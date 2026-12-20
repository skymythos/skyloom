import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useLocation } from "react-router-dom";
import { createRequestId } from "../lib/request-id";

export type AuthoringPurpose = "responsibility" | "instructions" | "requirements";
export type AuthoringApplyResult = "applied" | "conflict" | "unavailable" | "too_long";
type AuthoringTrialContext = {
  inputs: Record<string, unknown>;
  output: string;
  status: string;
  feedback?: string;
};
export type AuthoringField = {
  label: string;
  purpose: AuthoringPurpose;
  value: string;
  maxLength?: number;
  maxCharacters?: number;
  container?: HTMLElement;
  returnFocus?: HTMLElement;
  trialContext?: AuthoringTrialContext;
  apply: (value: string) => AuthoringApplyResult;
};
export type AuthoringTask = AuthoringField & { id: string; origin: string };
type AuthoringContext = {
  task?: AuthoringTask;
  host?: Pick<AuthoringField, "container" | "returnFocus">;
  start: (field: AuthoringField) => void;
  dismiss: () => void;
  leave: () => void;
  release: (field: HTMLElement) => void;
};
const Context = createContext<AuthoringContext | null>(null);

/** 草稿只属于发起它的页面；离开后即使返回同一路径，也不能采用旧建议。 */
export function AssistantAuthoringProvider({ children }: { children: ReactNode }) {
  const location = useLocation();
  const origin = `${location.key}:${location.pathname}${location.search}`;
  const [saved, setSaved] = useState<AuthoringTask>();
  const [host, setHost] = useState<AuthoringContext["host"]>();
  const currentOrigin = useRef(origin);
  currentOrigin.current = origin;
  const activeId = useRef("");
  const activeField = useRef<HTMLElement | undefined>(undefined);
  useEffect(() => {
    activeId.current = "";
    setSaved(current => current?.origin === origin ? current : undefined);
    setHost(undefined);
  }, [origin]);
  const start = useCallback((field: AuthoringField) => {
    const id = createRequestId();
    activeId.current = id;
    activeField.current = field.returnFocus;
    setHost({ container: field.container, returnFocus: field.returnFocus });
    setSaved({ ...field, id, origin, apply: value => {
      if (activeId.current !== id || currentOrigin.current !== origin) return "unavailable";
      return field.apply(value);
    } });
  }, [origin]);
  const leave = useCallback(() => { activeId.current = ""; setSaved(undefined); }, []);
  const dismiss = useCallback(() => { leave(); setHost(undefined); }, [leave]);
  const release = useCallback((field: HTMLElement) => {
    if (activeField.current !== field) return;
    activeField.current = undefined;
    activeId.current = "";
    setHost(undefined);
    setSaved(current => current?.returnFocus === field ? undefined : current);
  }, []);
  const task = saved?.origin === origin ? saved : undefined;
  const value = useMemo(() => ({ task, host, start, dismiss, leave, release }), [task, host, start, dismiss, leave, release]);
  return <Context.Provider value={value}>{children}</Context.Provider>;
}

export function useAssistantAuthoring() {
  return useContext(Context);
}
