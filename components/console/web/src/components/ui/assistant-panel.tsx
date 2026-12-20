import * as DialogPrimitive from "@radix-ui/react-dialog";
import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react";
import { cn } from "../../lib/utils";
import { useI18n } from "../use-i18n";
import { AssistantPanelResizer, assistantPanelBounds, readAssistantPanelWidth } from "./assistant-panel-resizer";

/** 助手始终在右侧展开，模态助写仍保留在发起表单的 Portal 与焦点范围内。 */
export function AssistantPanel({ open, onOpenChange, trigger, triggerRef, children, portalContainer, returnFocus, width, onWidthChange }: {
  open: boolean; onOpenChange: (open: boolean) => void;
  trigger: ReactNode; triggerRef: RefObject<HTMLButtonElement | null>; children: ReactNode;
  portalContainer?: HTMLElement; returnFocus?: HTMLElement;
  width?: number; onWidthChange?: (width: number) => void;
}) {
  const { t } = useI18n();
  const closeFocus = useRef<HTMLElement | null>(null);
  const [localWidth, setLocalWidth] = useState(readAssistantPanelWidth);
  const [maxWidth, setMaxWidth] = useState(() => window.innerWidth * 0.4);
  const preferred = width ?? localWidth;
  const bounds = assistantPanelBounds(preferred, maxWidth);
  useLayoutEffect(() => {
    if (!open) return;
    const shell = triggerRef.current?.closest('[data-slot="product-shell"]');
    const rail = shell?.querySelector(':scope > [data-slot="primary-rail"]');
    const sidebar = shell?.querySelector(':scope > [data-slot="role-shell-context-sidebar"]');
    const update = () => {
      const shellWidth = shell?.getBoundingClientRect().width || window.innerWidth;
      const railWidth = rail?.getBoundingClientRect().width ?? 0;
      const sidebarWidth = sidebar?.getBoundingClientRect().width ?? 0;
      setMaxWidth((shellWidth - railWidth - sidebarWidth) * 0.4);
    };
    update();
    const observer = new ResizeObserver(update);
    if (shell) observer.observe(shell);
    if (rail) observer.observe(rail);
    if (sidebar) observer.observe(sidebar);
    window.addEventListener("resize", update);
    return () => { observer.disconnect(); window.removeEventListener("resize", update); };
  }, [open, portalContainer, triggerRef]);
  // 连续拖拽值沿用 shell 的 CSS 变量机制；静态布局和视觉仍由 Tailwind 管理。
  const panelStyle = { "--assistant-panel-width": `${bounds.width}px` } as CSSProperties;
  useLayoutEffect(() => {
    if (!open || !portalContainer) return;
    portalContainer.style.setProperty("--assistant-panel-width", `${bounds.width}px`);
    return () => {
      portalContainer.style.removeProperty("--assistant-panel-width");
    };
  }, [bounds.width, open, portalContainer]);
  const content = <DialogPrimitive.Content aria-describedby={undefined} onInteractOutside={(event) => event.preventDefault()}
      onEscapeKeyDown={(event) => { if (!portalContainer && document.querySelector('[data-slot="dialog-content"][data-state="open"]')) event.preventDefault(); }}
      onOpenAutoFocus={(event) => { event.preventDefault(); closeFocus.current = returnFocus ?? triggerRef.current; requestAnimationFrame(() => document.querySelector<HTMLTextAreaElement>('[data-slot="global-assistant"] textarea')?.focus()); }}
      onCloseAutoFocus={(event) => { event.preventDefault(); if (closeFocus.current?.isConnected) closeFocus.current.focus(); else triggerRef.current?.focus(); }}
      data-slot="global-assistant" data-layout="docked"
      style={panelStyle}
      className={cn("z-[100] flex min-h-0 min-w-0 flex-col overflow-hidden border border-border bg-surface-raised outline-none",
        portalContainer ? "fixed inset-y-0 right-0 w-(--assistant-panel-width) border-y-0 border-r-0" : "relative -col-end-1 col-span-1 row-start-1 h-full border-y-0 border-r-0"
      )}>
      <AssistantPanelResizer width={bounds.width} maxWidth={maxWidth} onWidthChange={next => { if (onWidthChange) onWidthChange(next); else setLocalWidth(next); }} />
      <DialogPrimitive.Title className="sr-only">{t("common.assistant")}</DialogPrimitive.Title>{children}
    </DialogPrimitive.Content>;
  return <DialogPrimitive.Root open={open} onOpenChange={onOpenChange} modal={false}>
    <DialogPrimitive.Trigger asChild>{trigger}</DialogPrimitive.Trigger>
    {portalContainer ? <DialogPrimitive.Portal container={portalContainer}>{content}</DialogPrimitive.Portal> : content}
  </DialogPrimitive.Root>;
}
