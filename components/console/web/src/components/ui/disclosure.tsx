import * as CollapsiblePrimitive from "@radix-ui/react-collapsible";
import { type ReactNode } from "react";
import { ChevronDown } from "lucide-react";
import { cn } from "../../lib/utils";

// 组合式入口供表格行等自带结构的内容复用同一套 Radix 折叠行为。
export const DisclosureRoot = CollapsiblePrimitive.Root;
export const DisclosureTrigger = CollapsiblePrimitive.Trigger;
export const DisclosureContent = CollapsiblePrimitive.Content;

export function Disclosure({
  title,
  icon,
  meta,
  children,
  className,
  defaultOpen = false,
}: {
  title: string;
  icon?: ReactNode;
  meta?: ReactNode;
  children: ReactNode;
  className?: string;
  defaultOpen?: boolean;
}) {
  return (
    <CollapsiblePrimitive.Root
      defaultOpen={defaultOpen}
      className={cn(
        "group rounded-xl border border-border-soft bg-surface-raised",
        className,
      )}
      data-slot="disclosure"
    >
      <CollapsiblePrimitive.Trigger className="flex min-h-10 w-full cursor-pointer items-center justify-between gap-3 px-3 text-sm text-foreground outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">
        <span className="flex min-w-0 items-center gap-2">
          {icon}
          <strong className="truncate font-semibold">{title}</strong>
        </span>
        <span className="flex shrink-0 items-center gap-2 text-muted-foreground">
          {meta}
          <ChevronDown className="size-4 transition-transform duration-150 group-data-[state=open]:rotate-180" />
        </span>
      </CollapsiblePrimitive.Trigger>
      <CollapsiblePrimitive.Content forceMount className="border-t border-border-soft p-3 data-[state=closed]:hidden" data-slot="disclosure-content">{children}</CollapsiblePrimitive.Content>
    </CollapsiblePrimitive.Root>
  );
}
