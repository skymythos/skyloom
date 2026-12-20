import { useInteractionBlocked } from "./interaction-boundary";
import * as TooltipPrimitive from "@radix-ui/react-tooltip";
import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { cn } from "../../lib/utils";

export const TooltipProvider = TooltipPrimitive.Provider;
export const Tooltip = TooltipPrimitive.Root;
export const TooltipTrigger = TooltipPrimitive.Trigger;

export const TooltipContent = forwardRef<
  ElementRef<typeof TooltipPrimitive.Content>,
  ComponentPropsWithoutRef<typeof TooltipPrimitive.Content>
>(({ className, collisionPadding = 12, sideOffset = 8, ...props }, ref) => {
  const blocked = useInteractionBlocked();
  if (blocked) return null;
  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Content
        ref={ref}
        collisionPadding={collisionPadding}
        sideOffset={sideOffset}
        className={cn(
          "z-[140] max-w-[min(220px,calc(100vw-1.5rem))] rounded-md border border-border bg-surface-raised px-2.5 py-2 text-foreground shadow-popover outline-none transition-[opacity,transform] duration-150 data-[state=closed]:-translate-y-0.75 data-[state=closed]:opacity-0 data-[state=delayed-open]:translate-y-0 data-[state=delayed-open]:opacity-100 data-[state=instant-open]:translate-y-0 data-[state=instant-open]:opacity-100",
          className,
        )}
        data-slot="tooltip-content"
        {...props}
      />
    </TooltipPrimitive.Portal>
  );
});
TooltipContent.displayName = TooltipPrimitive.Content.displayName;
