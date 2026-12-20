import { useInteractionBlocked } from "./interaction-boundary";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { useEffect, useRef, type ReactNode, type RefObject } from "react";
import { AlertCircle, X } from "lucide-react";
import { cn } from "../../lib/utils";
import { OverlayLayerProvider, type OverlayLayer } from "./overlay-layer-context";
import { useI18n } from "../use-i18n";
import { ignoreToastInteraction } from "./toast-interaction";

export function Dialog({ open, title, eyebrow, description, headerLeading, titleAside, tone = "default", children, footer, className, backdropClassName, bodyClassName, footerClassName, initialFocusSelector, busy = false, closeDisabled = false, layer = "default", fallbackFocusRef, onEscape, onClose }: {
  open: boolean;
  title: string;
  eyebrow?: string;
  description?: ReactNode;
  headerLeading?: ReactNode;
  titleAside?: ReactNode;
  tone?: "default" | "danger" | "warning";
  children: ReactNode;
  footer?: ReactNode;
  className?: string;
  backdropClassName?: string;
  bodyClassName?: string;
  footerClassName?: string;
  initialFocusSelector?: string;
  busy?: boolean;
  closeDisabled?: boolean;
  /** 当 Dialog 需要显示在既有共享浮层（例如 Drawer）之上时使用。 */
  layer?: OverlayLayer;
  /** 原触发元素因删除而卸载时，恢复到仍可操作的入口。 */
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  /** 提供时由调用方响应 Escape，保留当前 Dialog。 */
  onEscape?: () => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const panelRef = useRef<HTMLDivElement>(null);
  const wasOpen = useRef(false);
  const returnFocus = useRef<HTMLElement | null>(null);
  if (open && !wasOpen.current && typeof document !== "undefined") {
    returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  }
  wasOpen.current = open;
  useEffect(() => () => {
    if (!wasOpen.current || typeof document === "undefined") return;
    const target = returnFocus.current?.isConnected && returnFocus.current !== document.body ? returnFocus.current : fallbackFocusRef?.current;
    if (!target?.isConnected) return;
    queueMicrotask(() => {
      if (document.activeElement === document.body || document.activeElement === null) {
        target.focus();
      }
    });
  }, [fallbackFocusRef]);
  const blocked = useInteractionBlocked();
  if (blocked) return null;
  return <OverlayLayerProvider layer={layer} modal><DialogPrimitive.Root open={open} onOpenChange={(nextOpen) => { if (!nextOpen && !closeDisabled) onClose(); }}>
    <DialogPrimitive.Portal>
      <DialogPrimitive.Overlay className={cn("fixed inset-0 bg-overlay motion-safe:data-[state=open]:animate-overlay-enter motion-safe:data-[state=closed]:animate-overlay-exit", layer === "nested" ? "z-[129]" : "z-[110]")} data-slot="dialog-overlay" />
      {/* Portal 的 Presence 观察直属节点；包装层也须参与离场，否则内部 Content 会被提前卸载。 */}
      <div className={cn("pointer-events-none fixed inset-0 grid place-items-center p-4 has-[[data-slot=global-assistant]]:pr-[calc(var(--assistant-panel-width,28rem)+1rem)] motion-safe:data-[state=closed]:animate-overlay-exit", layer === "nested" ? "z-[130]" : "z-[111]", backdropClassName)} data-slot="dialog-positioner" data-state={open ? "open" : "closed"}>
      <DialogPrimitive.Content
        ref={panelRef}
        className={cn("pointer-events-auto data-[state=closed]:pointer-events-none motion-safe:data-[state=open]:animate-dialog-enter motion-safe:data-[state=closed]:animate-dialog-exit relative flex flex-col w-[min(32.5rem,calc(100vw-2rem))] has-[[data-slot=global-assistant]]:max-w-full overflow-hidden rounded-2xl border border-border-overlay bg-surface-overlay text-foreground shadow-popover max-h-[calc(100dvh-3rem)]", className)}
        data-slot="dialog-content"
        aria-busy={busy || undefined}
        onKeyDownCapture={(event) => {
          if (layer !== "nested" || event.key !== "Escape") return;
          // React 的 Portal 事件会穿过父层；子浮层应先处理自己的 Escape。
          if (!event.currentTarget.contains(event.target as Node)) return;
          event.preventDefault();
          event.stopPropagation();
          if (onEscape) onEscape();
          else if (!closeDisabled) onClose();
        }}
        onEscapeKeyDown={(event) => {
          // Portal 焦点先于 Radix layer 注册；父层不能认领子浮层的 Escape。
          if (event.target instanceof Element && !panelRef.current?.contains(event.target) && event.target.closest('[role="dialog"], [role="alertdialog"], [role="listbox"], [role="menu"]')) {
            event.preventDefault();
            return;
          }
          event.stopPropagation();
          if (onEscape || closeDisabled) event.preventDefault();
          onEscape?.();
        }}
        onPointerDownOutside={ignoreToastInteraction((event) => { if (closeDisabled) event.preventDefault(); })}
        onInteractOutside={ignoreToastInteraction()}
        onCloseAutoFocus={(event) => {
          const target = returnFocus.current?.isConnected && returnFocus.current !== document.body ? returnFocus.current : fallbackFocusRef?.current;
          if (!target?.isConnected) return;
          event.preventDefault();
          target.focus();
        }}
        onOpenAutoFocus={(event) => {
          // 默认聚焦第一个可编辑控件；无输入控件的确认弹窗优先聚焦标记了 data-dialog-cancel 的安全按钮。
          const selector = initialFocusSelector ?? 'input, select, textarea, [data-slot="select-trigger"], [data-slot="combobox-trigger"]';
          const isFocusableVisible = (element: HTMLElement) => {
            if (element.matches(":disabled, [type=hidden]") || element.closest("[hidden], [inert]")) return false;
            for (let node: HTMLElement | null = element; node; node = node.parentElement) {
              const style = window.getComputedStyle(node);
              if (style.display === "none" || style.visibility === "hidden") return false;
              if (node === panelRef.current) break;
            }
            return true;
          };
          const candidates = [...(panelRef.current?.querySelectorAll<HTMLElement>(selector) ?? [])];
          const cancelFallback = !initialFocusSelector
            ? [...(panelRef.current?.querySelectorAll<HTMLElement>("[data-dialog-cancel]") ?? [])]
            : [];
          const initial = [...candidates, ...cancelFallback].find(isFocusableVisible);
          if (!initial) return;
          event.preventDefault();
          initial.focus();
        }}
      >
      <header className="flex shrink-0 items-start justify-between gap-3 px-6 pt-5 pb-0" data-slot="dialog-header">
        <div className={cn("flex min-w-0 flex-1 items-start", headerLeading ? "gap-3.5" : "gap-2")}>
          {headerLeading ?? (tone !== "default" && (
            <AlertCircle
              className={cn("mt-0.5 size-5 shrink-0", tone === "danger" ? "text-destructive" : "text-warning")}
              aria-hidden="true"
            />
          ))}
          <div className="min-w-0 flex-1">
            {eyebrow && (
              <span className="mb-1 block text-2xs leading-none font-semibold tracking-[0.04em] text-muted-foreground">
                {eyebrow}
              </span>
            )}
            <div className="flex flex-wrap items-center gap-2">
              <DialogPrimitive.Title className="text-base leading-snug font-semibold text-foreground">
                {title}
              </DialogPrimitive.Title>
              {titleAside}
            </div>
            {description && (
              <DialogPrimitive.Description className="mt-1 break-words text-xs leading-5 text-muted-foreground">
                {description}
              </DialogPrimitive.Description>
            )}
          </div>
        </div>
        <DialogPrimitive.Close asChild>
          <button
            className="grid size-6 shrink-0 place-items-center rounded-md text-muted-foreground outline-none transition-colors hover:bg-surface-hover hover:text-foreground focus-visible:ring-3 focus-visible:ring-focus-soft disabled:pointer-events-none disabled:opacity-40"
            type="button"
            aria-label={t("common.closeNamed", { name: title })}
            disabled={closeDisabled}
          >
            <X size={16} />
          </button>
        </DialogPrimitive.Close>
      </header>
      <div className={cn("min-h-0 flex-1 overflow-y-auto overscroll-contain px-6 pt-4", footer ? "pb-1" : "pb-5", bodyClassName)} data-slot="dialog-body">{children}</div>
      {footer && <footer className={cn("flex shrink-0 items-center justify-end gap-2.5 px-6 pt-4 pb-5", footerClassName)} data-slot="dialog-footer">{footer}</footer>}
      </DialogPrimitive.Content>
      </div>
    </DialogPrimitive.Portal>
  </DialogPrimitive.Root></OverlayLayerProvider>;
}
