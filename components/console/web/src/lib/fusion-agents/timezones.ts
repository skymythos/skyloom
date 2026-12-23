// 时区选项：浏览器支持的 IANA 时区，标签带当前的 UTC 偏移，按偏移和名称排序。

export interface TimezoneOption {
  value: string;
  /** 例如 “(GMT+08:00) Asia/Shanghai”。 */
  label: string;
  /** 当前的 UTC 偏移，单位是分钟。时区无效时为 0。 */
  offset: number;
}

const OFFSET = /^GMT([+-])(\d{2}):(\d{2})$/;

/** 时区在 at 时刻的偏移，格式为 GMT+08:00。浏览器不认识的时区返回 null。 */
function offsetText(timezone: string, at: Date): string | null {
  try {
    const parts = new Intl.DateTimeFormat("en-US", { timeZone: timezone, timeZoneName: "longOffset" }).formatToParts(at);
    const name = parts.find((p) => p.type === "timeZoneName")?.value ?? "GMT";
    return name === "GMT" ? "GMT+00:00" : name;
  } catch {
    return null;
  }
}

/** 一个时区的选项。浏览器不认识的时区只显示名称，仍然可以保留。 */
export function timezoneOption(timezone: string, at: Date): TimezoneOption {
  const text = offsetText(timezone, at);
  const match = text ? OFFSET.exec(text) : null;
  const offset = match ? (match[1] === "-" ? -1 : 1) * (Number(match[2]) * 60 + Number(match[3])) : 0;
  return { value: timezone, label: text ? `(${text}) ${timezone}` : timezone, offset };
}

function supportedTimezones(): string[] {
  const intl = Intl as typeof Intl & { supportedValuesOf?: (key: "timeZone") => string[] };
  return intl.supportedValuesOf?.("timeZone") ?? [];
}

/** 全部时区选项。UTC 和 current（已保存的时区）一定在列表中。 */
export function timezoneOptions(current: string, at: Date = new Date()): TimezoneOption[] {
  const names = new Set([...supportedTimezones(), "UTC", current].filter(Boolean));
  return [...names].map((name) => timezoneOption(name, at)).sort((a, b) => a.offset - b.offset || a.value.localeCompare(b.value));
}
