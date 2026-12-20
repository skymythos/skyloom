import { createPortal } from "react-dom";
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { Settings2 } from "lucide-react";
import { useI18n } from "../use-i18n";
import { Button } from "./button";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./popover";
import { cn } from "../../lib/utils";
import { AssistantComposer, type AssistantComposerProps } from "../assistant-ui/assistant-composer";

export interface ConversationComposerProps extends ComponentProps<"form"> {
  queue?: ReactNode;
  toolbar?: { leading?: ReactNode; trailing?: ReactNode };
  footerLeading?: ReactNode;
  shortcuts?: ReactNode;
  assistant?: Pick<AssistantComposerProps, "scope" | "value" | "onSend" | "disabled" | "isSendDisabled">;
}

// 三个入口共用视觉与布局；队列是 form 的兄弟节点，避免编辑队列产生嵌套表单。
export function ConversationComposer({ className, children, queue, toolbar, footerLeading, shortcuts, assistant, ...props }: ConversationComposerProps) {
  const formClassName = cn("relative z-10 min-w-0 rounded-2xl border border-border bg-surface-raised p-3 shadow-console-card transition-[border-color,box-shadow] focus-within:border-muted-foreground focus-within:ring-2 focus-within:ring-focus-soft", className);
  const content = <>{children}{toolbar && <ConversationComposerToolbar {...toolbar} />}</>;
  return <div data-slot="conversation-composer-stack" className="@container/composer relative min-w-0">
    {queue}
    {assistant
      ? <AssistantComposer data-slot="conversation-composer" className={formClassName} {...props} {...assistant}>{content}</AssistantComposer>
      : <form data-slot="conversation-composer" className={formClassName} {...props}>{content}</form>}
    {(footerLeading || shortcuts) && <div data-slot="composer-shortcuts" className={cn("mt-2 flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1.5 px-1 text-2xs text-muted-foreground", footerLeading ? "justify-between" : "justify-end")}>
      {footerLeading && <div data-slot="composer-footer-leading" className="flex min-w-0 flex-wrap items-center gap-1.5">{footerLeading}</div>}
      {shortcuts && <div className={cn("shrink-0", Boolean(footerLeading) && "ml-auto")}>{shortcuts}</div>}
    </div>}
  </div>;
}

const ComposerToolbarDismissContext = createContext(0);

/** 当工具栏跨紧凑断点或外层设置 Popover 关闭时递增，通知内层受控 Popover 立即收起，避免宿主隐藏后锚点归零漂移。 */
export function useComposerToolbarDismissSignal(): number {
  return useContext(ComposerToolbarDismissContext);
}

export function ConversationComposerToolbar({ leading, trailing }: { leading?: ReactNode; trailing?: ReactNode }) {
  const { t } = useI18n();
  const ref = useRef<HTMLDivElement>(null), inlineSlot = useRef<HTMLDivElement | null>(null), popupSlot = useRef<HTMLDivElement | null>(null);
  const [compact, setCompact] = useState(false), [open, setOpen] = useState(false);
  const [dismissSignal, setDismissSignal] = useState(0);
  const compactRef = useRef(false);
  const [host] = useState(() => typeof document === "undefined" ? null : document.createElement("div"));
  // Portal 身份固定，只移动其宿主节点。尺寸变化不重挂载审批/模式控件，也不常驻 Popover 的焦点环。
  const inline = useCallback((node: HTMLDivElement | null) => {
    inlineSlot.current = node;
    if (host && node && !popupSlot.current && host.parentElement !== node) node.appendChild(host);
  }, [host]);
  const popup = useCallback((node: HTMLDivElement | null) => {
    popupSlot.current = node;
    const target = node ?? inlineSlot.current;
    if (host && target && host.parentElement !== target) target.appendChild(host);
  }, [host]);
  useEffect(() => {
    const element = ref.current;
    if (!element || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => {
      const nextCompact = entry.contentRect.width < 560;
      if (nextCompact !== compactRef.current) {
        compactRef.current = nextCompact;
        setCompact(nextCompact);
        setOpen(false);
        setDismissSignal((count) => count + 1);
      }
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const handleOuterOpenChange = useCallback((nextOpen: boolean) => {
    setOpen(nextOpen);
    if (!nextOpen) setDismissSignal((count) => count + 1);
  }, []);
  const preventNestedPopoverDismiss = (event: { target: EventTarget | null; preventDefault: () => void }) => {
    if (event.target instanceof Element && event.target.closest('[data-slot="popover-content"]')) {
      event.preventDefault();
    }
  };
  return <div ref={ref} data-slot="composer-toolbar" className="mt-2 flex min-w-0 flex-wrap items-center justify-between gap-2 pt-2">
    <SelectionPopover open={compact && open} onOpenChange={handleOuterOpenChange}>
      {leading && <PopoverTrigger asChild><Button type="button" variant="ghost" size="icon" className="shrink-0" hidden={!compact} aria-label={t("chat.globalAssistant.settings")}><Settings2 className="size-4" /></Button></PopoverTrigger>}
      <div ref={inline} data-slot="composer-left-settings" className={cn("min-w-0 shrink-0", compact && "hidden")} />
      <SelectionPopoverContent side="top" align="start" className="w-72 p-3" onInteractOutside={preventNestedPopoverDismiss} onPointerDownOutside={preventNestedPopoverDismiss} onFocusOutside={preventNestedPopoverDismiss}><div ref={popup} /></SelectionPopoverContent>
      {host && createPortal(
        <ComposerToolbarDismissContext.Provider value={dismissSignal}>
          <div className={cn("flex min-w-0 gap-2", compact ? "flex-col items-stretch" : "flex-nowrap items-center")}>{leading}</div>
        </ComposerToolbarDismissContext.Provider>,
        host,
      )}
    </SelectionPopover>
    <div data-slot="composer-send-settings" className={cn("ml-auto flex min-w-0 max-w-full flex-initial items-center justify-end gap-2", compact ? "flex-wrap" : "flex-nowrap")}>{trailing}</div>
  </div>;
}
