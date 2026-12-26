import { useInteractionBlocked } from "./interaction-boundary";
import * as PopoverPrimitive from "@radix-ui/react-popover";
import { forwardRef, useEffect, useRef, useState, type ComponentPropsWithoutRef, type ElementRef, type RefObject } from "react";
import { cn } from "../../lib/utils";
import { OverlayLayerProvider, useComposerToolbarDismissSignal, useModalOverlay, useOverlayLayer } from "./overlay-layer-context";

export function Popover({ modal = false, open: controlledOpen, defaultOpen = false, onOpenChange, ...props }: ComponentPropsWithoutRef<typeof PopoverPrimitive.Root>) {
  const parentModal = useModalOverlay();
  const layer = useOverlayLayer();
  const dismissSignal = useComposerToolbarDismissSignal();
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const isControlled = controlledOpen !== undefined;
  const open = isControlled ? controlledOpen : uncontrolledOpen;
  const openRef = useRef(open);
  openRef.current = open;
  const prevDismissRef = useRef(dismissSignal);
  const onOpenChangeRef = useRef(onOpenChange);
  onOpenChangeRef.current = onOpenChange;
  useEffect(() => {
    if (prevDismissRef.current === dismissSignal) return;
    prevDismissRef.current = dismissSignal;
    if (!openRef.current) return;
    if (!isControlled) setUncontrolledOpen(false);
    onOpenChangeRef.current?.(false);
  }, [dismissSignal, isControlled]);
  const handleOpenChange = (next: boolean) => {
    if (!isControlled) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };
  // 信息面板保留 Radix 的非模态默认值；值选择器显式接管父层滚动锁。
  return <OverlayLayerProvider layer={layer} modal={parentModal || modal}><PopoverPrimitive.Root modal={modal} open={open} onOpenChange={handleOpenChange} {...props} /></OverlayLayerProvider>;
}

/** 值选择面板统一继承父弹窗的滚动锁；信息面板继续使用 Popover。 */
export function SelectionPopover({ modal, ...props }: ComponentPropsWithoutRef<typeof PopoverPrimitive.Root>) {
  const parentModal = useModalOverlay();
  return <Popover modal={modal ?? parentModal} {...props} />;
}
export const PopoverAnchor = PopoverPrimitive.Anchor;
export const PopoverTrigger = PopoverPrimitive.Trigger;

type PopoverContentProps = ComponentPropsWithoutRef<typeof PopoverPrimitive.Content> & {
  container?: ComponentPropsWithoutRef<typeof PopoverPrimitive.Portal>["container"];
  /** 仅用 Anchor 打开时的回焦入口；外部交互关闭时保留用户的新焦点。 */
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  /** 由内部多张独立卡片自行承担表面与阴影时使用。 */
  frameless?: boolean;
  /** 是否在弹层边缘渲染指向触发器的指示箭头。 */
  showArrow?: boolean;
};

export const PopoverContent = forwardRef<
  ElementRef<typeof PopoverPrimitive.Content>,
  PopoverContentProps
>(({ align = "center", className, collisionPadding = 12, container, fallbackFocusRef, forceMount, frameless = false, showArrow = false, sideOffset = 6, onEscapeKeyDown, onOpenAutoFocus, onCloseAutoFocus, onInteractOutside, children, ...props }, ref) => {
  const layer = useOverlayLayer();
  const blocked = useInteractionBlocked();
  const interactedOutside = useRef(false);
  if (blocked) return null;
  return <PopoverPrimitive.Portal container={container} forceMount={forceMount}>
    <PopoverPrimitive.Content
      ref={ref}
      align={align}
      collisionPadding={collisionPadding}
      forceMount={forceMount}
      sideOffset={sideOffset}
      onEscapeKeyDown={event => { event.stopPropagation(); onEscapeKeyDown?.(event); }}
      onOpenAutoFocus={event => { interactedOutside.current = false; onOpenAutoFocus?.(event); }}
      onInteractOutside={event => {
        onInteractOutside?.(event);
        if (!event.defaultPrevented) interactedOutside.current = true;
      }}
      onCloseAutoFocus={event => {
        onCloseAutoFocus?.(event);
        if (!fallbackFocusRef || event.defaultPrevented) return;
        event.preventDefault();
        if (!interactedOutside.current && fallbackFocusRef.current?.isConnected) fallbackFocusRef.current.focus();
      }}
      className={cn("max-w-[calc(100vw-1.5rem)] text-foreground outline-none origin-[var(--radix-popover-content-transform-origin)] data-[state=closed]:pointer-events-none motion-safe:data-[state=open]:animate-dialog-enter motion-safe:data-[state=closed]:animate-dialog-exit", !frameless && "rounded-2xl border border-border-overlay bg-surface-overlay p-2 shadow-popover", layer === "nested" ? "z-[140]" : "z-[120]", className)}
      data-slot="popover-content"
      {...props}
    >
      {children}
      {showArrow && (
        <PopoverPrimitive.Arrow asChild width={14} height={7}>
          <svg viewBox="0 0 14 7" aria-hidden="true" className="block -mt-px">
            <path d="M0 0 L7 7 L14 0" className="fill-surface-overlay stroke-border-overlay" strokeWidth="1" />
          </svg>
        </PopoverPrimitive.Arrow>
      )}
    </PopoverPrimitive.Content>
  </PopoverPrimitive.Portal>;
});
PopoverContent.displayName = PopoverPrimitive.Content.displayName;

export const SelectionPopoverContent = forwardRef<
  ElementRef<typeof PopoverPrimitive.Content>,
  PopoverContentProps
>(({ className, showArrow = false, children, ...props }, ref) => {
  if (showArrow) {
    return (
      <PopoverContent ref={ref} showArrow className={cn("overflow-visible p-0", className)} {...props}>
        <div className="shell-slim-scroll flex min-h-0 max-h-[var(--radix-popover-content-available-height)] flex-1 flex-col overflow-y-auto overscroll-contain rounded-2xl">
          {children}
        </div>
      </PopoverContent>
    );
  }
  return <PopoverContent ref={ref} className={cn("max-h-[var(--radix-popover-content-available-height)] overflow-y-auto overscroll-contain", className)} {...props}>{children}</PopoverContent>;
});
SelectionPopoverContent.displayName = "SelectionPopoverContent";
