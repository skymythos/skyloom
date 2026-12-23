import { createContext, Fragment, useCallback, useContext, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { cn } from "../lib/utils";
import { pinnedHistoryRange, useChatHistorySelection } from "./chat-history-selection";

export type ChatHistoryNavigation = {
  reveal: (id: string) => boolean;
  current: () => string | undefined;
};
export type ChatHistoryViewport = {
  scrollRef: RefObject<HTMLDivElement | null>;
  scrollElement: HTMLDivElement | null;
  register: (navigation: ChatHistoryNavigation) => () => void;
  rendered: () => void;
};
export const ChatHistoryViewportContext = createContext<ChatHistoryViewport | null>(null);
type Entry<T> = { id: string; anchorId: string; contextLabel?: string; item: T };

/** 小会话保持自然布局；长会话只挂载可见消息及选区/焦点需要保留的行。 */
export function ChatHistoryWindow<T>({ entries, children }: { entries: readonly Entry<T>[]; children: (entry: Entry<T>) => ReactNode }) {
  const viewport = useContext(ChatHistoryViewportContext);
  if (!viewport) return <>{entries.map(entry => <Fragment key={entry.id}>{children(entry)}</Fragment>)}</>;
  return <WindowedHistory viewport={viewport} entries={entries}>{children}</WindowedHistory>;
}

function WindowedHistory<T>({ viewport, entries, children }: { viewport: ChatHistoryViewport; entries: readonly Entry<T>[]; children: (entry: Entry<T>) => ReactNode }) {
  const root = useRef<HTMLDivElement>(null);
  const pins = useChatHistorySelection(root);
  const windowed = entries.length > 80;
  const [target, setTarget] = useState<string>();
  const [scrollMargin, setScrollMargin] = useState(0);
  const byId = useMemo(() => new Map(entries.map((entry, index) => [entry.anchorId, index])), [entries]);
  const getItemKey = useCallback((index: number) => entries[index].id, [entries]);
  const rangeExtractor = useCallback((range: Parameters<typeof pinnedHistoryRange>[0]) => pinnedHistoryRange(range, pins, byId, target), [pins, byId, target]);
  const virtualizer = useVirtualizer({
    count: entries.length, getScrollElement: () => viewport.scrollElement,
    estimateSize: () => 140, getItemKey, overscan: 8, rangeExtractor, scrollMargin,
    initialRect: { width: 800, height: 600 },
    // 短页也保留虚拟器的测量/滚动锚点生命周期，50→100 前插时不能从零启用。
    anchorTo: "end", followOnAppend: false,
  });
  const measuredRows = virtualizer.getVirtualItems();
  // 初次挂载或无布局的测试环境仍呈现有界尾部；定位和选区额外保留其稳定消息 ID。
  const rows = !windowed ? entries.map((_, index) => ({ index, start: 0, end: 0 })) : measuredRows.length ? measuredRows : pinnedHistoryRange({ startIndex: Math.max(0, entries.length - 20), endIndex: entries.length - 1, count: entries.length, overscan: 0 }, pins, byId, target)
    .map(index => ({ index, start: index * 140 + scrollMargin, end: (index + 1) * 140 + scrollMargin }));
  const navigation = useMemo<ChatHistoryNavigation>(() => ({
    reveal: id => {
      const index = byId.get(id);
      if (index === undefined) return false;
      setTarget(id);
      virtualizer.scrollToIndex(index, { align: "start" });
      return true;
    },
    current: () => {
      const scroll = viewport.scrollRef.current;
      const row = scroll ? virtualizer.getVirtualItemForOffset(scroll.scrollTop + 40) : undefined;
      return row ? entries[row.index]?.anchorId : undefined;
    },
  }), [byId, entries, viewport, virtualizer]);
  useLayoutEffect(() => viewport.register(navigation), [viewport, navigation]);
  useLayoutEffect(() => { if (root.current) setScrollMargin(root.current.offsetTop); }, [entries.length]);
  useLayoutEffect(() => { viewport.rendered(); }, [viewport, rows]);
  useLayoutEffect(() => {
    const element = root.current;
    if (!element) return;
    let frame: number | undefined;
    const select = () => {
      // 全文行由本次离散键盘更新提交后，才建立浏览器原生 Range。
      if (frame !== undefined) cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => { frame = undefined; document.getSelection()?.selectAllChildren(element); });
    };
    element.addEventListener("chat-select-all", select);
    return () => { if (frame !== undefined) cancelAnimationFrame(frame); element.removeEventListener("chat-select-all", select); };
  }, []);
  return <div ref={root} data-slot="chat-history-window" data-windowed={windowed} className="min-w-0">
    {rows.map((row, index) => <Fragment key={entries[row.index].id}>
      <HistorySpacer height={Math.max(0, row.start - (index ? rows[index - 1].end : scrollMargin))} />
      <div ref={virtualizer.measureElement} data-index={row.index} data-chat-window-index={row.index} data-chat-window-id={entries[row.index].anchorId} className={cn("flow-root min-w-0", !windowed && row.index < entries.length - 10 && "chat-history-deferred-row")}>{children(entries[row.index])}</div>
    </Fragment>)}
    <HistorySpacer height={!windowed ? 0 : Math.max(0, virtualizer.getTotalSize() - (rows.at(-1)?.end ?? scrollMargin) + scrollMargin)} />
  </div>;
}

function HistorySpacer({ height }: { height: number }) {
  // 空块会改变浏览器原生复制的换行；只有实际缺口才需要占位节点。
  if (height <= 0) return null;
  // 虚拟器测量出的运行时几何，不参与产品视觉令牌；不为每个消息创建绝对定位层。
  return <div aria-hidden="true" data-slot="chat-history-gap" ref={node => { if (node) node.style.blockSize = `${height}px`; }} />;
}
