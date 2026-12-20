import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useLocation } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { canManageWorkspaceResource } from "../lib/access";
import { useCurrentIdentity } from "../lib/auth-api";
import { createRequestId } from "../lib/request-id";
import type { CreationResult } from "../lib/marketplace-creation-api";
import { type MarketplaceCreationInput } from "../lib/marketplace-creation-source";
import { LocalizedError } from "../lib/i18n-errors";
import type { SkillDraftView } from "../lib/types";

let loadedNormalizer: typeof import("../lib/marketplace-candidate-normalize")["normalizeCreationCandidateSource"] | undefined;
let normalizerPromise: Promise<typeof import("../lib/marketplace-candidate-normalize")["normalizeCreationCandidateSource"]> | undefined;
function loadNormalizer() {
  if (loadedNormalizer) return Promise.resolve(loadedNormalizer);
  return (normalizerPromise ??= import("../lib/marketplace-candidate-normalize").then((m) => {
    loadedNormalizer = m.normalizeCreationCandidateSource;
    return loadedNormalizer;
  }));
}
export type MarketplaceCreationTask = MarketplaceCreationInput & { id: string; requestKey: string; origin: string; source: string; revision: number; editing: boolean; receivedTurns: string[]; conversationId?: string; candidate?: string; busy: boolean; error?: unknown; retained?: SkillDraftView; result?: CreationResult };
type CreationContext = {
  task?: MarketplaceCreationTask; openRequest: number; closeRequest: number; assistantOpen: boolean;
  start: (input: MarketplaceCreationInput) => void; hideEditor: () => void; reopen: () => void; closeAssistant: () => void; setAssistantOpen: (open: boolean) => void; leave: () => void;
  update: (source: string) => void; setScope: (scope: "workspace" | "public") => void; receive: (id: string, source: string, revision: number, turnId: string) => void;
  adopt: () => void; keep: () => void; create: () => Promise<void>; conversation: (id: string, value: string) => void;
};
const Context = createContext<CreationContext | null>(null);
/** 草稿与创建回执归当前用户、工作区和来源页面；关闭助手只收起视图。 */
export function MarketplaceCreationProvider({ userId, workspaceId, children }: { userId: string; workspaceId: string; children: ReactNode }) {
  const location = useLocation();
  const origin = `${userId}:${workspaceId}:${location.key}:${location.pathname}${location.search}`;
  const [saved, setSaved] = useState<MarketplaceCreationTask>();
  const [openRequest, setOpenRequest] = useState(0);
  const [closeRequest, setCloseRequest] = useState(0);
  const [assistantOpen, setAssistantOpen] = useState(false);
  const ref = useRef(saved); ref.current = saved;
  const activeOrigin = useRef(origin); activeOrigin.current = origin;
  const creating = useRef(false);
  const client = useQueryClient();
  // Shell 或来源目录负责身份读取；这里只订阅同一可信缓存，避免挂载时额外刷新身份并重置菜单。
  const identity = useCurrentIdentity({ enabled: false });
  useEffect(() => { setSaved(current => current?.origin === origin ? current : undefined); setAssistantOpen(false); }, [origin]);
  const patch = useCallback((id: string, update: (task: MarketplaceCreationTask) => MarketplaceCreationTask) => {
    setSaved(current => current?.id === id && current.origin === activeOrigin.current ? update(current) : current);
  }, []);
  const start = useCallback((input: MarketplaceCreationInput) => {
    if (creating.current || input.workspaceId !== workspaceId || !canManageWorkspaceResource(identity.data, workspaceId)) return;
    if (input.kind === "worknode" || input.kind === "flow") void loadNormalizer();
    setSaved(current => current?.origin === origin && current.kind === input.kind && current.scope === input.scope && !current.result ? { ...current, editing: true } : { ...input, id: createRequestId(), requestKey: createRequestId(), origin, source: "", revision: 0, editing: true, receivedTurns: [], busy: false });
    setOpenRequest(value => value + 1);
  }, [identity.data, origin, workspaceId]);
  const reopen = useCallback(() => { setSaved(current => current ? { ...current, editing: true } : current); setAssistantOpen(true); setOpenRequest(value => value + 1); }, []);
  const closeAssistant = useCallback(() => { setAssistantOpen(false); setCloseRequest(value => value + 1); }, []);
  const hideEditor = useCallback(() => { setAssistantOpen(false); setSaved(current => current?.busy ? current : current ? { ...current, editing: false } : current); }, []);
  const leave = useCallback(() => { if (!creating.current) { setAssistantOpen(false); setSaved(undefined); } }, []);
  const update = useCallback((source: string) => { const id = ref.current?.id; if (id) patch(id, task => task.busy || task.result ? task : { ...task, source, revision: task.revision + 1, requestKey: createRequestId(), error: undefined }); }, [patch]);
  const setScope = useCallback((scope: "workspace" | "public") => { const id = ref.current?.id; if (id) patch(id, task => task.busy || task.retained || task.result ? task : { ...task, scope, requestKey: createRequestId(), error: undefined }); }, [patch]);
  const applyNormalized = useCallback((id: string, normalized: string, revision: number, turnId: string) => patch(id, task => {
    if (task.receivedTurns.includes(turnId)) return task;
    const received = { ...task, receivedTurns: [...task.receivedTurns, turnId] };
    if (task.busy || task.result || task.source === normalized) return received;
    return task.revision === revision ? { ...received, source: normalized, revision: task.revision + 1, requestKey: createRequestId(), candidate: undefined } : { ...received, candidate: normalized };
  }), [patch]);
  const receive = useCallback((id: string, source: string, revision: number, turnId: string) => {
    const task = ref.current;
    if (!task || task.id !== id || task.receivedTurns.includes(turnId)) return;
    if (task.kind !== "worknode" && task.kind !== "flow") {
      applyNormalized(id, source, revision, turnId);
      return;
    }
    if (loadedNormalizer) {
      applyNormalized(id, loadedNormalizer(task.kind, source), revision, turnId);
      return;
    }
    const kind = task.kind;
    void loadNormalizer().then((normalize) => {
      applyNormalized(id, normalize(kind, source), revision, turnId);
    });
  }, [applyNormalized]);
  const adopt = useCallback(() => { const id = ref.current?.id; if (id) patch(id, task => task.candidate && !task.busy && !task.result ? { ...task, source: task.candidate, candidate: undefined, revision: task.revision + 1, requestKey: createRequestId(), error: undefined } : task); }, [patch]);
  const keep = useCallback(() => { const id = ref.current?.id; if (id) patch(id, task => ({ ...task, candidate: undefined })); }, [patch]);
  const conversation = useCallback((id: string, value: string) => patch(id, task => task.conversationId === value ? task : { ...task, conversationId: value }), [patch]);
  const create = useCallback(async () => {
    const task = ref.current;
    if (!task || task.origin !== activeOrigin.current || task.busy || task.result || creating.current) return;
    if (!canManageWorkspaceResource(identity.data, workspaceId) || identity.data?.userId !== userId) { patch(task.id, value => ({ ...value, error: new LocalizedError("marketCreate.noPermission") })); return; }
    creating.current = true; patch(task.id, value => ({ ...value, busy: true, error: undefined }));
    try {
      const { createFromAssistant } = await import("../lib/marketplace-creation-api");
      const result = await createFromAssistant({ ...task, id: task.requestKey }, identity.data.displayName || identity.data.email || userId, task.retained, retained => patch(task.id, value => ({ ...value, retained })));
      patch(task.id, value => ({ ...value, result, busy: false }));
      await Promise.all(["marketplace-assets", "marketplace-asset", "skill-drafts", "capabilities", "skybot-capabilities"].map(key => client.invalidateQueries({ queryKey: [key] })));
    } catch (error) { patch(task.id, value => ({ ...value, busy: false, error })); }
    finally { creating.current = false; }
  }, [client, identity.data, patch, userId, workspaceId]);
  const task = saved?.origin === origin ? saved : undefined;
  const value = useMemo(() => ({ task, openRequest, closeRequest, assistantOpen, start, hideEditor, reopen, closeAssistant, setAssistantOpen, leave, update, setScope, receive, adopt, keep, create, conversation }), [task, openRequest, closeRequest, assistantOpen, start, hideEditor, reopen, closeAssistant, leave, update, setScope, receive, adopt, keep, create, conversation]);
  return <Context.Provider value={value}>{children}</Context.Provider>;
}
export function useMarketplaceCreation() { return useContext(Context); }
