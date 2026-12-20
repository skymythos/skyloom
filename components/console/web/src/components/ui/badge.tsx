import type { HTMLAttributes } from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { cn } from "../../lib/utils";

const badgeVariants = cva("inline-flex min-h-5 items-center gap-1 rounded-full border px-2 py-0.5 text-xs leading-none font-semibold", {
  variants: {
    tone: {
      default: "border-border bg-surface-subtle text-console-secondary",
      destructive: "border-transparent bg-destructive-soft text-destructive",
      success: "border-transparent bg-success-soft text-success",
      warning: "border-transparent bg-warning-soft text-warning",
      approval: "border-transparent bg-approval-soft text-approval",
      review: "border-transparent bg-review-soft text-review",
      info: "border-transparent bg-info-soft text-info",
      assistant: "border-transparent bg-context-assistant/10 text-context-assistant",
      muted: "border-transparent bg-muted text-muted-foreground",
      inverse: "border-transparent bg-foreground text-background",
    },
  },
  defaultVariants: { tone: "default" },
});

export function Badge({ className, tone, ...props }: HTMLAttributes<HTMLSpanElement> & VariantProps<typeof badgeVariants>) {
  return <span className={cn(badgeVariants({ tone }), className)} data-slot="badge" data-tone={tone ?? "default"} {...props} />;
}
