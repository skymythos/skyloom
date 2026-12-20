import { useI18n } from "../use-i18n";
import { SelectControl } from "./select";
import { ToggleGroup, ToggleGroupItem } from "./toggle-group";

const pad = (value: number) => String(value).padStart(2, "0");
const range = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => from + i);
const MINUTES = range(0, 59).map((m) => ({ value: String(m), label: pad(m) }));
const HOURS_24 = range(0, 23).map((h) => ({ value: String(h), label: pad(h) }));
const HOURS_12 = range(1, 12).map((h) => ({ value: String(h), label: String(h) }));

/** 语言的默认时钟：zh-CN 是 24 小时制，en-US 是 12 小时制。 */
export function localeHourCycle(locale: string): 12 | 24 {
  const cycle = new Intl.DateTimeFormat(locale, { hour: "numeric" }).resolvedOptions().hourCycle;
  return cycle === "h11" || cycle === "h12" ? 12 : 24;
}

function parse(value: string): { hour: number; minute: number } {
  const [hour, minute] = value.split(":").map(Number);
  return { hour: Number.isInteger(hour) ? hour : 0, minute: Number.isInteger(minute) ? minute : 0 };
}

const format = (hour: number, minute: number) => `${pad(hour)}:${pad(minute)}`;

/**
 * 选择一天中的时刻。value 和 onChange 总是 24 小时制的 HH:MM。
 * 24 小时制显示时和分两个选择框；12 小时制再加上午、下午切换。hourCycle 默认取界面语言的习惯。
 */
export function TimeField({ value, onChange, ariaLabel, hourCycle, disabled = false }: { value: string; onChange: (value: string) => void; ariaLabel: string; hourCycle?: 12 | 24; disabled?: boolean }) {
  const { t, locale } = useI18n();
  const cycle = hourCycle ?? localeHourCycle(locale);
  const { hour, minute } = parse(value);
  const pm = hour >= 12;
  const setHour = (next: string) => onChange(format(cycle === 12 ? (Number(next) % 12) + (pm ? 12 : 0) : Number(next), minute));
  const setPeriod = (next: string) => { if (next) onChange(format((hour % 12) + (next === "pm" ? 12 : 0), minute)); };
  return (
    <div role="group" aria-label={ariaLabel} data-slot="time-field" className="inline-flex items-center gap-1.5">
      <SelectControl ariaLabel={t("common.timeHour", { name: ariaLabel })} triggerClassName="w-18" disabled={disabled} placeholder="--"
        value={String(cycle === 12 ? hour % 12 || 12 : hour)} options={cycle === 12 ? HOURS_12 : HOURS_24} onChange={setHour} />
      <span aria-hidden="true" className="text-sm text-muted-foreground">:</span>
      <SelectControl ariaLabel={t("common.timeMinute", { name: ariaLabel })} triggerClassName="w-18" disabled={disabled} placeholder="--"
        value={String(minute)} options={MINUTES} onChange={(next) => onChange(format(hour, Number(next)))} />
      {cycle === 12 && (
        <ToggleGroup type="single" aria-label={t("common.timePeriod", { name: ariaLabel })} disabled={disabled} value={pm ? "pm" : "am"} onValueChange={setPeriod}>
          <ToggleGroupItem value="am">{t("common.timeAm")}</ToggleGroupItem>
          <ToggleGroupItem value="pm">{t("common.timePm")}</ToggleGroupItem>
        </ToggleGroup>
      )}
    </div>
  );
}
