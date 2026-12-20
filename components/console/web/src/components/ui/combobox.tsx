import { Command as CommandPrimitive } from "cmdk";
import { Check, ChevronDown, ChevronsUpDown, Search } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { cn } from "../../lib/utils";
import { useI18n } from "../use-i18n";
import { Button } from "./button";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./popover";

export interface ComboboxControlOption {
  value: string;
  label: string;
  /** 图标仅作装饰，不参与搜索；搜索仍使用 label。 */
  icon?: ReactNode;
  disabled?: boolean;
}

export function ComboboxControl({
  ariaLabel,
  value,
  placeholder,
  searchPlaceholder,
  emptyText,
  options,
  disabled = false,
  triggerClassName,
  variant = "default",
  side,
  onChange,
  open: controlledOpen,
  onOpenChange,
  searchValue,
  onSearchChange,
  action,
}: {
  ariaLabel: string;
  value: string;
  placeholder: string;
  searchPlaceholder: string;
  emptyText: string;
  options: ComboboxControlOption[];
  disabled?: boolean;
  triggerClassName?: string;
  variant?: "default" | "ghost";
  side?: "top" | "right" | "bottom" | "left";
  onChange: (value: string) => void;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  searchValue?: string;
  onSearchChange?: (value: string) => void;
  action?: { label: string; onSelect: () => void; disabled?: boolean };
}) {
  const { t } = useI18n();
  const [localOpen, setLocalOpen] = useState(false);
  const [localSearch, setLocalSearch] = useState("");
  const open = controlledOpen ?? localOpen;
  const search = searchValue ?? localSearch;
  const setSearch = (value: string) => { setLocalSearch(value); onSearchChange?.(value); };
  const previousOpen = useRef(open);
  const selected = options.find((option) => option.value === value);

  // 查询只在真正关闭后重置，受控父组件拒绝关闭时保留当前筛选。
  useEffect(() => {
    const wasOpen = previousOpen.current;
    previousOpen.current = open;
    if (wasOpen && !open) {
      setLocalSearch("");
      onSearchChange?.("");
    }
  }, [open, onSearchChange]);

  function handleOpenChange(nextOpen: boolean) {
    setLocalOpen(nextOpen);
    onOpenChange?.(nextOpen);
  }

  // Portal 浮层使用自身的滚动锁，避免被外层 Dialog/Drawer 当作背景拦截。
  return (
    <SelectionPopover modal open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <button
          type="button"
          role="combobox"
          aria-label={ariaLabel}
          aria-expanded={open}
          disabled={disabled}
          className={cn("t-input group flex w-full min-w-0 items-center justify-between gap-2 rounded-md border border-border bg-surface-input px-3 text-left text-sm text-foreground outline-none transition-[border-color,box-shadow,background-color] duration-150 focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-focus-soft disabled:cursor-not-allowed disabled:bg-surface-subtle disabled:text-muted-foreground disabled:opacity-50 [&>span]:min-w-0 [&>span]:truncate [&>span[data-placeholder]]:text-muted-foreground [&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-muted-foreground", variant === "ghost" && "h-8 min-h-8 rounded-full border-transparent bg-transparent px-2 text-xs hover:bg-surface-hover", triggerClassName)}
          data-slot="combobox-trigger"
          data-variant={variant}
        >
          {selected?.icon ? (
            <span className="flex min-w-0 flex-1 items-center gap-2">
              <span aria-hidden="true" className="flex size-4 shrink-0 items-center justify-center">{selected.icon}</span>
              <span className="min-w-0 truncate">{selected.label}</span>
            </span>
          ) : <span data-placeholder={!selected || undefined}>{selected?.label ?? placeholder}</span>}
          {variant === "ghost" ? <ChevronDown size={13} /> : <ChevronsUpDown size={15} />}
        </button>
      </PopoverTrigger>
      <SelectionPopoverContent
        className="flex min-w-[min(15rem,calc(100vw-1.5rem))] max-w-[calc(100vw-1.5rem)] flex-col overflow-hidden rounded-xl p-0"
        data-slot="combobox-content"
        align="start"
        side={side}
        sideOffset={4}
        collisionPadding={12}
      >
        <CommandPrimitive
          className="flex min-h-0 flex-1 flex-col bg-transparent"
          label={t("common.searchNamed", { name: ariaLabel })}
          loop
          filter={(optionValue, query, keywords = []) => {
            const normalizedQuery = query.trim().toLocaleLowerCase();
            if (!normalizedQuery) return 1;
            return [optionValue, ...keywords].join(" ").toLocaleLowerCase().includes(normalizedQuery) ? 1 : 0;
          }}
        >
          <div className="flex h-9 shrink-0 items-center gap-2 border-b border-border-soft px-3 text-muted-foreground focus-within:border-ring focus-within:bg-surface-subtle" data-slot="combobox-search-row">
            <Search className="size-4 shrink-0" />
            <CommandPrimitive.Input
              className="h-full w-full min-w-0 flex-1 border-0 bg-transparent p-0 text-xs text-foreground outline-none placeholder:text-muted-foreground focus:outline-none focus-visible:outline-none"
              data-slot="combobox-search"
              aria-label={t("common.searchNamed", { name: ariaLabel })}
              placeholder={searchPlaceholder}
              value={search}
              onValueChange={setSearch}
            />
          </div>
          <CommandPrimitive.List className="min-h-0 max-h-70 overflow-y-auto overscroll-contain p-1">
            <CommandPrimitive.Empty className="px-3 py-5 text-center text-xs text-muted-foreground">{emptyText}</CommandPrimitive.Empty>
            {options.map((option) => (
              <CommandPrimitive.Item
                className="flex min-h-8 cursor-default select-none items-center gap-2 rounded-md px-2 py-1.5 text-sm leading-snug outline-none data-[selected=true]:bg-surface-selected data-[disabled=true]:pointer-events-none data-[disabled=true]:text-muted-foreground data-[disabled=true]:opacity-50 [&>span]:min-w-0 [&>span]:truncate"
                disabled={option.disabled}
                key={option.value}
                value={option.value}
                keywords={[option.label]}
                onSelect={() => {
                  onChange(option.value);
                  handleOpenChange(false);
                }}
              >
                <Check className={cn("size-4 shrink-0 opacity-0", value === option.value && "opacity-100")} />
                {option.icon && <span aria-hidden="true" className="flex size-4 shrink-0 items-center justify-center">{option.icon}</span>}
                <span>{option.label}</span>
              </CommandPrimitive.Item>
            ))}
          </CommandPrimitive.List>
          {action && (
            <div className="shrink-0 border-t border-border p-1">
              <Button
                className="w-full justify-start"
                disabled={disabled || action.disabled}
                size="sm"
                type="button"
                variant="ghost"
                onKeyDown={(event) => {
                  if (event.key === "Enter") event.stopPropagation();
                }}
                onClick={() => {
                  handleOpenChange(false);
                  action.onSelect();
                }}
              >
                {action.label}
              </Button>
            </div>
          )}
        </CommandPrimitive>
      </SelectionPopoverContent>
    </SelectionPopover>
  );
}
