import { cva, type VariantProps } from "class-variance-authority";
import type { HTMLAttributes } from "react";
import { cn } from "../../lib/utils";

const skeletonRecipe = cva("animate-pulse bg-muted motion-reduce:animate-none", {
  variants: {
    shape: {
      line: "h-4 w-full rounded-md",
      block: "h-24 w-full rounded-lg",
      circle: "size-10 rounded-full",
    },
  },
  defaultVariants: { shape: "line" },
});

export type SkeletonProps = HTMLAttributes<HTMLDivElement> & VariantProps<typeof skeletonRecipe>;

/** 加载占位。装饰性元素，对辅助技术隐藏；加载状态由外层 role="status" 说明。 */
export function Skeleton({ className, shape, ...props }: SkeletonProps) {
  return <div aria-hidden="true" className={cn(skeletonRecipe({ shape }), className)} data-slot="skeleton" data-shape={shape ?? "line"} {...props} />;
}
