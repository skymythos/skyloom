import * as CheckboxPrimitive from "@radix-ui/react-checkbox";
import { Check, Minus } from "lucide-react";
import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { cn } from "../../lib/utils";

export const Checkbox = forwardRef<
  ElementRef<typeof CheckboxPrimitive.Root>,
  ComponentPropsWithoutRef<typeof CheckboxPrimitive.Root>
>(
  ({ className, ...props }, ref) => (
    <CheckboxPrimitive.Root
      ref={ref}
      className={cn("grid size-5 shrink-0 cursor-pointer place-items-center rounded border border-border-strong bg-background text-accent-foreground outline-none transition-[border-color,box-shadow,background-color] duration-150 focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-focus-soft disabled:cursor-not-allowed disabled:opacity-50 data-[state=checked]:border-console-action-fill data-[state=checked]:bg-console-action-fill data-[state=indeterminate]:border-console-action-fill data-[state=indeterminate]:bg-console-action-fill", className)}
      data-slot="checkbox"
      {...props}
    >
      <CheckboxPrimitive.Indicator className="group/checkbox-indicator" data-slot="checkbox-indicator">
        <Check aria-hidden="true" className="size-3.5 group-data-[state=indeterminate]/checkbox-indicator:hidden" strokeWidth={3} />
        <Minus aria-hidden="true" className="hidden size-3.5 group-data-[state=indeterminate]/checkbox-indicator:block" strokeWidth={3} />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  ),
);
Checkbox.displayName = "Checkbox";
