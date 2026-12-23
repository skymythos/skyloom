import { useI18n } from "./use-i18n";
import { useCallback, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ArrowDown, ChevronDown, ChevronUp, Search, X } from "lucide-react";
import type { ChatConversationMessage } from "../lib/types";
import { parseChatFileMessage } from "./chat-file-message";
import { Input } from "./ui/input";
import { Button } from "./ui/button";
import { ContentMinimap } from "./ui/content-minimap";
import { useInteractionInactive } from "./ui/interaction-boundary";
import { ChatHistoryViewportContext, type ChatHistoryNavigation } from "./chat-history-window";
import { ChatHistoryControls, type ChatHistoryControlsState } from "./chat-history-controls";
import { useChatScrollStorage } from "./use-chat-scroll-storage";
import { cn } from "../lib/utils";

type NavigationMessage = Pick<ChatConversationMessage, "id" | "role" | "text">;

export function ChatMessageStream({ messages, children, scrollKey, focusMessageId, searchRequest, searchInHeader = false, historyState, compact = false, assistantLabel }: { historyState?: ChatHistoryControlsState; messages: NavigationMessage[]; children: ReactNode; scrollKey?: string; focusMessageId?: string; searchRequest?: number; searchInHeader?: boolean; compact?: boolean; assistantLabel?: string }) {
  const { t } = useI18n();
  const inactive = useInteractionInactive();
  const searchLabel = t("chat.history.search");
  const [searchOpen, setSearchOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [matchIndex, setMatchIndex] = useState(-1);
  const inputRef = useRef<HTMLInputElement>(null);
  const searchButtonRef = useRef<HTMLButtonElement>(null);
  const returnFocusRef = useRef<HTMLElement | null>(null);
  const matches = useMemo(() => query.trim() ? messages.filter(message => parseChatFileMessage(message.text, "", "").body.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase())).map(message => message.id) : [], [messages, query]);
  const previousRequest = useRef(searchRequest);
  const scrollRef = useRef<HTMLDivElement>(null);
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(null);
  const bindScroll = useCallback((node: HTMLDivElement | null) => { scrollRef.current = node; setScrollElement(node); }, []);
  const contentRef = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const located = useRef("");
  const requestedAnchor = useRef<{ index: number; scrollTop: number } | null>(null);
  const [atBottom, setAtBottom] = useState(true);
  const [activeIndex, setActiveIndex] = useState(0);
  const entriesCacheRef = useRef<{
    translator: typeof t;
    assistantLabel?: string;
    map: Map<string, { role: NavigationMessage["role"]; text: string; entry: { id: string; kind: "user" | "assistant"; title: string; summary: string } }>;
  }>({ translator: t, assistantLabel, map: new Map() });
  const entries = useMemo(() => {
    const previousCache = entriesCacheRef.current.translator === t && entriesCacheRef.current.assistantLabel === assistantLabel ? entriesCacheRef.current.map : undefined;
    const nextMap = new Map<string, { role: NavigationMessage["role"]; text: string; entry: { id: string; kind: "user" | "assistant"; title: string; summary: string } }>();
    const nextEntries = messages.map(message => {
      const cached = previousCache?.get(message.id);
      if (cached && cached.role === message.role && cached.text === message.text) {
        nextMap.set(message.id, cached);
        return cached.entry;
      }
      // 导航只提取正文/文件名，不使用解析后的引用定位信息。
      const parsed = parseChatFileMessage(message.text, "", "");
      const summary = (parsed.body || parsed.references.map(reference => reference.path).join("、"))
        .replace(/```[^\n]*\n/g, "").replace(/[#*`>]/g, "").replace(/\s+/g, " ").trim().slice(0, 180);
      const entry = { id: message.id, kind: message.role === "user" ? "user" as const : "assistant" as const, title: message.role === "user" ? t("chat.chatMessageStream.yourMessage") : message.role === "system" ? t("chat.chatMessageStream.memberReport") : (assistantLabel ?? t("common.assistant")), summary: summary || t("chat.chatMessageStream.fileMessage") };
      nextMap.set(message.id, { role: message.role, text: message.text, entry });
      return entry;
    });
    entriesCacheRef.current = { translator: t, assistantLabel, map: nextMap };
    return nextEntries;
  }, [assistantLabel, messages, t]);
  const indices = useMemo(() => new Map(messages.map((message, index) => [message.id, index])), [messages]);
  const messageIdsKey = useMemo(() => messages.map(message => message.id).join("\0"), [messages]);
  const anchorsScopeKey = `${scrollKey ?? ""}\0${messageIdsKey}`;
  const anchorsScopeRef = useRef(anchorsScopeKey);
  anchorsScopeRef.current = anchorsScopeKey;
  const anchorsKeyRef = useRef("");
  const history = useRef<ChatHistoryNavigation | null>(null);
  const anchors = useRef<Array<{ element: HTMLElement; index: number }>>([]);
  const pendingReveal = useRef<{ id: string; offset: number; focus: boolean } | null>(null);
  const pendingObserver = useRef<MutationObserver | null>(null);
  const frame = useRef<number | undefined>(undefined);
  const rendered = useRef(() => {});
  const viewport = useMemo(() => ({ scrollRef, scrollElement,
    register: (navigation: ChatHistoryNavigation) => {
      history.current = navigation;
      return () => { if (history.current === navigation) history.current = null; };
    },
    rendered: () => rendered.current(),
  }), [scrollElement]);
  const refreshAnchors = useCallback((force = false) => {
    const currentKey = anchorsScopeRef.current;
    if (!force && anchorsKeyRef.current === currentKey && anchors.current.length > 0 && anchors.current.every(item => item.element.isConnected)) {
      return;
    }
    anchorsKeyRef.current = currentKey;
    anchors.current = [...(scrollRef.current?.querySelectorAll<HTMLElement>("[data-chat-message-id]") ?? [])]
      .flatMap(element => { const index = indices.get(element.dataset.chatMessageId!); return index === undefined ? [] : [{ element, index }]; });
  }, [indices]);
  const measure = useCallback(() => {
    if (inactive) return;
    const scroll = scrollRef.current;
    if (!scroll) return;
    const bottom = scroll.scrollHeight - scroll.clientHeight - scroll.scrollTop <= 24;
    setAtBottom(bottom);
    if (requestedAnchor.current && Math.abs(requestedAnchor.current.scrollTop - scroll.scrollTop) < 1) {
      setActiveIndex(requestedAnchor.current.index); return;
    }
    requestedAnchor.current = null;
    if (bottom) { setActiveIndex(Math.max(0, messages.length - 1)); return; }
    const current = history.current?.current();
    if (current && indices.has(current)) { setActiveIndex(indices.get(current)!); return; }
    // 自然布局按已缓存的 DOM 顺序二分，只读 O(log N) 个消息边界。
    const top = scroll.getBoundingClientRect().top + 40;
    let low = 0, high = anchors.current.length - 1, index = 0;
    while (low <= high) {
      const middle = (low + high) >>> 1;
      const anchor = anchors.current[middle];
      if (anchor.element.getBoundingClientRect().top <= top) { index = anchor.index; low = middle + 1; }
      else high = middle - 1;
    }
    setActiveIndex(index);
  }, [messages.length, indices, inactive]);
  const measureRef = useRef(measure);
  measureRef.current = measure;
  const scheduleMeasure = () => {
    if (inactive || frame.current !== undefined) return;
    frame.current = requestAnimationFrame(() => { frame.current = undefined; measureRef.current(); });
  };
  const followLatest = useCallback(() => {
    if (inactive) return;
    if (following.current && scrollRef.current) {
      requestedAnchor.current = null;
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
      setAtBottom(true);
      setActiveIndex(Math.max(0, messages.length - 1));
      return;
    }
    measure();
  }, [measure, inactive, messages.length]);
  const followLatestRef = useRef(followLatest);
  followLatestRef.current = followLatest;
  const reveal = (id: string, offset: number, focus: boolean) => {
    const scroll = scrollRef.current;
    const nodes = [...(scroll?.querySelectorAll<HTMLElement>("[data-chat-message-id], [data-chat-window-id]") ?? [])];
    const anchor = nodes.find(element => element.dataset.chatMessageId === id) ?? (!focus ? nodes.find(element => element.dataset.chatWindowId === id) : undefined);
    if (!scroll || !anchor) return false;
    following.current = false;
    scroll.scrollTop += anchor.getBoundingClientRect().top - scroll.getBoundingClientRect().top - offset;
    following.current = scroll.scrollHeight - scroll.clientHeight - scroll.scrollTop <= 24;
    requestedAnchor.current = { index: indices.get(id) ?? 0, scrollTop: scroll.scrollTop };
    if (focus) { if (anchor.tabIndex < 0) anchor.tabIndex = -1; anchor.focus({ preventScroll: true }); }
    measure(); return true;
  };
  rendered.current = () => {
    if (inactive) return;
    const needsForceRefresh = Boolean(pendingReveal.current) || Boolean(matches[matchIndex]) || !following.current || !anchors.current.length || anchors.current.some(item => !item.element.isConnected);
    refreshAnchors(needsForceRefresh);
    const activeMatch = matches[matchIndex];
    for (const anchor of anchors.current) if (anchor.element.dataset.chatMessageId === activeMatch) anchor.element.dataset.searchCurrent = "true";
    const pending = pendingReveal.current;
    if (pending && reveal(pending.id, pending.offset, pending.focus)) clearPendingReveal();
    else followLatest();
  };
  useLayoutEffect(() => { refreshAnchors(false); followLatest(); }, [messages, scrollKey, inactive, refreshAnchors, followLatest]);
  const persistScroll = useChatScrollStorage(scrollRef, scrollKey, () => {
    const scroll = scrollRef.current!;
    following.current = scroll.scrollHeight - scroll.clientHeight - scroll.scrollTop <= 24;
    measureRef.current();
  });

  useLayoutEffect(() => () => { if (frame.current !== undefined) cancelAnimationFrame(frame.current); frame.current = undefined; }, [inactive]);
  useLayoutEffect(() => {
    if (inactive) return;
    const observer = new ResizeObserver(() => followLatestRef.current());
    if (contentRef.current) observer.observe(contentRef.current);
    if (scrollRef.current) observer.observe(scrollRef.current);
    return () => observer.disconnect();
  }, [inactive]);
  const clearPendingReveal = () => {
    pendingReveal.current = null;
    pendingObserver.current?.disconnect();
    pendingObserver.current = null;
  };
  const requestReveal = (id: string, offset: number, focus: boolean) => {
    if (reveal(id, offset, focus)) { clearPendingReveal(); return true; }
    pendingReveal.current = { id, offset, focus };
    // MessageById 的真实正文可能晚于窗口外壳提交；只在待定位期间观察，成功即断开。
    if (!pendingObserver.current && contentRef.current) {
      pendingObserver.current = new MutationObserver(() => rendered.current());
      pendingObserver.current.observe(contentRef.current, { childList: true, subtree: true });
    }
    // 先观察，再请求可能同步提交正文的导航；不能错过这次唯一的 DOM 挂载。
    if (!history.current?.reveal(id)) { clearPendingReveal(); return false; }
    return true;
  };
  const seek = (index: number) => {
    const id = messages[index]?.id;
    if (!id) return;
    following.current = false;
    requestReveal(id, 16, false);
  };
  const locateRef = useRef<(id: string) => void>(() => {});
  locateRef.current = id => {
    following.current = false;
    requestReveal(id, 24, true);
  };
  useLayoutEffect(() => {
    const scroll = scrollRef.current;
    const locate = (event: Event) => locateRef.current((event as CustomEvent<string>).detail);
    scroll?.addEventListener("chat-locate-message", locate);
    return () => scroll?.removeEventListener("chat-locate-message", locate);
  }, []);
  const stepMatch = (direction: number) => {
    if (!matches.length) return;
    const next = matchIndex < 0 ? (direction < 0 ? matches.length - 1 : 0) : (matchIndex + direction + matches.length) % matches.length;
    setMatchIndex(next);
    seek(messages.findIndex(message => message.id === matches[next]));
  };
  const closeSearch = () => {
    setSearchOpen(false); setQuery(""); setMatchIndex(-1);
    (returnFocusRef.current ?? searchButtonRef.current)?.focus();
  };
  useLayoutEffect(() => { setSearchOpen(false); setQuery(""); setMatchIndex(-1); }, [scrollKey]);
  useLayoutEffect(() => { if (inactive) return; if (searchRequest !== previousRequest.current && searchRequest !== undefined) { returnFocusRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null; setSearchOpen(true); inputRef.current?.focus(); } previousRequest.current = searchRequest; }, [searchRequest, inactive]);
  useLayoutEffect(() => { if (searchOpen && !inactive) inputRef.current?.focus(); }, [searchOpen, inactive]);
  useLayoutEffect(() => {
    if (inactive) return;
    const targetId = matches[matchIndex];
    if (!targetId) return;
    const anchor = anchors.current.find(item => item.element.dataset.chatMessageId === targetId)?.element
      ?? [...(scrollRef.current?.querySelectorAll<HTMLElement>("[data-chat-message-id]") ?? [])].find(item => item.dataset.chatMessageId === targetId);
    if (anchor) anchor.dataset.searchCurrent = "true";
    return () => { if (anchor) delete anchor.dataset.searchCurrent; };
  }, [matches, matchIndex, messages, inactive]);
  useLayoutEffect(() => () => { clearPendingReveal(); located.current = ""; }, [scrollKey, focusMessageId]);
  useLayoutEffect(() => {
    if (inactive) return;
    if (!focusMessageId) { located.current = ""; return; }
    const key = `${scrollKey}:${focusMessageId}`;
    if (located.current === key) return;
    following.current = false;
    if (!requestReveal(focusMessageId, 24, true)) return;
    located.current = key;
  }, [focusMessageId, scrollKey, messages, measure, inactive]);
  return <ChatHistoryViewportContext.Provider value={viewport}><div data-slot="chat-message-stream" className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden [&_[data-search-current=true]]:rounded-lg [&_[data-search-current=true]]:bg-info-soft [&_[data-search-current=true]]:ring-2 [&_[data-search-current=true]]:ring-info [&_[aria-current=location]]:rounded-lg [&_[aria-current=location]]:bg-info-soft [&_[aria-current=location]]:ring-2 [&_[aria-current=location]]:ring-info [&_[aria-current=location]]:outline-none">
    <ChatHistoryControls state={historyState} />
    {searchOpen && <div className="flex min-w-0 items-center gap-2 border-b border-border px-3 py-2" onKeyDown={event => { if (event.key === "Escape") { event.preventDefault(); closeSearch(); } }}>
      <Input ref={inputRef} aria-label={searchLabel} placeholder={t("chat.history.loadedMessages")} className="min-w-0 flex-1" value={query} onChange={event => { setQuery(event.target.value); setMatchIndex(-1); }} onKeyDown={event => {
        if (event.key === "Enter" && !event.nativeEvent.isComposing) { event.preventDefault(); stepMatch(event.shiftKey ? -1 : 1); }
      }} /><span role="status" className="shrink-0 text-xs tabular-nums text-muted-foreground">{matchIndex < 0 ? 0 : matchIndex + 1}/{matches.length}</span>
      <div className="flex shrink-0 items-center gap-0.5">
        <Button type="button" variant="ghost" size="icon" className="size-7 min-h-7" disabled={!matches.length} aria-label={t("chat.history.previousMatch")} title={t("chat.history.previousMatch")} onClick={() => stepMatch(-1)}><ChevronUp size={14} /></Button>
        <Button type="button" variant="ghost" size="icon" className="size-7 min-h-7" disabled={!matches.length} aria-label={t("chat.history.nextMatch")} title={t("chat.history.nextMatch")} onClick={() => stepMatch(1)}><ChevronDown size={14} /></Button>
        <Button type="button" variant="ghost" size="icon" className="size-7 min-h-7" aria-label={t("chat.history.closeSearch")} onClick={closeSearch}><X size={14} /></Button>
      </div>
    </div>}
    {!searchInHeader && <Button ref={searchButtonRef} variant="ghost" size="icon" className="absolute right-4 top-3 z-20" aria-label={searchLabel} onClick={() => { returnFocusRef.current = searchButtonRef.current; setSearchOpen(true); }}><Search size={14} /></Button>}
    <div className="relative flex min-h-0 min-w-0 flex-1">
    {!compact && entries.length > 1 && <div className="absolute inset-y-5 left-1 z-10 hidden w-7 items-center justify-center @min-[560px]/mainchat:flex">
      <ContentMinimap entries={entries} activeIndex={activeIndex} onSeek={seek} label={t("chat.chatMessageStream.conversationMessageNavigation")} />
    </div>}
    <div ref={bindScroll} data-slot="chat-message-scroll" className={cn("relative min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain [contain:layout_paint] [overflow-anchor:none] [scrollbar-width:none] [&::-webkit-scrollbar]:hidden", compact ? "px-4 @min-[640px]/mainchat:px-10" : "px-4 @min-[560px]/mainchat:pr-4 @min-[560px]/mainchat:pl-8 @min-[640px]/mainchat:px-10")}
      onScroll={() => {
        const scroll = scrollRef.current;
        if (scroll && (!requestedAnchor.current || Math.abs(requestedAnchor.current.scrollTop - scroll.scrollTop) >= 1)) {
          following.current = scroll.scrollHeight - scroll.clientHeight - scroll.scrollTop <= 24;
        }
        if (scroll) persistScroll();
        scheduleMeasure();
      }}>
      <div ref={contentRef} data-slot="chat-message-content" className={cn("mx-auto w-full min-w-0 max-w-320", compact ? "py-3.5" : "py-7")}>{children}</div>
    </div>
    {!atBottom && (compact ? (
      <Button variant="outline" size="xs" className="absolute bottom-3 left-1/2 z-10 -translate-x-1/2 rounded-full bg-surface-raised px-2.5 text-2xs shadow-sm" aria-label={t("chat.chatMessageStream.jumpToLatestMessage")} onClick={() => { following.current = true; followLatest(); }}><ArrowDown size={13} aria-hidden="true" /><span>{t("chat.chatMessageStream.jumpToLatestMessage")}</span></Button>
    ) : (
      <Button variant="outline" size="icon" className="absolute right-4 bottom-3 z-10 shadow-sm" aria-label={t("chat.chatMessageStream.jumpToLatestMessage")} onClick={() => { following.current = true; followLatest(); }}><ArrowDown size={16} aria-hidden="true" /></Button>
    ))}
    </div>
  </div></ChatHistoryViewportContext.Provider>;
}
