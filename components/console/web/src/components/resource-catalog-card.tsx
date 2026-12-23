import type { ComponentProps, ReactNode } from "react";
import { Layers3, Plug, Sparkles, Workflow } from "lucide-react";
import { Link } from "react-router-dom";
import { cn } from "../lib/utils";

export type ResourceCardKind = "mcp" | "skill" | "flow" | "worknode";

const KIND_ICON_BOX: Record<ResourceCardKind, { className: string; Icon: typeof Plug }> = {
  mcp: { className: "bg-info-soft text-console-action", Icon: Plug },
  skill: { className: "bg-approval-soft text-approval", Icon: Sparkles },
  flow: { className: "bg-review-soft text-review", Icon: Workflow },
  worknode: { className: "bg-success-soft text-success", Icon: Layers3 },
};

/** 4 行 Subgrid 资源卡片容器：暗色下提供与画布分离的卡片表面，4 行跨同排卡片横向对齐。 */
export function ResourceCatalogCard({
  className,
  children,
  ...props
}: ComponentProps<"article">) {
  return (
    <article
      className={cn(
        "row-span-4 grid min-w-0 grid-rows-subgrid gap-2.5 rounded-xl border border-border-card bg-surface-card px-5 py-4 shadow-console-card transition-[background-color,border-color,box-shadow] duration-150 hover:border-border-card-hover hover:bg-surface-card-hover",
        className,
      )}
      {...props}
    >
      {children}
    </article>
  );
}

function ResourceKindIcon({ kind }: { kind: ResourceCardKind }) {
  const { className, Icon } = KIND_ICON_BOX[kind];
  return (
    <span className={cn("grid size-7 shrink-0 place-items-center rounded-lg", className)} aria-hidden="true">
      <Icon size={15} />
    </span>
  );
}

/** 第 1 行：类型图标 + 全宽独占单行名称（禁止右侧操作或徽标挤压导致名称折行）。 */
export function ResourceCardTitleRow({
  kind,
  title,
  href,
  linkState,
  linkAriaLabel,
}: {
  kind: ResourceCardKind;
  title: string;
  href: string;
  linkState?: ComponentProps<typeof Link>["state"];
  linkAriaLabel?: string;
}) {
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      <ResourceKindIcon kind={kind} />
      <h2 className="m-0 min-w-0 flex-1 text-sm leading-snug font-semibold text-foreground">
        <Link
          aria-label={linkAriaLabel}
          className="block min-w-0 truncate rounded-sm text-foreground underline-offset-4 outline-none transition-colors hover:text-console-action hover:underline focus-visible:ring-3 focus-visible:ring-focus-soft"
          state={linkState}
          title={title}
          to={href}
        >
          {title}
        </Link>
      </h2>
    </div>
  );
}

/** 第 2 行：范围与领域徽标行。 */
export function ResourceCardBadges({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={cn("flex min-w-0 flex-wrap items-center gap-1.5 self-start", className)}>{children}</div>;
}

/** 第 3 行：两行说明 + 单行领域摘要。 */
export function ResourceCardBody({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={cn("grid min-w-0 content-start gap-2", className)}>{children}</div>;
}

export function ResourceCardDescription({ className, children }: { className?: string; children: ReactNode }) {
  return <p className={cn("m-0 line-clamp-2 text-xs leading-5 text-console-secondary", className)}>{children}</p>;
}

/** 第 4 行：底部归属元信息（左）与操作按钮（右）。 */
export function ResourceCardFooter({
  meta,
  actions,
}: {
  meta: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-2 gap-y-1.5 border-t border-border-soft pt-2.5 text-2xs text-muted-foreground">
      <div className="flex min-w-40 flex-1 items-center gap-1.5 overflow-hidden">{meta}</div>
      {actions && <div className="ml-auto flex shrink-0 flex-wrap items-center gap-1">{actions}</div>}
    </div>
  );
}
