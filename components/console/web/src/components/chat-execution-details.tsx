import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Check, ChevronRight, CircleAlert, FileDiff, LoaderCircle, Maximize2, Minimize2, Search, Wrench, X } from "lucide-react";
import { cn } from "../lib/utils";
import { ResizableSplitPane } from "./resizable-split-pane";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";

type ExecutionStatus = "running" | "queued" | "succeeded" | "failed" | "canceled";
type DetailSelection = { sourceKey: string; turnId: string; category: string };
type DetailContext = {
  selection: DetailSelection | null;
  host: HTMLDivElement | null;
  expanded: boolean;
  open: (selection: Omit<DetailSelection, "category"> & { category?: string }) => void;
  close: () => void;
  dismissSource: (sourceKey: string) => void;
  setCategory: (category: string) => void;
  toggleExpanded: () => void;
  setBlocked: (blocked: boolean) => void;
};
const ExecutionContext = createContext<DetailContext | null>(null);
export const useChatExecutionDetails = () => useContext(ExecutionContext);

/** 详情与聊天共用稳定分栏宿主；隐藏面板不卸载聊天、输入器或 Thread。 */
export function ChatExecutionWorkspace({ scopeKey, suppressed = false, children }: { scopeKey: string; suppressed?: boolean; children: ReactNode }) {
  const { t } = useI18n();
  const [state, setState] = useState<{ scopeKey: string; selection: DetailSelection | null }>({ scopeKey, selection: null });
  const [host, setHost] = useState<HTMLDivElement | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [blocked, setBlocked] = useState(false);
  const returnTo = useRef<HTMLElement | null>(null);
  const selection = state.scopeKey === scopeKey ? state.selection : null;
  const selectionRef = useRef(selection);
  selectionRef.current = selection;
  useEffect(() => {
    if (!suppressed) return;
    setState(current => current.selection ? { ...current, selection: null } : current);
    setExpanded(false);
  }, [suppressed]);
  const open = useCallback((value: Omit<DetailSelection, "category"> & { category?: string }) => {
    if (suppressed) return;
    returnTo.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setState({ scopeKey, selection: { ...value, category: value.category ?? "all" } });
    setExpanded(false);
  }, [scopeKey, suppressed]);
  const close = useCallback(() => {
    const previous = selectionRef.current;
    setState(current => ({ ...current, selection: null }));
    setExpanded(false);
    requestAnimationFrame(() => {
      const target = returnTo.current?.isConnected ? returnTo.current : [...document.querySelectorAll<HTMLElement>("[data-execution-source]")].find(element => element.dataset.executionSource === previous?.sourceKey && element.dataset.executionTurn === previous?.turnId);
      target?.focus({ preventScroll: true });
    });
  }, []);
  const dismissSource = useCallback((sourceKey: string) => setState(current => current.selection?.sourceKey === sourceKey ? { ...current, selection: null } : current), []);
  const setCategory = useCallback((category: string) => setState(current => current.selection ? { ...current, selection: { ...current.selection, category } } : current), []);
  const toggleExpanded = useCallback(() => setExpanded(value => !value), []);
  const context = useMemo(() => ({ selection, host, expanded, open, close, dismissSource, setCategory, toggleExpanded, setBlocked }), [selection, host, expanded, open, close, dismissSource, setCategory, toggleExpanded]);
  const visible = Boolean(selection) && !blocked && !suppressed;
  return <ExecutionContext.Provider value={context}><div data-slot="chat-execution-workspace" className="size-full min-h-0 min-w-0 overflow-hidden">
    <ResizableSplitPane presentation={!visible ? "primary" : expanded ? "secondary" : "split"} storageKey="fusion-chat-execution-detail-width" defaultLeftPercent={58} minLeftPixels={360} minRightPixels={360} layout="stacked" label={t("chat.execution.resize")} left={children} right={<div ref={setHost} data-slot="chat-execution-detail-host" className="flex h-full min-h-0 min-w-0 flex-col" />} />
  </div></ExecutionContext.Provider>;
}

/** 调用方资源切换或卸载时清理该来源的选择，不能泄漏上一个会话的内容。 */
export function useChatExecutionSource(sourceKey: string) {
  const context = useChatExecutionDetails();
  const dismiss = context?.dismissSource;
  useEffect(() => () => dismiss?.(sourceKey), [dismiss, sourceKey]);
  return context;
}

export function ExecutionDetailSummary({ sourceKey, turnId, toolCount, failedToolCount = 0, changeCount = 0, status, awaitingApproval = false, divided = true, onOpen }: {
  sourceKey: string; turnId: string; toolCount: number; failedToolCount?: number; changeCount?: number; status?: ExecutionStatus; awaitingApproval?: boolean; divided?: boolean; onOpen?: () => void;
}) {
  const { t } = useI18n();
  const context = useChatExecutionDetails();
  if (!context && !onOpen) return null;
  return <div data-slot="execution-detail-summary" className={cn("flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground", divided ? "mt-3 border-t border-border/60 pt-2" : "mt-0.5")}>
    <ExecutionStatusLabel status={status} awaitingApproval={awaitingApproval} />
    {toolCount > 0 && <span className="inline-flex items-center gap-1"><Wrench className="size-3" aria-hidden="true" />{t("chat.execution.toolCount", { count: toolCount })}</span>}
    {failedToolCount > 0 && <span className="inline-flex items-center gap-1 text-destructive"><CircleAlert className="size-3" aria-hidden="true" />{t("chat.execution.failedToolCount", { count: failedToolCount })}</span>}
    {changeCount > 0 && <span className="inline-flex items-center gap-1"><FileDiff className="size-3" aria-hidden="true" />{t("chat.execution.fileCount", { count: changeCount })}</span>}
    <Button data-execution-source={sourceKey} data-execution-turn={turnId} type="button" variant="ghost" size="xs" className="ml-auto min-h-7 gap-1 px-1 text-xs text-info" aria-expanded={context?.selection?.sourceKey === sourceKey && context.selection.turnId === turnId} onClick={() => { context?.open({ sourceKey, turnId }); onOpen?.(); }}>{t("chat.execution.open")}<ChevronRight className="size-3" aria-hidden="true" /></Button>
  </div>;
}

export type ExecutionDetailCategory = { id: string; label: string; count?: number };
export function ChatExecutionDetailPanel({ sourceKey, turnId, title, description, status, awaitingApproval = false, categories, onLocate, children }: {
  sourceKey: string; turnId: string; title: string; description?: string; status?: ExecutionStatus; awaitingApproval?: boolean; categories: ExecutionDetailCategory[];
  onLocate?: () => void; children: (category: string, query: string) => ReactNode;
}) {
  const context = useChatExecutionDetails();
  if (!context?.host || context.selection?.sourceKey !== sourceKey || context.selection.turnId !== turnId) return null;
  return createPortal(<ExecutionPanel key={`${sourceKey}:${turnId}`} context={context} title={title} description={description} status={status} awaitingApproval={awaitingApproval} categories={categories} onLocate={onLocate}>{children}</ExecutionPanel>, context.host);
}

function ExecutionPanel({ context, title, description, status, awaitingApproval = false, categories, onLocate, children }: {
  context: DetailContext; title: string; description?: string; status?: ExecutionStatus; awaitingApproval?: boolean; categories: ExecutionDetailCategory[];
  onLocate?: () => void; children: (category: string, query: string) => ReactNode;
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const panel = useRef<HTMLElement>(null);
  const category = categories.some(item => item.id === context.selection?.category) ? context.selection!.category : "all";
  useEffect(() => { panel.current?.focus({ preventScroll: true }); }, []);
  useEffect(() => {
    const onEscape = (event: KeyboardEvent) => {
      // 内层浮层先消费 Escape；本面板是非模态辅助区，不接管聊天中的键盘。
      if (event.key !== "Escape" || event.defaultPrevented || !panel.current?.contains(document.activeElement)) return;
      event.preventDefault(); context.close();
    };
    document.addEventListener("keydown", onEscape);
    return () => document.removeEventListener("keydown", onEscape);
  }, [context.close]);
  const locate = () => { context.close(); requestAnimationFrame(() => onLocate?.()); };
  return <aside ref={panel} tabIndex={-1} aria-label={t("chat.execution.title")} data-slot="chat-execution-detail" className="flex h-full min-h-0 min-w-0 flex-col bg-surface-raised outline-none">
    <header className="flex h-13 shrink-0 items-center gap-1 border-b border-border px-3">
      <h2 className="min-w-0 flex-1 truncate text-sm font-semibold">{t("chat.execution.title")}</h2>
      {onLocate && <Button variant="ghost" size="xs" onClick={locate}>{t("chat.execution.locate")}</Button>}
      <Button type="button" variant="ghost" size="icon" aria-label={t(context.expanded ? "chat.execution.restore" : "chat.execution.expand")} onClick={context.toggleExpanded}>{context.expanded ? <Minimize2 className="size-4" /> : <Maximize2 className="size-4" />}</Button>
      <Button type="button" variant="ghost" size="icon" aria-label={t("chat.execution.close")} onClick={context.close}><X className="size-4" /></Button>
    </header>
    <div className="shrink-0 px-4 py-3"><p className="truncate text-sm font-semibold" title={title}>{title}</p><div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-muted-foreground"><ExecutionStatusLabel status={status} awaitingApproval={awaitingApproval} />{description && <span>{description}</span>}</div></div>
    <Tabs value={category} onValueChange={context.setCategory} className="flex min-h-0 flex-1 flex-col">
      <div className="shrink-0 overflow-x-auto border-b border-border px-3"><TabsList variant="underline" className="gap-3 border-0" aria-label={t("chat.execution.categories")}>{categories.map(item => <TabsTrigger key={item.id} variant="underline" value={item.id} className="gap-1">{item.label}{item.count !== undefined && <span className="text-2xs font-normal text-muted-foreground">{item.count}</span>}</TabsTrigger>)}</TabsList></div>
      <div className="shrink-0 px-4 py-3"><div className="flex items-center gap-2 rounded-lg border border-border px-2"><Search className="size-3.5 shrink-0 text-muted-foreground" /><Input value={query} onChange={event => setQuery(event.target.value)} aria-label={t("chat.execution.searchLabel")} placeholder={t("chat.execution.search")} className="h-8 min-h-8 border-0 px-0 text-xs shadow-none" />{query && <Button variant="ghost" size="icon" aria-label={t("chat.execution.clearSearch")} onClick={() => setQuery("")}><X className="size-3" /></Button>}</div></div>
      <TabsContent value={category} className="mt-0 min-h-0 flex-1 overflow-auto overscroll-contain px-4 pb-5" tabIndex={0}><div className={cn("min-w-0", context.expanded && "mx-auto max-w-4xl")}>{children(category, query.trim())}</div></TabsContent>
    </Tabs>
    <p className="shrink-0 border-t border-border px-4 py-2 text-2xs text-muted-foreground">{t("chat.execution.loadedScope")}</p>
  </aside>;
}

function ExecutionStatusLabel({ status, awaitingApproval = false }: { status?: ExecutionStatus; awaitingApproval?: boolean }) {
  const { t } = useI18n();
  if (awaitingApproval) {
    return <span className="inline-flex items-center gap-1 text-xs font-medium text-warning"><CircleAlert className="size-3" aria-hidden="true" />{t("chat.execution.status.awaitingApproval")}</span>;
  }
  if (!status) return null;
  const active = status === "running" || status === "queued";
  const Icon = active ? LoaderCircle : status === "failed" ? CircleAlert : Check;
  return <span className={cn("inline-flex items-center gap-1 text-xs", status === "failed" ? "text-destructive" : "text-muted-foreground")}><Icon className={cn("size-3", active && "motion-safe:animate-spin")} aria-hidden="true" />{t(`chat.execution.status.${status}`)}</span>;
}
