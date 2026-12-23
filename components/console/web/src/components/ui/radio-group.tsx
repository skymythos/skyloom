import * as RadioGroupPrimitive from "@radix-ui/react-radio-group";
import { Circle, Check } from "lucide-react";
import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { cn } from "../../lib/utils";

export const RadioGroup = forwardRef<
  ElementRef<typeof RadioGroupPrimitive.Root>,
  ComponentPropsWithoutRef<typeof RadioGroupPrimitive.Root>
>(({ className, ...props }, ref) => <RadioGroupPrimitive.Root ref={ref} className={cn("grid gap-2", className)} data-slot="radio-group" {...props} />);
RadioGroup.displayName = RadioGroupPrimitive.Root.displayName;

export const RadioGroupItem = forwardRef<
  ElementRef<typeof RadioGroupPrimitive.Item>,
  ComponentPropsWithoutRef<typeof RadioGroupPrimitive.Item>
>(({ className, ...props }, ref) => (
  <RadioGroupPrimitive.Item ref={ref} className={cn("grid size-4 shrink-0 place-items-center rounded-full border border-border bg-background text-accent-foreground outline-none transition-colors focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-focus-soft disabled:cursor-not-allowed disabled:opacity-50 data-[state=checked]:border-console-action-fill data-[state=checked]:bg-console-action-fill data-[state=checked]:text-accent-foreground", className)} data-slot="radio-item" {...props}>
    <RadioGroupPrimitive.Indicator className="grid place-items-center" data-slot="radio-indicator">
      <Circle className="size-2" fill="currentColor" strokeWidth={0} />
    </RadioGroupPrimitive.Indicator>
  </RadioGroupPrimitive.Item>
));
RadioGroupItem.displayName = RadioGroupPrimitive.Item.displayName;

export const RadioGroupChoice = forwardRef<ElementRef<typeof RadioGroupPrimitive.Item>, ComponentPropsWithoutRef<typeof RadioGroupPrimitive.Item> & { reserveIndicatorSpace?: boolean }>(({ className, children, reserveIndicatorSpace, ...props }, ref) => (
  <RadioGroupPrimitive.Item ref={ref} data-slot="radio-choice" className={cn("flex min-h-8 min-w-0 items-center justify-between gap-3 rounded-md px-2 py-1.5 text-left text-xs outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-focus-soft disabled:opacity-50 data-[state=checked]:bg-surface-selected data-[state=checked]:font-medium data-[state=checked]:text-console-action", className)} {...props}>
    <span className="min-w-0 truncate">{children}</span>
    <RadioGroupPrimitive.Indicator forceMount={reserveIndicatorSpace || undefined} aria-hidden="true" className="data-[state=unchecked]:invisible">
      <Check className="size-3.5 shrink-0" />
    </RadioGroupPrimitive.Indicator>
  </RadioGroupPrimitive.Item>
));
RadioGroupChoice.displayName = "RadioGroupChoice";
