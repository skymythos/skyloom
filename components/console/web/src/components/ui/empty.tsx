import { cva, type VariantProps } from "class-variance-authority";
import type { HTMLAttributes } from "react";
import { AssistantAvatar, type AgentAvatarState } from "../agent-avatar";
import { cn } from "../../lib/utils";

export function Empty({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("flex min-h-18 min-w-0 flex-1 flex-col items-center justify-center gap-5 p-8 text-center text-balance", className)} data-slot="empty" {...props} />;
}

export function EmptyHeader({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("flex max-w-sm flex-col items-center gap-2 text-center", className)} data-slot="empty-header" {...props} />;
}

const emptyMediaRecipe = cva("mb-1 flex shrink-0 items-center justify-center [&_svg]:pointer-events-none [&_svg]:shrink-0", {
  variants: {
    variant: {
      default: "bg-transparent",
      icon: "size-10 rounded-lg bg-muted text-foreground [&_svg:not([class*='size-'])]:size-5",
      // 整页空状态与首次加载失败：圆形 surface-subtle 底，内放 Cloudee 助手头像。
      avatar: "size-14 rounded-full bg-surface-subtle",
    },
  },
  defaultVariants: { variant: "default" },
});

export type EmptyMediaProps = HTMLAttributes<HTMLDivElement> & VariantProps<typeof emptyMediaRecipe>;

export function EmptyMedia({ className, variant, ...props }: EmptyMediaProps) {
  return <div className={cn(emptyMediaRecipe({ variant }), className)} data-slot="empty-media" data-variant={variant ?? "default"} {...props} />;
}

/** 整页空状态用 idle，首次加载失败用 error。头像本身装饰性，标题说明状态。 */
export function EmptyAvatar({ state = "idle", className }: { state?: Extract<AgentAvatarState, "idle" | "error">; className?: string }) {
  return <EmptyMedia variant="avatar" className={className}><AssistantAvatar state={state} size={36} /></EmptyMedia>;
}

export function EmptyTitle({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("text-base font-semibold tracking-tight text-foreground", className)} data-slot="empty-title" {...props} />;
}

export function EmptyDescription({ className, ...props }: HTMLAttributes<HTMLParagraphElement>) {
  return <p className={cn("text-sm leading-6 text-muted-foreground", className)} data-slot="empty-description" {...props} />;
}

export function EmptyContent({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("flex max-w-sm min-w-0 flex-col items-center gap-3 text-sm", className)} data-slot="empty-content" {...props} />;
}
