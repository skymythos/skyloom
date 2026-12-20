import { useMemo, useState } from "react";
import { CalendarDays, ChevronLeft, ChevronRight } from "lucide-react";
import { useI18n } from "../use-i18n";
import { cn } from "../../lib/utils";
import { Button } from "./button";
import { PopoverTrigger, SelectionPopover, SelectionPopoverContent } from "./popover";

type ExpiryPresetDays = 30 | 90 | 180 | 365;

export type ExpiryValue =
  | { mode: "preset"; days: ExpiryPresetDays }
  | { mode: "custom"; expiresAt: string }
  | { mode: "keep" };

const PRESET_DAYS: readonly ExpiryPresetDays[] = [30, 90, 180, 365];

/** 将 ExpiryValue 转换为后端创建、续期或轮换接口所需的 expiresInDays / expiresAt 字段。 */
export function expiryPayload(value: ExpiryValue): { expiresInDays?: number; expiresAt?: string } {
  if (value.mode === "keep") return {};
  if (value.mode === "preset") return { expiresInDays: value.days };
  return { expiresAt: value.expiresAt };
}

function localDayStart(date: Date): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate());
}

function formatYMD(date: Date): string {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, "0");
  const d = String(date.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

function toEndOfLocalDayISO(date: Date): string {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate(), 23, 59, 59, 0).toISOString();
}

function monthGridDays(monthStart: Date): Date[] {
  const firstWeekday = monthStart.getDay();
  const gridStart = new Date(monthStart.getFullYear(), monthStart.getMonth(), 1 - firstWeekday);
  return Array.from({ length: 42 }, (_, idx) => new Date(gridStart.getFullYear(), gridStart.getMonth(), gridStart.getDate() + idx));
}

export function ExpiryDatePicker({
  id,
  value,
  onChange,
  allowKeep = false,
  disabled = false,
  compact = false,
  triggerLabel,
  ariaLabel,
  align = "start",
}: {
  id?: string;
  value: ExpiryValue;
  onChange: (next: ExpiryValue) => void;
  allowKeep?: boolean;
  disabled?: boolean;
  compact?: boolean;
  triggerLabel?: string;
  ariaLabel?: string;
  align?: "start" | "center" | "end";
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);

  const bounds = useMemo(() => {
    const today = localDayStart(new Date());
    const min = new Date(today.getFullYear(), today.getMonth(), today.getDate() + 1);
    const max = new Date(today.getFullYear(), today.getMonth(), today.getDate() + 365);
    return { today, min, max };
  }, []);

  const initialMonth = useMemo(() => {
    if (value.mode === "custom") {
      const parsed = new Date(value.expiresAt);
      if (!Number.isNaN(parsed.valueOf())) {
        return new Date(parsed.getFullYear(), parsed.getMonth(), 1);
      }
    }
    if (value.mode === "preset") {
      const target = new Date(bounds.today.getFullYear(), bounds.today.getMonth(), bounds.today.getDate() + value.days);
      return new Date(target.getFullYear(), target.getMonth(), 1);
    }
    return new Date(bounds.min.getFullYear(), bounds.min.getMonth(), 1);
  }, [bounds.min, bounds.today, value]);

  const [viewMonth, setViewMonth] = useState<Date>(initialMonth);

  const selectedYMD = useMemo(() => {
    if (value.mode === "keep") return "";
    if (value.mode === "custom") {
      const parsed = new Date(value.expiresAt);
      return Number.isNaN(parsed.valueOf()) ? "" : formatYMD(parsed);
    }
    const target = new Date(bounds.today.getFullYear(), bounds.today.getMonth(), bounds.today.getDate() + value.days);
    return formatYMD(target);
  }, [bounds.today, value]);

  const displayText = useMemo(() => {
    if (triggerLabel) return triggerLabel;
    if (value.mode === "keep") return t("openApiKeys.expiry.keepCurrent");
    if (value.mode === "preset") {
      return t("openApiKeys.expiry.presetUntil", { days: value.days, date: selectedYMD });
    }
    return t("openApiKeys.expiry.customPrefix", { date: selectedYMD || "—" });
  }, [selectedYMD, t, triggerLabel, value]);

  const weekdays = useMemo(() => t("openApiKeys.expiry.weekdaysCsv").split(","), [t]);

  const gridDays = useMemo(() => monthGridDays(viewMonth), [viewMonth]);
  const monthLabel = useMemo(() => {
    const year = viewMonth.getFullYear();
    const month = String(viewMonth.getMonth() + 1).padStart(2, "0");
    return t("openApiKeys.expiry.monthLabel", { year, month });
  }, [t, viewMonth]);

  const canGoPrev = viewMonth.getFullYear() > bounds.min.getFullYear()
    || (viewMonth.getFullYear() === bounds.min.getFullYear() && viewMonth.getMonth() > bounds.min.getMonth());
  const canGoNext = viewMonth.getFullYear() < bounds.max.getFullYear()
    || (viewMonth.getFullYear() === bounds.max.getFullYear() && viewMonth.getMonth() < bounds.max.getMonth());

  return (
    <SelectionPopover
      open={open}
      onOpenChange={(nextOpen) => {
        if (nextOpen) setViewMonth(initialMonth);
        setOpen(nextOpen);
      }}
    >
      <PopoverTrigger asChild>
        <Button
          id={id}
          type="button"
          variant="outline"
          size={compact ? "sm" : "default"}
          disabled={disabled}
          aria-label={ariaLabel ?? t("openApiKeys.expiry.popoverAria")}
          className={cn("justify-between gap-2 font-normal", compact ? "h-8 px-2.5 text-xs" : "w-full px-3 text-sm")}
        >
          <span className="truncate">{displayText}</span>
          <CalendarDays aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
        </Button>
      </PopoverTrigger>
      <SelectionPopoverContent
        align={align}
        aria-label={t("openApiKeys.expiry.popoverAria")}
        className="w-80 p-3"
      >
        <div className="space-y-3">
          <div className="space-y-1.5">
            <p className="text-xs font-medium text-muted-foreground">{t("openApiKeys.expiry.quickTitle")}</p>
            <div className="flex flex-wrap gap-1.5">
              {allowKeep && (
                <Button
                  type="button"
                  size="sm"
                  variant={value.mode === "keep" ? "default" : "outline"}
                  onClick={() => { onChange({ mode: "keep" }); setOpen(false); }}
                >
                  {t("openApiKeys.expiry.keepCurrent")}
                </Button>
              )}
              {PRESET_DAYS.map((days) => (
                <Button
                  key={days}
                  type="button"
                  size="sm"
                  variant={value.mode === "preset" && value.days === days ? "default" : "outline"}
                  onClick={() => { onChange({ mode: "preset", days }); setOpen(false); }}
                >
                  {t("openApiKeys.expiry.preset", { days })}
                </Button>
              ))}
            </div>
          </div>

          <div className="space-y-2 border-t border-border pt-3">
            <div className="flex items-center justify-between gap-2">
              <Button
                type="button"
                variant="ghost"
                size="icon"
                disabled={!canGoPrev}
                aria-label={t("openApiKeys.expiry.prevMonth")}
                onClick={() => setViewMonth(new Date(viewMonth.getFullYear(), viewMonth.getMonth() - 1, 1))}
              >
                <ChevronLeft className="size-4" aria-hidden="true" />
              </Button>
              <span className="text-xs font-semibold text-foreground">{monthLabel}</span>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                disabled={!canGoNext}
                aria-label={t("openApiKeys.expiry.nextMonth")}
                onClick={() => setViewMonth(new Date(viewMonth.getFullYear(), viewMonth.getMonth() + 1, 1))}
              >
                <ChevronRight className="size-4" aria-hidden="true" />
              </Button>
            </div>

            <div className="grid grid-cols-7 gap-1 text-center text-2xs text-muted-foreground">
              {weekdays.map((day) => <div key={day} className="py-1 font-medium">{day}</div>)}
            </div>

            <div className="grid grid-cols-7 gap-1">
              {gridDays.map((day) => {
                const ymd = formatYMD(day);
                const inMonth = day.getMonth() === viewMonth.getMonth();
                const inRange = day >= bounds.min && day <= bounds.max;
                const isSelected = ymd === selectedYMD;
                return (
                  <button
                    key={ymd}
                    type="button"
                    disabled={!inRange}
                    aria-label={ymd}
                    aria-pressed={isSelected}
                    onClick={() => {
                      onChange({ mode: "custom", expiresAt: toEndOfLocalDayISO(day) });
                      setOpen(false);
                    }}
                    className={cn(
                      "grid h-7 w-full place-items-center rounded-sm text-xs outline-none transition-colors focus-visible:ring-2 focus-visible:ring-focus-soft",
                      !inMonth && "text-muted-foreground/45",
                      inRange ? "cursor-pointer hover:bg-muted" : "cursor-not-allowed text-muted-foreground/30",
                      isSelected && "bg-console-action-fill font-semibold text-accent-foreground hover:bg-console-action-fill",
                    )}
                  >
                    {day.getDate()}
                  </button>
                );
              })}
            </div>
            <p className="text-2xs text-muted-foreground">
              {selectedYMD
                ? t("openApiKeys.expiry.eodHint", { date: selectedYMD })
                : t("openApiKeys.expiry.calendarTitle")}
            </p>
          </div>
        </div>
      </SelectionPopoverContent>
    </SelectionPopover>
  );
}
