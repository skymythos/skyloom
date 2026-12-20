import { useInteractionBlocked } from "./interaction-boundary";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { cva, type VariantProps } from "class-variance-authority";
import {
  forwardRef,
  useRef,
  type ComponentProps,
  type ComponentPropsWithoutRef,
  type ElementRef,
  type RefObject,
} from "react";
import { cn } from "../../lib/utils";
import { OverlayLayerProvider, useModalOverlay, useOverlayLayer } from "./overlay-layer-context";
import { ignoreToastInteraction } from "./toast-interaction";

export function Drawer({ modal = true, ...props }: ComponentProps<typeof DialogPrimitive.Root>) {
  const layer = useOverlayLayer();
  const parentModal = useModalOverlay();
  return <OverlayLayerProvider layer={layer} modal={parentModal || modal}><DialogPrimitive.Root modal={modal} {...props} /></OverlayLayerProvider>;
}

export const DrawerClose = DialogPrimitive.Close;
export const DrawerTitle = DialogPrimitive.Title;
export const DrawerDescription = DialogPrimitive.Description;

const drawerContentVariants = cva(
  "has-[[data-slot=global-assistant]]:max-w-[calc(100vw-var(--assistant-panel-width,28rem))] data-[state=closed]:pointer-events-none fixed z-[120] min-h-0 min-w-0 overflow-hidden border-border bg-background text-foreground shadow-popover outline-none",
  {
    variants: {
      side: {
        right: "motion-safe:data-[state=open]:animate-drawer-enter-right motion-safe:data-[state=closed]:animate-drawer-exit-right has-[[data-slot=global-assistant]]:right-[var(--assistant-panel-width,28rem)] inset-y-0 right-0 h-dvh border-l w-[min(38rem,92vw)]",
        left: "motion-safe:data-[state=open]:animate-drawer-enter-left motion-safe:data-[state=closed]:animate-drawer-exit-left inset-y-0 left-0 h-dvh border-r w-[min(38rem,92vw)]",
      },
    },
    defaultVariants: { side: "right" },
  },
);

export type DrawerContentProps = ComponentPropsWithoutRef<
  typeof DialogPrimitive.Content
> &
  VariantProps<typeof drawerContentVariants> & {
    fallbackFocusRef?: RefObject<HTMLElement | null>;
    forwardEscapeTo?: RefObject<HTMLElement | null>;
  };

export const DrawerContent = forwardRef<
  ElementRef<typeof DialogPrimitive.Content>,
  DrawerContentProps
>(
  (
    {
      className,
      side,
      onOpenAutoFocus,
      onCloseAutoFocus,
      onEscapeKeyDown,
      onPointerDownOutside,
      onInteractOutside,
      fallbackFocusRef,
      forwardEscapeTo,
      ...props
    },
    ref,
  ) => {
    const returnFocus = useRef<HTMLElement | null>(null);
    const blocked = useInteractionBlocked();
    if (blocked) return null;
    return (
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay
          className="fixed inset-0 z-[119] bg-overlay motion-safe:data-[state=open]:animate-overlay-enter motion-safe:data-[state=closed]:animate-overlay-exit"
          data-slot="drawer-overlay"
        />
        <DialogPrimitive.Content
          ref={ref}
          className={cn(drawerContentVariants({ side }), className)}
          data-slot="drawer-content"
          onOpenAutoFocus={(event) => {
            returnFocus.current =
              document.activeElement instanceof HTMLElement
                ? document.activeElement
                : null;
            onOpenAutoFocus?.(event);
          }}
          onCloseAutoFocus={(event) => {
            onCloseAutoFocus?.(event);
            const target = returnFocus.current?.isConnected
              ? returnFocus.current
              : fallbackFocusRef?.current;
            if (event.defaultPrevented || !target?.isConnected) return;
            event.preventDefault();
            target.focus();
          }}
          onEscapeKeyDown={(event) => {
            if (event.target instanceof Node && forwardEscapeTo?.current?.contains(event.target)) {
              event.preventDefault();
              return;
            }
            event.stopPropagation();
            onEscapeKeyDown?.(event);
          }}
          {...props}
          onPointerDownOutside={ignoreToastInteraction(onPointerDownOutside)}
          onInteractOutside={ignoreToastInteraction(onInteractOutside)}
        />
      </DialogPrimitive.Portal>
    );
  },
);
DrawerContent.displayName = DialogPrimitive.Content.displayName;
