import type { ReactNode } from "react";
import { cn } from "../lib/utils";

/** 正文直接可读；仅在有助于区分条目时显示范围和状态。 */
export function MemoryEntryCard({
  id,
  title,
  scope,
  status,
  selected,
  actions,
  children,
}: {
  selected?: boolean;
  id: string;
  title: string;
  scope?: string;
  status?: string;
  actions?: ReactNode;
  children: ReactNode;
}) {
  return (
    <article
      data-memory-id={id}
      tabIndex={selected ? -1 : undefined}
      className={cn(
        "min-w-0 border-b border-border py-3",
        selected && "bg-primary/5 ring-2 ring-primary/40",
      )}
    >
      <div className="flex flex-wrap items-center gap-3">
        <h3 className="min-w-0 flex-1 break-words text-sm font-semibold">
          {title}
        </h3>
        {(scope || status) && <span className="text-xs text-muted-foreground">{[scope, status].filter(Boolean).join(" · ")}</span>}
        {actions}
      </div>
      {children}
    </article>
  );
}
