import { useRef, useState, type ReactNode } from "react";
import { ChevronDown, X } from "lucide-react";
import { Button } from "./button";
import { Checkbox } from "./checkbox";
import { Input } from "./input";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./popover";
import { useI18n } from "../use-i18n";

export function MultiSelect({
  label,
  placeholder,
  options,
  value,
  onValueChange,
  disabled = false,
  searchable = false,
  display = "count",
  footer,
}: {
  label: string;
  placeholder: string;
  options: { value: string; label: string }[];
  value: string[];
  onValueChange: (value: string[]) => void;
  disabled?: boolean;
  searchable?: boolean;
  display?: "count" | "tags";
  footer?: (query: string) => ReactNode;
}) {
  const { t } = useI18n();
  const triggerRef = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const visibleOptions = searchable
    ? options.filter((option) => option.label.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()))
    : options;
  return (
    // Dialog 内的 Portal 列表接管滚动锁；页面上的多选保留非模态交互。
    <SelectionPopover open={open && !disabled} onOpenChange={(next) => {
      setOpen(next);
      if (!next) setQuery("");
    }}>
      <div data-slot="multi-select-control" className={display === "tags" ? "flex min-w-0 flex-wrap items-center gap-1 rounded-md border border-input bg-background p-1" : undefined}>
      {display === "tags" && value.map((selected) => (
        <span key={selected} className="flex min-w-0 max-w-full items-center rounded-sm bg-muted pl-2 text-xs">
          <span className="min-w-0 break-words [overflow-wrap:anywhere]">{options.find((option) => option.value === selected)?.label ?? selected}</span>
          <Button type="button" variant="ghost" size="sm" disabled={disabled} aria-label={t("common.removeNamed", { name: options.find((option) => option.value === selected)?.label ?? selected })} onClick={() => {
            onValueChange(value.filter((item) => item !== selected));
            triggerRef.current?.focus();
          }}><X className="size-3" aria-hidden="true" /></Button>
        </span>
      ))}
      <PopoverTrigger asChild>
        <Button
          ref={triggerRef}
          type="button"
          variant={display === "tags" ? "ghost" : "outline"}
          className={display === "tags" ? "min-w-0 flex-1 justify-between" : "w-full min-w-0 justify-between"}
          aria-label={label}
          disabled={disabled}
          data-slot="multi-select"
        >
          <span className="truncate">
            {display === "tags" ? (value.length ? t("common.addMore") : placeholder) : value.length ? t("common.selectionCount", { count: value.length }) : placeholder}
          </span>
          <ChevronDown className="size-4 shrink-0" aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      </div>
      <SelectionPopoverContent
        align="start"
        aria-label={label}
        className={display === "tags"
          ? "flex w-[max(16rem,var(--radix-popover-trigger-width))] max-w-[calc(100vw-2rem)] flex-col gap-2"
          : "flex w-[var(--radix-popover-trigger-width)] flex-col gap-2"}
      >
        {searchable && <Input aria-label={t("common.searchNamed", { name: label })} placeholder={t("common.searchOptions")} value={query} onChange={(event) => setQuery(event.target.value)} />}
        <div
          role="group"
          aria-label={label}
          className="grid min-h-0 gap-1 overflow-y-auto overscroll-contain"
        >
          {visibleOptions.map((option) => (
            <label
              key={option.value}
              className="flex min-w-0 cursor-pointer items-start gap-2 rounded-md p-2 text-sm leading-5 hover:bg-muted"
            >
              <Checkbox
                checked={value.includes(option.value)}
                disabled={disabled}
                onCheckedChange={(checked) =>
                  onValueChange(
                    checked === true
                      ? [
                          ...value.filter((item) => item !== option.value),
                          option.value,
                        ]
                      : value.filter((item) => item !== option.value),
                  )
                }
              />
              <span className="min-w-0 break-words [overflow-wrap:anywhere]">
                {option.label}
              </span>
            </label>
          ))}
        </div>
        {visibleOptions.length === 0 && <p role="status" className="px-2 py-3 text-xs text-muted-foreground">{t("common.noMatchingOptions")}</p>}
        {footer?.(query)}
        <div className="flex shrink-0 items-center justify-between gap-2 border-t border-border pt-2">
          <span role="status" className="text-xs text-muted-foreground">
            {t("common.selectionCount", { count: value.length })}
          </span>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => { setOpen(false); setQuery(""); }}
          >
            {t("common.doneSelecting")}
          </Button>
        </div>
      </SelectionPopoverContent>
    </SelectionPopover>
  );
}
