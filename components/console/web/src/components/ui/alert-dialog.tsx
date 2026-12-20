import { useInteractionBlocked } from "./interaction-boundary";
import * as AlertDialogPrimitive from "@radix-ui/react-alert-dialog";
import { useRef, type ReactNode, type RefObject } from "react";
import { AlertCircle } from "lucide-react";
import { Button } from "./button";
import { OverlayLayerProvider } from "./overlay-layer-context";

export interface AlertDialogProps {
  open: boolean;
  title: string;
  description: string;
  children?: ReactNode;
  cancelLabel: string;
  actionLabel: string;
  busy?: boolean;
  actionDisabled?: boolean;
  actionVariant?: "default" | "destructive";
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onAction: () => void;
}

export function AlertDialog({ open, title, description, children, cancelLabel, actionLabel, busy = false, actionDisabled = false, actionVariant = "destructive", fallbackFocusRef, onCancel, onAction }: AlertDialogProps) {
  const returnFocus = useRef<HTMLElement | null>(null);
  const wasOpen = useRef(false);
  if (open && !wasOpen.current) returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  wasOpen.current = open;
  const blocked = useInteractionBlocked();
  if (blocked) return null;
  return <OverlayLayerProvider layer="nested" modal><AlertDialogPrimitive.Root open={open} onOpenChange={next => { if (!next && !busy) onCancel(); }}>
    <AlertDialogPrimitive.Portal>
      <AlertDialogPrimitive.Overlay className="fixed inset-0 z-[129] bg-overlay" />
      <div className="pointer-events-none fixed inset-0 z-[130] grid place-items-center p-4">
        <AlertDialogPrimitive.Content
          aria-busy={busy || undefined}
          className="pointer-events-auto grid max-h-[calc(100dvh-3rem)] w-full max-w-lg grid-rows-[auto_minmax(0,1fr)_auto] overflow-hidden rounded-2xl border border-border-overlay bg-surface-overlay text-foreground shadow-popover"
          onEscapeKeyDown={event => { event.stopPropagation(); if (busy) event.preventDefault(); }}
          onCloseAutoFocus={event => {
            const target = returnFocus.current?.isConnected ? returnFocus.current : fallbackFocusRef?.current;
            if (target?.isConnected) { event.preventDefault(); target.focus(); }
          }}
        >
          <header className="flex items-center gap-2 px-6 pt-5 pb-0">
            {actionVariant === "destructive" && <AlertCircle className="size-5 shrink-0 text-destructive" aria-hidden="true" />}
            <AlertDialogPrimitive.Title className="text-base leading-snug font-semibold text-foreground">{title}</AlertDialogPrimitive.Title>
          </header>
          <div className="min-h-0 space-y-3 overflow-y-auto overscroll-contain px-6 pt-4 pb-1 text-sm">
            <AlertDialogPrimitive.Description className="text-xs leading-5 text-muted-foreground">{description}</AlertDialogPrimitive.Description>
            {children}
          </div>
          <footer className="flex items-center justify-end gap-2.5 px-6 pt-4 pb-5">
            <AlertDialogPrimitive.Cancel asChild><Button variant="outline" size="sm" disabled={busy}>{cancelLabel}</Button></AlertDialogPrimitive.Cancel>
            <AlertDialogPrimitive.Action asChild><Button variant={actionVariant} size="sm" disabled={busy || actionDisabled} onClick={event => { event.preventDefault(); onAction(); }}>{actionLabel}</Button></AlertDialogPrimitive.Action>
          </footer>
        </AlertDialogPrimitive.Content>
      </div>
    </AlertDialogPrimitive.Portal>
  </AlertDialogPrimitive.Root></OverlayLayerProvider>;
}
