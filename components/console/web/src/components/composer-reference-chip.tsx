import { X, type LucideIcon } from "lucide-react";
import { Button } from "./ui/button";

export function ComposerReferenceChip({ label, removeLabel, icon: Icon, onOpen, onRemove, disabled }: {
  label: string; removeLabel: string; icon: LucideIcon; onOpen?: () => void; onRemove: () => void; disabled?: boolean;
}) {
  const content = <><Icon className="size-3 shrink-0 text-muted-foreground" /><span className="max-w-56 truncate" title={label}>{label}</span></>;
  return <span data-slot="composer-reference" className="inline-flex min-w-0 max-w-full items-center gap-1.5 rounded-md border border-border bg-surface-subtle py-0.5 pr-0.5 pl-2 text-xs">
    {onOpen ? <Button type="button" variant="ghost" size="xs" className="min-w-0 gap-1.5 px-0 font-normal" disabled={disabled} onClick={onOpen}>{content}</Button> : content}
    <Button type="button" variant="ghost" size="icon" className="size-5 min-h-5 rounded-sm" aria-label={removeLabel} disabled={disabled} onClick={onRemove}><X className="size-3" /></Button>
  </span>;
}
