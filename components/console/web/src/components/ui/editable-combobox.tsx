import { Command } from "cmdk";
import { useRef, useState } from "react";
import { Check, ChevronDown } from "lucide-react";
import { cn } from "../../lib/utils";
import { Input } from "./input";
import { Popover, PopoverAnchor, PopoverContent } from "./popover";
import type { ComboboxControlOption } from "./combobox";

type EditableComboboxProps = {
  labelledBy?: string; ariaLabel: string; value: string; placeholder: string; emptyText: string;
  options: ComboboxControlOption[]; disabled?: boolean; invalid?: boolean; describedBy?: string; maxLength?: number;
  onChange: (value: string) => void; onCommit?: (value: string) => void;
};

/** 输入与查询共用一个字段；候选值之外的完整输入由调用方校验，不制造第二种输入模式。 */
export function EditableCombobox({ labelledBy, ariaLabel, value, placeholder, emptyText, options, disabled, invalid, describedBy, maxLength, onChange, onCommit }: EditableComboboxProps) {
  const [open, setOpen] = useState(false);
  const [portalContainer, setPortalContainer] = useState<HTMLElement | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const openOptions = () => {
    // 候选列表归入当前模态正文，保留原位输入焦点，并让外层滚动锁认可列表。
    setPortalContainer(input.current?.closest<HTMLElement>('[data-slot="dialog-content"], [data-slot="drawer-content"]') ?? null);
    setOpen(true);
  };
  const choose = (next: string) => { onChange(next); onCommit?.(next); setOpen(false); input.current?.focus(); };
  return <Command label={ariaLabel} loop className="min-w-0" filter={(option, search, keywords = []) => [option, ...keywords].join(" ").toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()) ? 1 : 0}>
    <Popover modal={false} open={open && !disabled} onOpenChange={setOpen}>
      <PopoverAnchor asChild><div className="relative min-w-0">
        {/* 保留 cmdk 生成的 input id；覆盖它会让选项更新把焦点移到列表并中断连续输入。 */}
        <Command.Input asChild value={value} onValueChange={next => { onChange(next); openOptions(); }}>
          <Input ref={input} aria-labelledby={labelledBy} aria-label={ariaLabel} aria-expanded={open && !disabled} placeholder={placeholder} maxLength={maxLength} disabled={disabled} aria-invalid={invalid || undefined} aria-describedby={describedBy} autoComplete="off" spellCheck={false} className="pr-8" onFocus={openOptions} onClick={openOptions}
            onBlur={() => { setOpen(false); onCommit?.(value); }}
            onKeyDown={event => {
              if (event.key === "Escape" && open) { event.preventDefault(); event.stopPropagation(); setOpen(false); }
              if (event.key === "ArrowDown" && !open) openOptions();
              if (event.key === "Enter" && open && !list.current?.querySelector('[role="option"][aria-selected="true"]')) { event.preventDefault(); event.stopPropagation(); setOpen(false); onCommit?.(value); }
            }} />
        </Command.Input>
        <ChevronDown className="pointer-events-none absolute right-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
      </div></PopoverAnchor>
      <PopoverContent container={portalContainer} align="start" sideOffset={4} className="pointer-events-auto flex max-h-[var(--radix-popover-content-available-height)] w-[var(--radix-popover-trigger-width)] min-w-56 flex-col overflow-hidden rounded-xl p-1" onOpenAutoFocus={event => { event.preventDefault(); input.current?.focus(); }} onCloseAutoFocus={event => event.preventDefault()} onInteractOutside={event => { if (event.target === input.current) event.preventDefault(); }}>
        <Command.List ref={list} label={ariaLabel} className="min-h-0 max-h-60 overflow-y-auto overscroll-contain" aria-label={ariaLabel}>
          <Command.Empty className="px-3 py-4 text-xs text-muted-foreground">{emptyText}</Command.Empty>
          {options.map(option => <Command.Item key={option.value} value={option.value} keywords={[option.label]} disabled={option.disabled} onMouseDown={event => event.preventDefault()} onSelect={() => choose(option.value)} className="flex min-h-8 cursor-default select-none items-center gap-2 rounded-md px-2 py-1.5 text-sm outline-none data-[selected=true]:bg-surface-selected data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50">
            <Check className={cn("size-4 shrink-0", value !== option.value && "opacity-0")} /><span className="min-w-0 truncate">{option.label}</span>
          </Command.Item>)}
        </Command.List>
      </PopoverContent>
    </Popover>
  </Command>;
}
