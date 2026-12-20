import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { EmployeeDraftBindingProvider } from "./employee/employee-draft-context";

export type AgentDesignChangeEvent = {
  status: "applied" | "confirmation_required" | "conflict";
  assetKind: "flow" | "worknode";
  assetName: string;
  baseRevision?: number;
  revision?: number;
  risk?: "low" | "high";
  auditSummary?: string;
  operations?: unknown[];
};

export type AgentDesignBinding = {
  assetKind: "flow" | "worknode";
  assetName: string;
  baseRevision: number;
  onApplied?: (event: AgentDesignChangeEvent) => void | Promise<void>;
  onPending?: (event: AgentDesignChangeEvent) => void;
};

type RegisteredBinding = { token: symbol; binding: AgentDesignBinding };
type AgentPageContextValue = {
  binding?: AgentDesignBinding;
  register: (binding: AgentDesignBinding) => () => void;
};

const AgentPageContext = createContext<AgentPageContextValue | null>(null);

export function AgentPageContextProvider({ children }: { children: ReactNode }) {
  const [registered, setRegistered] = useState<RegisteredBinding>();
  const register = useCallback((binding: AgentDesignBinding) => {
    const token = Symbol("agent-design-binding");
    setRegistered({ token, binding });
    return () => setRegistered((current) => current?.token === token ? undefined : current);
  }, []);
  const value = useMemo(() => ({ binding: registered?.binding, register }), [register, registered]);
  return <AgentPageContext.Provider value={value}><EmployeeDraftBindingProvider>{children}</EmployeeDraftBindingProvider></AgentPageContext.Provider>;
}

export function useAgentDesignBinding() {
  return useContext(AgentPageContext)?.binding;
}

export function useRegisterAgentDesignBinding(binding?: AgentDesignBinding) {
  const context = useContext(AgentPageContext);
  const register = context?.register;
  const latest = useRef(binding);
  latest.current = binding;
  const assetKind = binding?.assetKind;
  const assetName = binding?.assetName;
  const baseRevision = binding?.baseRevision;

  useEffect(() => {
    if (!register || !assetKind || !assetName || baseRevision === undefined) return undefined;
    return register({
      assetKind,
      assetName,
      baseRevision,
      onApplied: (event) => latest.current?.onApplied?.(event),
      onPending: (event) => latest.current?.onPending?.(event),
    });
  }, [assetKind, assetName, baseRevision, register]);
}
