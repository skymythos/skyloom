import { useState, type ComponentProps, type ReactNode } from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { ChevronDown, ChevronLeft, Search } from "lucide-react";
import { Link } from "react-router-dom";
import { cn } from "../../lib/utils";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../ui/disclosure";
import { Input } from "../ui/input";
import { PageHeaderGuideToggle, useHasPageHeaderGuide } from "../user-guide/user-guide-provider";

/**
 * Console 页面框架。基准是能力市场列表页：
 * catalog 用于列表、详情和配置页；workbench 用于需要撑满高度的编辑器，底部不留白。
 * 对话、画布等全出血页面不使用 PageFrame。
 */
const pageFrameVariants = cva("w-full min-w-0 px-7 xl:px-10", {
  variants: {
    variant: {
      catalog: "py-6 pb-14",
      workbench: "flex h-full min-h-0 flex-col pt-6",
      "workbench-bleed": "flex h-full min-h-0 flex-col px-0 pt-0 xl:px-0",
    },
  },
  defaultVariants: { variant: "catalog" },
});

type PageFrameProps = ComponentProps<"div"> & VariantProps<typeof pageFrameVariants> & { column?: "settings" };

export function PageFrame({ variant = "catalog", column, className, children, ...props }: PageFrameProps) {
  const isWorkbench = variant === "workbench" || variant === "workbench-bleed";
  return <div data-slot="page-frame" data-variant={variant} className={cn(pageFrameVariants({ variant }), "@container", className)} {...props}>
    {column ? <PageColumn variant={column} className={isWorkbench ? "flex h-full min-h-0 flex-col" : undefined}>{children}</PageColumn> : children}
  </div>;
}

const myAiPageFrameVariants = cva("mx-auto", {
  variants: { width: { detail: "max-w-6xl", catalog: "max-w-400" } },
  defaultVariants: { width: "detail" },
});

/** 我的 AI 共用居中轨道；员工市场使用更宽的目录，表单保留内部阅读宽度。 */
export function MyAiPageFrame({ width, className, ...props }: Omit<PageFrameProps, "column"> & VariantProps<typeof myAiPageFrameVariants>) {
  return <PageFrame {...props} className={cn(myAiPageFrameVariants({ width }), className)} />;
}

/** 市场页沿用 Settings 的居中内容轨道，工作台仍保留高度与局部滚动。 */
export function MarketplacePageFrame(props: Omit<PageFrameProps, "column">) {
  return <PageFrame {...props} column="settings" />;
}

/**
 * 配置和表单页的居中内容列：默认最宽 56rem，页头与正文同宽。
 * settings 为设置目录提供最宽 90rem 的画布，字段按内容另行限宽。
 * with-navigation 为独立初始化流程容纳步骤栏与表单，整体最宽 72rem；PageFrame 仍铺满。
 */
const pageColumnVariants = cva("mx-auto grid w-full min-w-0 grid-cols-1 content-start", {
  variants: { variant: { form: "max-w-4xl", settings: "max-w-360", "with-navigation": "max-w-6xl grid-cols-[15rem_minmax(0,1fr)] gap-8" } },
  defaultVariants: { variant: "form" },
});

export function PageColumn({ variant = "form", className, ...props }: ComponentProps<"div"> & VariantProps<typeof pageColumnVariants>) {
  return <div data-slot="page-column" data-variant={variant} className={cn(pageColumnVariants({ variant }), className)} {...props} />;
}

/** 返回链接放在面包屑的位置。 */
export function PageBackLink({ to, onClick, children }: { to: string; onClick?: ComponentProps<typeof Link>["onClick"]; children: ReactNode }) {
  return (
    <Link data-slot="page-back" data-focus-fallback="" to={to} onClick={onClick} className="inline-flex w-fit items-center gap-1 rounded-sm text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-focus-soft">
      <ChevronLeft className="size-3.5" aria-hidden="true" />
      {children}
    </Link>
  );
}

/**
 * 页头：面包屑或返回链接 12px，标题 h1 20px，描述和元信息 12px 次要色，操作在右侧。
 * children 与 actions 等价，保留给旧的调用方式。
 */
export function PageHeader({ breadcrumb, back, title, description, meta, actions, children, layout = "inline" }: {
  breadcrumb?: ReactNode;
  back?: { label: ReactNode; to: string; onClick?: ComponentProps<typeof Link>["onClick"] };
  title: ReactNode;
  description?: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
  layout?: "inline" | "description-below";
}) {
  const trailing = actions ?? children;
  const showGuide = useHasPageHeaderGuide();
  const hasActions = Boolean(trailing) || showGuide;
  const descriptionBelow = layout === "description-below";
  return (
    <header data-slot="page-header" className={cn("flex min-w-0 flex-wrap justify-between pb-5", descriptionBelow ? "items-center gap-x-4 gap-y-2.5" : "items-center gap-4")}>
      <div className={descriptionBelow ? "contents" : "min-w-0 flex-1"}>
        {back ? <div className={descriptionBelow ? "w-full" : "mb-2"}><PageBackLink to={back.to} onClick={back.onClick}>{back.label}</PageBackLink></div> : breadcrumb && <div data-slot="page-breadcrumb" className={cn(descriptionBelow ? "w-full" : "mb-2", "text-xs text-muted-foreground")}>{breadcrumb}</div>}
        <h1 className={cn("m-0 flex min-w-0 flex-wrap items-center gap-2 text-xl font-semibold text-foreground", descriptionBelow && "flex-1 basis-64")}>{title}</h1>
        {description && <p data-slot="page-description" className={cn("text-xs leading-5 text-muted-foreground", descriptionBelow ? "order-3 w-full break-words" : "mt-2 max-w-3xl")}>{description}</p>}
        {meta && <div data-slot="page-meta" className={cn("flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground", descriptionBelow ? "order-4 w-full" : "mt-2")}>{meta}</div>}
      </div>
      {hasActions && <div data-slot="page-actions" className={cn("flex flex-wrap items-center gap-2", descriptionBelow ? "order-2 min-w-0" : "min-w-0 max-w-full")}>{trailing}{showGuide && <PageHeaderGuideToggle />}</div>}
    </header>
  );
}

/** 列表工具栏：搜索在左，筛选随后，排序等用 ml-auto 放到右侧。 */
export function PageToolbar({ className, ...props }: ComponentProps<"div">) {
  return <div data-slot="page-toolbar" className={cn("flex flex-wrap items-center gap-2 py-3", className)} {...props} />;
}

export function PageSearch({ label, className, ...props }: Omit<ComponentProps<"input">, "aria-label"> & { label: string }) {
  return (
    <label data-slot="page-search" className={cn("relative w-72 min-w-0", className)}>
      <Search className="pointer-events-none absolute top-1/2 left-3 z-10 size-3.5 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
      <Input aria-label={label} className="pl-9 text-xs" {...props} />
    </label>
  );
}

/** 列表结果数，放在工具栏下方。 */
export function PageCount({ children }: { children: ReactNode }) {
  return <p data-slot="page-count" className="pb-3 text-xs text-muted-foreground">{children}</p>;
}

/** 列表的加载、空和错误状态。无外框通栏横线，使用留白分隔区域；分区内使用 compact。 */
export function PageState({ kind, title, description, action, size = "default" }: { kind: "loading" | "empty" | "error"; title: ReactNode; description?: ReactNode; action?: ReactNode; size?: "default" | "compact" }) {
  const spacing = size === "compact" ? "py-8" : "py-16";
  if (kind === "loading") return <p data-slot="page-state" data-kind={kind} data-size={size} role="status" className={cn(spacing, "text-center text-sm text-muted-foreground")}>{title}</p>;
  return (
    <div data-slot="page-state" data-kind={kind} data-size={size} role={kind === "error" ? "alert" : "status"} className={cn("grid justify-items-center gap-2 px-6 text-center", spacing)}>
      <strong className={cn("text-sm font-semibold", kind === "error" && "text-destructive")}>{title}</strong>
      {description && <span className="max-w-xl text-xs text-muted-foreground">{description}</span>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  );
}

/**
 * 详情和配置页的分区：顶部细线分隔，标题 14px，不加圆角卡片。
 * 卡片只用于网格中的叶子资源，不嵌套在分区里。
 * 已有页签等边界时用 plain，通过间距组织内容，避免叠加分割线。
 */
const pageSectionVariants = cva("@container min-w-0", {
  variants: { variant: { separated: "border-t border-border pt-5", plain: "" } },
  defaultVariants: { variant: "separated" },
});

export function PageSection({ title, titleAside, sectionId, description, actions, variant, className, children }: { title?: ReactNode; titleAside?: ReactNode; sectionId?: string; description?: ReactNode; actions?: ReactNode; className?: string; children: ReactNode } & VariantProps<typeof pageSectionVariants>) {
  return (
    <section data-slot="page-section" data-section-id={sectionId} data-variant={variant ?? "separated"} className={cn(pageSectionVariants({ variant }), className)}>
      {(title || titleAside || actions) && (
        <div className="mb-3 flex min-h-8 flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            {(title || titleAside) && (
              <div className="flex flex-wrap items-center gap-1.5">
                {title && <h2 className="text-sm font-semibold text-foreground">{title}</h2>}
                {titleAside}
              </div>
            )}
            {description && <p className="mt-1 text-xs text-muted-foreground">{description}</p>}
          </div>
          {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
        </div>
      )}
      {children}
    </section>
  );
}

/** 分区内的字段行：标签 140px，正文使用主题 text-sm；plain 不画行线，容器变窄时标签移到上方。 */
const pageFieldVariants = cva("grid grid-cols-1 gap-2 py-3 @lg:grid-cols-[140px_minmax(0,1fr)] @lg:gap-4", {
  variants: { variant: { separated: "border-b border-border last:border-b-0", plain: "" } },
  defaultVariants: { variant: "separated" },
});

export function PageField({ label, htmlFor, variant, alignTop = false, children }: { label: ReactNode; htmlFor?: string; alignTop?: boolean; children: ReactNode } & VariantProps<typeof pageFieldVariants>) {
  return (
    <div data-slot="page-field" data-variant={variant ?? "separated"} className={cn(pageFieldVariants({ variant }), alignTop ? "@lg:items-start" : "@lg:items-center")}>
      <label htmlFor={htmlFor} className={cn("text-xs text-muted-foreground", alignTop && "@lg:pt-2.5")}>{label}</label>
      <div data-slot="page-field-value" className="min-w-0 text-sm">{children}</div>
    </div>
  );
}

/**
 * 表单字段：标签在上，控件居中，说明在下。字段之间按间距分组，不画分隔线。
 * aside 放在标签行右侧，用于“插入引用”“编辑”这类次要操作。
 */
export function PageFormField({ label, htmlFor, hint, aside, className, children }: { label: ReactNode; htmlFor?: string; hint?: ReactNode; aside?: ReactNode; className?: string; children: ReactNode }) {
  return (
    <div data-slot="page-form-field" className={cn("grid min-w-0 content-start gap-1.5", className)}>
      <div className="flex min-h-6 items-center justify-between gap-2">
        <label htmlFor={htmlFor} className="text-xs font-medium text-foreground">{label}</label>
        {aside && <div className="flex shrink-0 items-center gap-1">{aside}</div>}
      </div>
      {children}
      {hint && <div className="text-xs leading-5 text-muted-foreground">{hint}</div>}
    </div>
  );
}

/** 分区里的一组字段：纵向排列；columns 为 2 或 3 时在容器足够宽时并排。 */
const pageFormGridVariants = cva("grid min-w-0 gap-x-6 gap-y-5", {
  variants: { columns: { 1: "", 2: "@xl:grid-cols-2", 3: "@xl:grid-cols-3" } },
});

export function PageFormGrid({ columns, className, ...props }: ComponentProps<"div"> & VariantProps<typeof pageFormGridVariants>) {
  return <div data-slot="page-form-grid" className={cn(pageFormGridVariants({ columns }), className)} {...props} />;
}

/**
 * 可以折叠的分区：和 PageSection 一样用顶部细线分隔，默认收起。summary 在收起时显示在标题右侧。
 * forceOpen 为真时保持展开，用于分区里有需要处理的问题。
 */
export function PageDisclosureSection({ title, sectionId, summary, defaultOpen = false, forceOpen = false, children }: { title: ReactNode; sectionId?: string; summary?: ReactNode; defaultOpen?: boolean; forceOpen?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(() => defaultOpen || forceOpen);
  if (forceOpen && !open) setOpen(true);
  return (
    <DisclosureRoot asChild open={open || forceOpen} onOpenChange={setOpen}>
      <section data-slot="page-section" data-section-id={sectionId} className="group @container min-w-0 border-t border-border pt-5">
        <h2 className="m-0 text-sm">
          <DisclosureTrigger className="flex min-h-8 w-full cursor-pointer items-center justify-between gap-3 rounded-sm text-left outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">
            <span className="font-semibold text-foreground">{title}</span>
            <span className="flex min-w-0 items-center gap-2 text-xs font-normal text-muted-foreground">
              {summary && <span className="truncate">{summary}</span>}
              <ChevronDown className="size-4 shrink-0 transition-transform duration-150 group-data-[state=open]:rotate-180" aria-hidden="true" />
            </span>
          </DisclosureTrigger>
        </h2>
        <DisclosureContent className="pt-3">{children}</DisclosureContent>
      </section>
    </DisclosureRoot>
  );
}
