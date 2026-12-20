import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useLocation } from "react-router-dom";
import { useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { usePlatformResourceDrafts, type PlatformResourceController } from "./use-platform-resource-drafts";
import { createRequestId } from "../lib/request-id";
import type { ChatActionProposal } from "../lib/types";
import type {
  PlatformResourceDraft,
  PlatformResourceKind,
  PlatformResourceResult,
} from "../lib/platform-resource-draft";

type PageRegistrationInput = {
  instanceKey?: string;
  kind: PlatformResourceKind;
  scope: "workspace" | "public";
  hasLocalDraft: boolean;
  onEnterManual?: () => void;
  onReturnToAssistant?: () => void;
  enabled?: boolean;
};

type StoredRegistration = {
  token: string;
  routeKey: string;
  pathname: string;
  kind: PlatformResourceKind;
  scope: "workspace" | "public";
  hasLocalDraft: boolean;
};

export type ResourceCreationSessionValue = {
  active: boolean;
  sessionId: string;
  workspaceId: string;
  kind?: PlatformResourceKind;
  scope: "workspace" | "public";
  stage: "stage1" | "stage2";
  manualMode: boolean;
  hasLocalDraft: boolean;
  stageOneElement: HTMLElement | null;
  setStageOneElement: (element: HTMLElement | null) => void;
  conversationId: string;
  setConversationId: (id: string) => void;
  syncProposals: (proposals: ChatActionProposal[]) => void;
  controller: PlatformResourceController;
  primaryDraft?: PlatformResourceDraft;
  childDrafts: PlatformResourceDraft[];
  selectedDraftId: string;
  setSelectedDraftId: (draftId: string) => void;
  contextDraft?: PlatformResourceDraft;
  enterManualMode: () => void;
  returnToAssistantMode: () => void;
  notifyCreated: (result: PlatformResourceResult) => void;
  registerPage: (token: string, input: Omit<PageRegistrationInput, "enabled">) => void;
  unregisterPage: (token: string) => void;
  registerStageOneHost: () => () => void;
  hasStageOneHost: boolean;
};

const ResourceCreationSessionContext = createContext<ResourceCreationSessionValue | null>(null);

export function ResourceCreationSessionProvider({
  workspaceId,
  userId,
  children,
}: {
  workspaceId: string;
  userId: string;
  children: ReactNode;
}) {
  const location = useLocation();
  const queryClient = useQueryClient();
  const [registration, setRegistration] = useState<StoredRegistration>();
  const [sessionId, setSessionId] = useState(() => createRequestId());
  const [manualMode, setManualMode] = useState(false);
  const [stageOneElement, setStageOneElement] = useState<HTMLElement | null>(null);
  const [stageOneHostCount, setStageOneHostCount] = useState(0);
  const [conversationId, setConversationId] = useState("");
  const [proposals, setProposals] = useState<ChatActionProposal[]>([]);
  const [selectedDraftId, setSelectedDraftId] = useState("primary");
  const enterManualHandlers = useRef<Record<string, (() => void) | undefined>>({});
  const returnAssistantHandlers = useRef<Record<string, (() => void) | undefined>>({});

  useEffect(() => {
    setRegistration((current) => (current?.pathname === location.pathname ? current : undefined));
  }, [location.pathname]);

  const registerPage = useCallback((token: string, input: Omit<PageRegistrationInput, "enabled">) => {
    enterManualHandlers.current[token] = input.onEnterManual;
    returnAssistantHandlers.current[token] = input.onReturnToAssistant;
    const effectiveKey = input.instanceKey ?? `${workspaceId}:${location.pathname}`;
    setRegistration((current) => {
      const sameRouteAndKind = current && current.token === token && current.routeKey === effectiveKey && current.kind === input.kind;
      if (sameRouteAndKind && current.scope === input.scope && current.hasLocalDraft === input.hasLocalDraft && current.pathname === location.pathname) {
        return current;
      }
      if (!sameRouteAndKind) {
        setSessionId(createRequestId());
        setManualMode(false);
        setConversationId("");
        setProposals([]);
        setSelectedDraftId("primary");
      }
      return {
        token,
        routeKey: effectiveKey,
        pathname: location.pathname,
        kind: input.kind,
        scope: input.scope,
        hasLocalDraft: input.hasLocalDraft,
      };
    });
  }, [workspaceId, location.pathname]);

  const unregisterPage = useCallback((token: string) => {
    delete enterManualHandlers.current[token];
    delete returnAssistantHandlers.current[token];
    setRegistration((current) => (current?.token === token ? undefined : current));
  }, []);

  const activeRegistration = registration?.pathname === location.pathname ? registration : undefined;

  const controller = usePlatformResourceDrafts({
    userId,
    workspaceId,
    conversationId,
    enabled: Boolean(userId && conversationId),
    proposals,
    onCompleted: () => {
      if (conversationId) {
        void queryClient.invalidateQueries({ queryKey: ["chat", workspaceId, conversationId] });
      }
    },
  });

  const primaryDraft = useMemo(() => {
    if (!controller.drafts.length || !activeRegistration) return undefined;
    return controller.drafts.find((draft) => !draft.parentDraftId && draft.resourceKind === activeRegistration.kind)
      ?? controller.drafts.find((draft) => !draft.parentDraftId)
      ?? controller.drafts[0];
  }, [controller.drafts, activeRegistration]);

  const childDrafts = useMemo(() => {
    if (!activeRegistration || !controller.drafts.length) return [];
    return controller.drafts.filter((draft) => draft.draftId !== primaryDraft?.draftId);
  }, [activeRegistration, controller.drafts, primaryDraft?.draftId]);

  useEffect(() => {
    if (!activeRegistration || (selectedDraftId !== "primary" && !childDrafts.some((draft) => draft.draftId === selectedDraftId))) {
      setSelectedDraftId("primary");
    }
  }, [activeRegistration, selectedDraftId, childDrafts]);

  const contextDraft = useMemo(() => {
    if (selectedDraftId !== "primary") {
      const selected = childDrafts.find((draft) => draft.draftId === selectedDraftId);
      if (selected) return selected;
    }
    return primaryDraft;
  }, [selectedDraftId, childDrafts, primaryDraft]);

  const stage: "stage1" | "stage2" = useMemo(() => {
    if (!activeRegistration) return "stage2";
    if (manualMode || activeRegistration.hasLocalDraft || controller.drafts.length > 0) return "stage2";
    return "stage1";
  }, [activeRegistration, manualMode, controller.drafts.length]);

  const enterManualMode = useCallback(() => {
    if (!activeRegistration) return;
    setManualMode(true);
    enterManualHandlers.current[activeRegistration.token]?.();
  }, [activeRegistration]);

  const returnToAssistantMode = useCallback(() => {
    if (!activeRegistration) return;
    setManualMode(false);
    returnAssistantHandlers.current[activeRegistration.token]?.();
  }, [activeRegistration]);

  const registerStageOneHost = useCallback(() => {
    setStageOneHostCount((count) => count + 1);
    return () => setStageOneHostCount((count) => Math.max(0, count - 1));
  }, []);

  const syncProposals = useCallback((nextProposals: ChatActionProposal[]) => {
    setProposals((current) => {
      if (current.length === nextProposals.length && current.every((item, idx) => item.id === nextProposals[idx]?.id && item.revision === nextProposals[idx]?.revision && item.status === nextProposals[idx]?.status)) {
        return current;
      }
      return nextProposals;
    });
  }, []);

  const notifyCreated = useCallback((result: PlatformResourceResult) => {
    const target = controller.drafts.find((draft) => draft.resourceKind === result.resourceKind && (!draft.parentDraftId || draft.draftId === selectedDraftId))
      ?? primaryDraft;
    if (!target || target.status === "complete") return;
    controller.created(target.draftId, result);
  }, [controller, primaryDraft, selectedDraftId]);

  const hasStageOneHost = stageOneHostCount > 0;

  const value = useMemo<ResourceCreationSessionValue>(() => ({
    active: Boolean(activeRegistration),
    sessionId,
    workspaceId,
    kind: activeRegistration?.kind,
    scope: activeRegistration?.scope ?? "workspace",
    stage,
    manualMode,
    hasLocalDraft: activeRegistration?.hasLocalDraft ?? false,
    stageOneElement,
    setStageOneElement,
    conversationId,
    setConversationId,
    syncProposals,
    controller,
    primaryDraft,
    childDrafts,
    selectedDraftId,
    setSelectedDraftId,
    contextDraft,
    enterManualMode,
    returnToAssistantMode,
    notifyCreated,
    registerPage,
    unregisterPage,
    registerStageOneHost,
    hasStageOneHost,
  }), [
    activeRegistration,
    sessionId,
    workspaceId,
    stage,
    manualMode,
    stageOneElement,
    conversationId,
    syncProposals,
    controller,
    primaryDraft,
    childDrafts,
    selectedDraftId,
    contextDraft,
    enterManualMode,
    returnToAssistantMode,
    notifyCreated,
    registerPage,
    unregisterPage,
    registerStageOneHost,
    hasStageOneHost,
  ]);

  return (
    <ResourceCreationSessionContext.Provider value={value}>
      {children}
    </ResourceCreationSessionContext.Provider>
  );
}

export function useResourceCreationSession(): ResourceCreationSessionValue | null {
  return useContext(ResourceCreationSessionContext);
}

export function useRegisterResourceCreationStageOneHost() {
  const register = useContext(ResourceCreationSessionContext)?.registerStageOneHost;
  useEffect(() => register?.(), [register]);
}

export function useHasResourceCreationStageOneHost() {
  return useContext(ResourceCreationSessionContext)?.hasStageOneHost ?? false;
}

export function useRegisterResourceCreationPage(input: PageRegistrationInput | undefined): ResourceCreationSessionValue | null {
  const session = useResourceCreationSession();
  const tokenRef = useRef<string>("");
  if (!tokenRef.current) tokenRef.current = createRequestId();
  const enabled = Boolean(session && input && input.enabled !== false);
  const onEnterManualRef = useRef(input?.onEnterManual);
  onEnterManualRef.current = input?.onEnterManual;
  const onReturnToAssistantRef = useRef(input?.onReturnToAssistant);
  onReturnToAssistantRef.current = input?.onReturnToAssistant;

  useLayoutEffect(() => {
    if (!session || !input) return;
    if (!enabled) {
      session.unregisterPage(tokenRef.current);
      return;
    }
    session.registerPage(tokenRef.current, {
      instanceKey: input.instanceKey,
      kind: input.kind,
      scope: input.scope,
      hasLocalDraft: input.hasLocalDraft,
      onEnterManual: () => onEnterManualRef.current?.(),
      onReturnToAssistant: () => onReturnToAssistantRef.current?.(),
    });
  }, [enabled, session?.registerPage, session?.unregisterPage, input?.instanceKey, input?.kind, input?.scope, input?.hasLocalDraft]);

  useEffect(() => () => {
    session?.unregisterPage(tokenRef.current);
  }, [session?.unregisterPage]);

  return session;
}
