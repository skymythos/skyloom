import { useEffect, useRef, type FocusEvent, type KeyboardEvent, type MouseEvent, type ReactNode } from "react";
import { LoaderCircle, Plus, X } from "lucide-react";
import type { SidebarThreadStatus } from "../lib/sidebar-thread-status";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";

type Props = {
  mainId: string;
  mainLabel: string;
  overviewId?: string;
  overviewLabel?: string;
  overviewBadge?: ReactNode;
  threadIds: string[];
  activeId: string;
  threadLabels: Record<string, string>;
  threadStatuses?: Record<string, SidebarThreadStatus>;
  onSelect: (id: string) => void;
  onClose: (id: string) => void;
  onNewDiscussion?: () => void;
  newDiscussionLabel?: string;
  listLabel: string;
  closeLabel: (title: string) => string;
  actions?: ReactNode;
  children: ReactNode;
};

const dotStatusClasses: Partial<Record<SidebarThreadStatus, string>> = {
  failed: "bg-destructive",
  blocked: "bg-destructive",
  waiting_input: "bg-warning",
  awaiting_approval: "bg-approval",
  review: "bg-review",
  queued: "bg-muted-foreground",
};

function TabStatusMark({ status }: { status?: SidebarThreadStatus }) {
  if (!status) return null;
  if (status === "running" || status === "preparing") {
    return <LoaderCircle className="size-3 shrink-0 animate-spin text-info" aria-hidden="true" />;
  }
  const dot = dotStatusClasses[status];
  return dot ? <span className={cn("size-1.5 shrink-0 rounded-full", dot)} aria-hidden="true" /> : null;
}

function usePointerSelectionFocus() {
  const target = useRef<string | undefined>(undefined);
  const clear = (id: string) => { if (target.current === id) target.current = undefined; };
  return (id: string) => ({
    onMouseDown: (event: MouseEvent<HTMLButtonElement>) => { target.current = event.button === 0 && !event.ctrlKey ? id : undefined; },
    onFocus: (event: FocusEvent<HTMLButtonElement>) => {
      // Radix 已在 mousedown 请求选择；路由提交前的同次 focus 不能再请求一次。
      // 只消耗当前指针焦点，键盘激活和父级拒绝后的下一次点击仍交给 Radix。
      if (target.current === id) event.preventDefault();
      target.current = undefined;
    },
    onMouseUp: () => clear(id),
    onBlur: () => clear(id),
  });
}

/** 只负责标签交互；关闭和选择交还宿主，不能隐式停止或归档 Thread。 */
export function ProjectConversationTabs({
  mainId,
  mainLabel,
  overviewId,
  overviewLabel,
  overviewBadge,
  threadIds,
  activeId,
  threadLabels,
  threadStatuses,
  onSelect,
  onClose,
  onNewDiscussion,
  newDiscussionLabel,
  listLabel,
  closeLabel,
  actions,
  children,
}: Props) {
  const triggers = useRef(new Map<string, HTMLButtonElement>());
  const closingFocus = useRef(false);
  const pointerFocus = usePointerSelectionFocus();
  useEffect(() => { triggers.current.get(activeId)?.scrollIntoView?.({ block: "nearest", inline: "nearest" }); }, [activeId]);
  const isFixed = (id: string) => id === mainId || Boolean(overviewId && id === overviewId);
  const close = (id: string) => {
    const index = threadIds.indexOf(id);
    if (isFixed(id) || index < 0) return;
    const neighbor = activeId === id ? threadIds[index + 1] ?? threadIds[index - 1] ?? mainId : activeId;
    onClose(id);
    // 回焦不能再触发 Radix 的自动激活，宿主已经按关闭结果更新 URL。
    queueMicrotask(() => {
      closingFocus.current = true;
      try { triggers.current.get(neighbor)?.focus({ preventScroll: true }); }
      finally { closingFocus.current = false; }
    });
  };
  const closeOnDelete = (event: KeyboardEvent, id: string) => {
    if (isFixed(id) || event.key !== "Delete") return;
    event.preventDefault(); event.stopPropagation(); close(id);
  };
  return <Tabs value={activeId} onValueChange={id => { if (!closingFocus.current) onSelect(id); }} className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden" data-slot="project-conversation-tabs">
    <div className="flex min-w-0 shrink-0 items-center gap-2 border-b border-border px-3">
      <div className="min-w-0 flex-1 overflow-x-auto overscroll-x-contain" data-slot="project-conversation-tabs-scroll">
        <TabsList variant="workspace" aria-label={listLabel} className="h-10 min-h-10 w-max">
          <TabsTrigger {...pointerFocus(mainId)} ref={node => { if (node) triggers.current.set(mainId, node); else triggers.current.delete(mainId); }} variant="workspace" value={mainId} className="sticky left-0 z-10 min-w-24 max-w-52 justify-start bg-surface-raised" title={mainLabel}><span className="truncate">{mainLabel}</span></TabsTrigger>
          {overviewId && overviewLabel && (
            <TabsTrigger {...pointerFocus(overviewId)} ref={node => { if (node) triggers.current.set(overviewId, node); else triggers.current.delete(overviewId); }} variant="workspace" value={overviewId} className="min-w-24 max-w-60 justify-start" title={overviewLabel}>
              <span className="truncate">{overviewLabel}</span>
              {overviewBadge}
            </TabsTrigger>
          )}
          {threadIds.map(id => {
            const title = Object.hasOwn(threadLabels, id) ? threadLabels[id] : id;
            const status = threadStatuses && Object.hasOwn(threadStatuses, id) ? threadStatuses[id] : undefined;
            return <div key={id} className="group flex h-10 shrink-0 items-stretch" data-slot="project-conversation-tab">
              <TabsTrigger {...pointerFocus(id)} ref={node => { if (node) triggers.current.set(id, node); else triggers.current.delete(id); }} variant="workspace" value={id} className="min-w-24 max-w-52 justify-start" title={title} onKeyDown={event => closeOnDelete(event, id)}>
                <TabStatusMark status={status} />
                <span className="truncate">{title}</span>
              </TabsTrigger>
              <Button type="button" variant="ghost" size="icon" className="mr-1 size-6 min-h-6 self-center" tabIndex={activeId === id ? 0 : -1} aria-label={closeLabel(title)} onClick={event => { event.stopPropagation(); close(id); }}><X className="size-3" /></Button>
            </div>;
          })}
          {onNewDiscussion && newDiscussionLabel && (
            <Button type="button" variant="ghost" size="icon" className="size-7 min-h-7 shrink-0 self-center text-muted-foreground hover:text-foreground" aria-label={newDiscussionLabel} title={newDiscussionLabel} onClick={onNewDiscussion}>
              <Plus className="size-3.5" aria-hidden="true" />
            </Button>
          )}
        </TabsList>
      </div>
      {actions && <div className="flex shrink-0 items-center">{actions}</div>}
    </div>
    {children}
  </Tabs>;
}
