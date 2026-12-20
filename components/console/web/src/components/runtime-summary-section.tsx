import type { ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";

export function RuntimeSummarySection({ title, count, meta, action, children, defaultOpen = false, open, onOpenChange }: {
  title: string; count?: number; meta?: string; action?: ReactNode; children: ReactNode;
  defaultOpen?: boolean; open?: boolean; onOpenChange?: (open: boolean) => void;
}) {
  return <DisclosureRoot open={open} defaultOpen={defaultOpen} onOpenChange={onOpenChange} className="group/runtime min-w-0" data-slot="runtime-summary-section">
    <div className="flex min-h-8 min-w-0 items-center justify-between gap-2">
      <DisclosureTrigger asChild><Button variant="ghost" size="sm" aria-label={[title, meta].filter(Boolean).join(" ")} className="h-auto min-w-0 justify-start gap-1.5 px-0 font-normal text-muted-foreground">
        <span>{title}</span>{count !== undefined && <span className="text-muted-foreground">· {count}</span>}{meta && <span className="text-2xs text-muted-foreground">{meta}</span>}
        <ChevronRight aria-hidden="true" className="size-3 shrink-0 transition-transform group-data-[state=open]/runtime:rotate-90 motion-reduce:transition-none" />
      </Button></DisclosureTrigger>
      {action}
    </div>
    <DisclosureContent><div className="min-w-0 pt-1 text-xs">{children}</div></DisclosureContent>
  </DisclosureRoot>;
}
