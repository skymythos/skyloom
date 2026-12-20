import * as ToggleGroupPrimitive from "@radix-ui/react-toggle-group";
import { cva, type VariantProps } from "class-variance-authority";
import { createContext, forwardRef, useContext, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { cn } from "../../lib/utils";

/**
 * 一组可以按下的按钮：single 只能按下一个（如上午、下午），multiple 可以按下多个（如星期）。
 * Radix 负责方向键移动焦点、aria-pressed 或 aria-checked；样式与 Tabs 的 segmented 一致。
 */
const toggleGroupVariants = cva("inline-flex shrink-0 items-center", {
  variants: {
    variant: {
      segmented: "h-9 gap-0.5 rounded-md bg-muted p-1",
      outline: "flex-wrap gap-1.5",
    },
  },
  defaultVariants: { variant: "segmented" },
});

const toggleGroupItemVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-1.5 whitespace-nowrap text-xs font-medium outline-none transition-[background-color,border-color,color,box-shadow] duration-150 focus-visible:ring-3 focus-visible:ring-focus-soft disabled:pointer-events-none disabled:opacity-50",
  {
    variants: {
      variant: {
        segmented: "h-7 rounded-sm border border-transparent px-3 text-muted-foreground hover:bg-surface-raised hover:text-console-action data-[state=on]:border-border data-[state=on]:bg-surface-raised data-[state=on]:font-semibold data-[state=on]:text-console-action data-[state=on]:shadow-sm",
        outline: "h-8 min-w-11 rounded-md border border-border bg-background px-3 text-muted-foreground hover:bg-surface-subtle hover:text-foreground data-[state=on]:border-console-action data-[state=on]:bg-accent-soft data-[state=on]:font-semibold data-[state=on]:text-console-action",
      },
    },
    defaultVariants: { variant: "segmented" },
  },
);

type Variant = VariantProps<typeof toggleGroupVariants>["variant"];
const VariantContext = createContext<Variant>("segmented");

export type ToggleGroupProps = ComponentPropsWithoutRef<typeof ToggleGroupPrimitive.Root> & VariantProps<typeof toggleGroupVariants>;

export const ToggleGroup = forwardRef<ElementRef<typeof ToggleGroupPrimitive.Root>, ToggleGroupProps>(({ className, variant, ...props }, ref) => (
  <VariantContext.Provider value={variant ?? "segmented"}>
    <ToggleGroupPrimitive.Root
      ref={ref}
      className={cn(toggleGroupVariants({ variant }), className)}
      data-slot="toggle-group"
      data-variant={variant ?? "segmented"}
      {...props}
    />
  </VariantContext.Provider>
));
ToggleGroup.displayName = ToggleGroupPrimitive.Root.displayName;

export const ToggleGroupItem = forwardRef<ElementRef<typeof ToggleGroupPrimitive.Item>, ComponentPropsWithoutRef<typeof ToggleGroupPrimitive.Item>>(({ className, ...props }, ref) => {
  const variant = useContext(VariantContext);
  return <ToggleGroupPrimitive.Item ref={ref} className={cn(toggleGroupItemVariants({ variant }), className)} data-slot="toggle-group-item" {...props} />;
});
ToggleGroupItem.displayName = ToggleGroupPrimitive.Item.displayName;
