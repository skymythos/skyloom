import * as SliderPrimitive from "@radix-ui/react-slider";
import { cva, type VariantProps } from "class-variance-authority";
import { forwardRef, useState, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { cn } from "../../lib/utils";

const sliderRecipe = cva("relative flex w-full touch-none select-none items-center data-[disabled]:opacity-50 data-[orientation=vertical]:flex-col", {
  variants: { variant: { default: "h-6 data-[orientation=vertical]:h-full data-[orientation=vertical]:w-6", pill: "h-8 data-[orientation=vertical]:h-full data-[orientation=vertical]:w-8" } },
  defaultVariants: { variant: "default" },
});
const trackRecipe = cva("relative grow overflow-hidden rounded-full bg-muted", {
  variants: { variant: { default: "h-2 w-full data-[orientation=vertical]:h-full data-[orientation=vertical]:w-2", pill: "h-7 w-full data-[orientation=vertical]:h-full data-[orientation=vertical]:w-7" } },
  defaultVariants: { variant: "default" },
});
const thumbRecipe = cva("block shrink-0 rounded-full border border-border bg-background shadow-sm outline-none focus-visible:ring-3 focus-visible:ring-focus-soft data-[disabled]:cursor-not-allowed", {
  variants: { variant: { default: "size-4", pill: "size-7" } }, defaultVariants: { variant: "default" },
});
const marksRecipe = cva("pointer-events-none absolute flex items-center justify-between", {
  variants: { orientation: { horizontal: "inset-y-0", vertical: "inset-x-0 flex-col-reverse" }, variant: { default: "", pill: "" } },
  compoundVariants: [
    { orientation: "horizontal", variant: "default", className: "inset-x-2" },
    { orientation: "horizontal", variant: "pill", className: "inset-x-3.5" },
    { orientation: "vertical", variant: "default", className: "inset-y-2" },
    { orientation: "vertical", variant: "pill", className: "inset-y-3.5" },
  ], defaultVariants: { orientation: "horizontal", variant: "default" },
});

export type SliderProps = ComponentPropsWithoutRef<typeof SliderPrimitive.Root> & VariantProps<typeof sliderRecipe> & { marks?: boolean };

/** Radix owns pointer input, step snapping, keyboard navigation and focus. */
export const Slider = forwardRef<ElementRef<typeof SliderPrimitive.Root>, SliderProps>(({
  className, variant, marks = false, value, defaultValue = [0], min = 0, max = 100, step = 1,
  orientation = "horizontal", onValueChange, "aria-label": label, "aria-describedby": describedBy,
  "aria-valuetext": valueText, ...props
}, ref) => {
  const [uncontrolled, setUncontrolled] = useState(defaultValue);
  const values = value ?? uncontrolled;
  const ticks = marks && step > 0 && max > min ? Array.from({ length: Math.floor((max - min) / step) + 1 }, (_, index) => min + index * step) : [];
  const change = (next: number[]) => { if (value === undefined) setUncontrolled(next); onValueChange?.(next); };
  return <SliderPrimitive.Root ref={ref} className={cn(sliderRecipe({ variant }), className)} data-slot="slider" data-variant={variant ?? "default"}
    value={value} defaultValue={defaultValue} min={min} max={max} step={step} orientation={orientation} onValueChange={change} {...props}>
    <SliderPrimitive.Track className={trackRecipe({ variant })} data-slot="slider-track">
      <SliderPrimitive.Range className="absolute h-full bg-console-action-fill data-[orientation=vertical]:w-full" data-slot="slider-range" />
    </SliderPrimitive.Track>
    {ticks.length > 0 && <span aria-hidden="true" className={marksRecipe({ variant, orientation })}>
      {ticks.map(tick => <span key={tick} data-slot="slider-mark" className={cn("size-1 rounded-full", tick <= values[0] ? "bg-background/70" : "bg-muted-foreground/40")} />)}
    </span>}
    {values.map((_, index) => <SliderPrimitive.Thumb key={index} data-slot="slider-thumb" className={thumbRecipe({ variant })}
      aria-label={values.length > 1 && label ? `${label} ${index + 1}` : label} aria-describedby={describedBy} aria-valuetext={valueText} />)}
  </SliderPrimitive.Root>;
});
Slider.displayName = "Slider";
