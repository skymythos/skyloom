import { cva, type VariantProps } from "class-variance-authority";
import type { HTMLAttributes } from "react";
import { cn } from "../../lib/utils";

const alertRecipe = cva(
  "relative grid w-full min-w-0 grid-cols-[0_minmax(0,1fr)_auto] items-start gap-y-0.5 rounded-lg border px-4 py-3 text-sm has-[>svg]:grid-cols-[1rem_minmax(0,1fr)_auto] has-[>svg]:gap-x-3 [&>svg]:col-start-1 [&>svg]:row-span-2 [&>svg]:row-start-1 [&>svg]:mt-0.5 [&>svg]:size-4 [&>svg]:text-current",
  {
    variants: {
      variant: {
        default: "border-border bg-surface-raised text-foreground",
        destructive: "border-destructive/40 bg-destructive-soft text-destructive",
        warning: "border-warning/50 bg-warning-soft text-foreground [&>svg]:text-warning",
      },
    },
    defaultVariants: { variant: "default" },
  },
);

export type AlertProps = HTMLAttributes<HTMLDivElement> & VariantProps<typeof alertRecipe>;

/**
 * 行内提示。只有 destructive 使用 role="alert"，屏幕阅读器立即读出；
 * default 与 warning 使用 role="status"（polite），例如后台刷新失败，不打断正在朗读的内容。
 */
export function Alert({ className, variant, role, ...props }: AlertProps) {
  const resolved = variant ?? "default";
  return <div role={role ?? (resolved === "destructive" ? "alert" : "status")} className={cn(alertRecipe({ variant }), className)} data-slot="alert" data-variant={resolved} {...props} />;
}

export function AlertTitle({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("col-start-2 min-w-0 font-semibold break-words", className)} data-slot="alert-title" {...props} />;
}

export function AlertDescription({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("col-start-2 min-w-0 text-sm break-words text-muted-foreground", className)} data-slot="alert-description" {...props} />;
}

/** 操作槽：放“重试”等按钮，固定在右侧并与文字垂直居中。 */
export function AlertAction({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("col-start-3 row-span-2 row-start-1 ml-4 flex items-center gap-2 self-center", className)} data-slot="alert-action" {...props} />;
}
