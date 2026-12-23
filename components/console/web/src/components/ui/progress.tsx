import { cva, type VariantProps } from "class-variance-authority";
import type { ComponentProps } from "react";
import { cn } from "../../lib/utils";

const progressVariants = cva(
  "w-full appearance-none overflow-hidden rounded-full border-0 bg-muted [&::-webkit-progress-bar]:rounded-full [&::-webkit-progress-bar]:bg-muted [&::-webkit-progress-value]:rounded-full [&::-webkit-progress-value]:transition-[inline-size] [&::-webkit-progress-value]:duration-200 [&::-moz-progress-bar]:rounded-full [&::-moz-progress-bar]:transition-[inline-size] [&::-moz-progress-bar]:duration-200",
  {
    variants: {
      size: {
        sm: "h-1",
        default: "h-1.5",
        md: "h-2",
      },
      tone: {
        default: "accent-console-action-fill [&::-webkit-progress-value]:bg-console-action-fill [&::-moz-progress-bar]:bg-console-action-fill",
        success: "accent-success [&::-webkit-progress-value]:bg-success [&::-moz-progress-bar]:bg-success",
        warning: "accent-warning [&::-webkit-progress-value]:bg-warning [&::-moz-progress-bar]:bg-warning",
        danger: "accent-destructive [&::-webkit-progress-value]:bg-destructive [&::-moz-progress-bar]:bg-destructive",
        muted: "accent-muted-foreground [&::-webkit-progress-value]:bg-muted-foreground/50 [&::-moz-progress-bar]:bg-muted-foreground/50",
      },
    },
    defaultVariants: {
      size: "default",
      tone: "default",
    },
  },
);

export type ProgressProps = ComponentProps<"progress"> & VariantProps<typeof progressVariants>;

/** 不传 value 时保留原生不确定进度语义，不用估算值伪装实际完成度。 */
export function Progress({ className, size, tone, ...props }: ProgressProps) {
  return <progress className={cn(progressVariants({ size, tone }), className)} data-slot="progress" data-tone={tone ?? "default"} {...props} />;
}
