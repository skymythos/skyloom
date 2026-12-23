import * as TabsPrimitive from "@radix-ui/react-tabs";
import { cva, type VariantProps } from "class-variance-authority";
import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { cn } from "../../lib/utils";

export const Tabs = TabsPrimitive.Root;

const tabsListVariants = cva(
  "inline-flex shrink-0 items-center text-muted-foreground",
  {
    variants: {
      variant: {
        segmented: "h-9 rounded-md bg-muted p-1",
        pills: "h-9 gap-1 bg-transparent",
        underline: "min-h-11 items-stretch gap-5 border-b border-border bg-transparent",
        workspace: "h-full min-h-12 items-stretch gap-0.5 bg-transparent @xs/workspace-tabs:gap-1 @md/workspace-tabs:gap-2",
        cards: "grid h-auto w-full items-stretch gap-2 bg-transparent",
        list: "flex h-auto flex-col items-stretch gap-0 bg-transparent",
      },
    },
    defaultVariants: { variant: "segmented" },
  },
);

export type TabsListProps = ComponentPropsWithoutRef<typeof TabsPrimitive.List> & VariantProps<typeof tabsListVariants>;

export const TabsList = forwardRef<ElementRef<typeof TabsPrimitive.List>, TabsListProps>(
  ({ className, variant, ...props }, ref) => (
    <TabsPrimitive.List
      ref={ref}
      className={cn(tabsListVariants({ variant }), className)}
      data-slot="tabs-list"
      data-variant={variant ?? "segmented"}
      {...props}
    />
  ),
);
TabsList.displayName = TabsPrimitive.List.displayName;

const tabsTriggerVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-2 whitespace-nowrap outline-none transition-[background-color,border-color,color,box-shadow] duration-150 focus-visible:ring-3 focus-visible:ring-focus-soft disabled:pointer-events-none disabled:opacity-50",
  {
    variants: {
      variant: {
        segmented: "h-7 rounded-sm border border-transparent px-3 text-sm font-medium hover:bg-surface-raised hover:text-console-action data-[state=active]:border-border data-[state=active]:bg-surface-raised data-[state=active]:font-semibold data-[state=active]:text-console-action data-[state=active]:shadow-sm",
        underline: "h-11 rounded-none border-b-2 border-transparent px-0.5 text-xs font-semibold text-muted-foreground hover:text-foreground data-[state=active]:border-console-action data-[state=active]:text-console-action",
        workspace: "h-full min-h-10 rounded-none border-b border-transparent bg-transparent px-1.5 text-xs font-medium text-muted-foreground hover:text-foreground data-[state=active]:border-console-action data-[state=active]:text-console-action focus-visible:ring-inset @xs/workspace-tabs:px-2 @md/workspace-tabs:px-3",
        card: "h-auto min-h-19 w-full justify-start rounded-xl border border-border bg-surface-raised p-4 text-left text-foreground hover:bg-surface-subtle data-[state=active]:border-border-strong data-[state=active]:bg-surface-selected",
        cardInverse: "h-auto min-h-19 w-full justify-start rounded-xl border border-border bg-surface-raised p-4 text-left text-foreground hover:bg-surface-subtle data-[state=active]:border-foreground data-[state=active]:bg-foreground data-[state=active]:text-background",
        list: "min-h-9 w-full justify-start rounded-none px-3 py-2 text-left text-xs text-muted-foreground hover:bg-surface-subtle hover:text-foreground data-[state=active]:bg-surface-selected data-[state=active]:font-semibold data-[state=active]:text-foreground focus-visible:ring-inset",
      },
    },
    defaultVariants: { variant: "segmented" },
  },
);

export type TabsTriggerProps = ComponentPropsWithoutRef<typeof TabsPrimitive.Trigger> & VariantProps<typeof tabsTriggerVariants>;

export const TabsTrigger = forwardRef<ElementRef<typeof TabsPrimitive.Trigger>, TabsTriggerProps>(
({ className, variant, ...props }, ref) => (
  <TabsPrimitive.Trigger
    ref={ref}
    className={cn(
      tabsTriggerVariants({ variant }),
      className,
    )}
    data-slot="tabs-trigger"
    data-variant={variant ?? "segmented"}
    {...props}
  />
));
TabsTrigger.displayName = TabsPrimitive.Trigger.displayName;

export const TabsContent = forwardRef<
  ElementRef<typeof TabsPrimitive.Content>,
  ComponentPropsWithoutRef<typeof TabsPrimitive.Content>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.Content ref={ref} className={cn("outline-none", className)} data-slot="tabs-content" {...props} />
));
TabsContent.displayName = TabsPrimitive.Content.displayName;
