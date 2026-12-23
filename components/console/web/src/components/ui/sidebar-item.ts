import { cva } from "class-variance-authority";

/**
 * 外壳侧栏的导航项。留足纵向点击空间，使用正文字号中等字重和 16px 图标，
 * 未选中用次要色，选中用浅底色区分，不反色。尺寸取主题令牌。
 * 选中状态读取 aria-current="page" 或 data-active="true"。
 */
export const sidebarItemVariants = cva(
  "flex w-full min-w-0 shrink-0 items-center gap-2 rounded-md px-2 text-sm font-medium text-console-secondary outline-none transition-colors hover:bg-surface-hover hover:text-foreground focus-visible:ring-3 focus-visible:ring-focus-soft aria-[current=page]:bg-surface-selected aria-[current=page]:text-console-action data-[active=true]:bg-surface-selected data-[active=true]:text-console-action [&_svg]:size-4 [&_svg]:shrink-0",
  {
    variants: {
      layout: {
        single: "h-9",
        // 头像和两行文字需要独立的纵向留白，不能挤进单行菜单高度。
        multiline: "h-auto min-h-12 py-2",
      },
    },
    defaultVariants: { layout: "single" },
  },
);

/** 侧栏分组标题：小号次要色，不加粗、不大写。 */
export const sidebarSectionLabelClassName = "px-2 pb-2 text-xs font-medium text-muted-foreground";
