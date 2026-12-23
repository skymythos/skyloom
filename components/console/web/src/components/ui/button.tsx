import { Slot } from "@radix-ui/react-slot";
import { cva, type VariantProps } from "class-variance-authority";
import { forwardRef, type ButtonHTMLAttributes } from "react";
import { cn } from "../../lib/utils";

/**
 * TDesign 1.18.5 官方按钮类名配方（对齐 `es/button/Button.js` 的 classNames 输出）。
 *
 * 这里刻意只使用 TDesign 的公开 class 层，不渲染 tdesign-react 的 Button 组件：
 * - 该组件在 `disabled` 时把标签切换成 `<div>`，会丢失按钮 role 与原生 disabled 语义；
 * - 它把 children 包进 `.t-button__text`，会破坏本组件对直接图标子节点的尺寸合同与 gap 布局；
 * - 它的 `type` 默认值是 `button`，而本仓库沿用原生 `<button>` 的 submit 默认行为；
 * - 它没有 asChild，而仓库里大量 `<Button asChild><Link/></Button>` 需要同一条类名配方。
 *
 * `.t-button` 本身是纯 class 驱动（inline-flex，不依赖 element 标签），所以 `<a>`/`<Link>` 直接复用同一配方。
 * 图标尺寸选择器保留原有合同：只有未显式声明尺寸的直接 lucide 图标才套主题尺寸。
 */
const buttonRecipe = cva(
  "t-button inline-flex min-w-0 shrink-0 items-center justify-center gap-1.5 leading-none whitespace-nowrap outline-none focus-visible:ring-3 focus-visible:ring-focus-soft disabled:cursor-not-allowed disabled:opacity-55 [&>svg.lucide]:shrink-0 [&>svg.lucide:not([class*='size-']):not([class*='_h-']):not([class^='h-']):not([class*='_w-']):not([class^='w-'])]:size-4",
  {
    variants: {
      variant: {
        default: "t-button--theme-primary t-button--variant-base [&:not(.t-is-disabled)]:bg-console-action-fill [&:not(.t-is-disabled)]:border-console-action-fill [&:not(.t-is-disabled)]:hover:bg-console-action-fill-hover [&:not(.t-is-disabled)]:hover:border-console-action-fill-hover [&:not(.t-is-disabled)]:active:bg-console-action-fill-active [&:not(.t-is-disabled)]:active:border-console-action-fill-active [&.t-is-disabled]:border-border [&.t-is-disabled]:bg-muted [&.t-is-disabled]:text-muted-foreground [&.t-is-disabled]:opacity-100 disabled:[&.t-is-disabled]:opacity-100",
        outline: "t-button--theme-default t-button--variant-outline aria-pressed:border-console-action aria-pressed:bg-surface-selected aria-pressed:text-console-action",
        secondary: "t-button--theme-default t-button--variant-outline",
        // 文字按钮沿用官方 text 变体，附加共享悬停反馈与激活态。
        ghost: "t-button--theme-default t-button--variant-text hover:bg-surface-hover aria-pressed:bg-surface-selected aria-pressed:text-console-action aria-pressed:ring-1 aria-pressed:ring-inset aria-pressed:ring-console-action/45 aria-pressed:hover:bg-surface-selected",
        "destructive-ghost": "t-button--theme-danger t-button--variant-text",
        // 文字中的链接：去掉 TDesign 的按钮内边距与圆角，保留下划线交互。
        link: "t-button--theme-default t-button--variant-text rounded-none p-0 underline-offset-4 hover:underline",
        file: "t-button--theme-default t-button--variant-text justify-start rounded-md bg-transparent text-muted-foreground hover:bg-muted hover:text-foreground aria-pressed:bg-muted aria-pressed:text-foreground aria-[current=page]:bg-muted aria-[current=page]:text-foreground",
        destructive: "t-button--theme-danger t-button--variant-base [&.t-is-disabled]:border-border [&.t-is-disabled]:bg-muted [&.t-is-disabled]:text-muted-foreground [&.t-is-disabled]:opacity-100 disabled:[&.t-is-disabled]:opacity-100",
      },
      size: {
        default: "t-size-m",
        sm: "t-size-s",
        /** 标签行里的次要操作，例如“插入引用”“编辑”。 */
        xs: "t-size-s h-6 min-h-6 gap-1 px-1.5 text-xs",
        icon: "t-size-m size-9 min-h-9 p-0",
        /** 文字中的行内链接：不占按钮高度和内边距，与周围文字对齐。通常与 variant="link" 一起使用。 */
        inline: "t-size-s h-auto min-h-0 p-0 text-sm",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
);

export type ButtonVariantProps = VariantProps<typeof buttonRecipe>;

/**
 * Shared button recipe for non-button elements (e.g. router `Link`) instead of copying classes.
 * Runs through `cn` so variant classes win over the base defaults exactly as they do inside `Button`.
 */
export function buttonVariants(props?: ButtonVariantProps) {
  return cn(buttonRecipe(props));
}

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & ButtonVariantProps & { asChild?: boolean };

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(({ className, variant, size, asChild = false, disabled, title, ...props }, ref) => {
  const Comp = asChild ? Slot : "button";
  const unavailable = disabled || props["aria-disabled"] === true || props["aria-disabled"] === "true";
  const wrapDisabledTitle = !asChild && Boolean(disabled && title);
  const hasTitleWrapper = !asChild && Boolean(title) && disabled !== undefined;
  const button = (
    <Comp
      ref={ref}
      className={cn(buttonVariants({ variant, size }), unavailable && "t-is-disabled", wrapDisabledTitle && "pointer-events-none", className)}
      data-slot="button"
      data-variant={variant ?? "default"}
      data-size={size ?? "default"}
      disabled={disabled}
      title={title}
      {...props}
    />
  );
  if (hasTitleWrapper) {
    return <span className={cn("inline-flex", wrapDisabledTitle && "cursor-not-allowed")} title={wrapDisabledTitle ? title : undefined}>{button}</span>;
  }
  return button;
});
Button.displayName = "Button";
