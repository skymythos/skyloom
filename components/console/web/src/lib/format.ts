export type FormatDurationOptions = {
  zeroAsDash?: boolean;
  subMinuteDecimals?: "auto" | 1;
  minuteFormat?: "ms" | "decimal";
};

/** 格式化毫秒时长，支持毫秒/秒/分秒精度与零值占位。 */
export function formatDuration(ms?: number | null, options?: FormatDurationOptions): string {
  if (ms == null || (options?.zeroAsDash && ms <= 0)) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) {
    const decimals = options?.subMinuteDecimals === "auto" ? (ms < 10_000 ? 1 : 0) : 1;
    return `${(ms / 1000).toFixed(decimals)}s`;
  }
  if (options?.minuteFormat === "decimal") {
    return `${(ms / 60_000).toFixed(1)}m`;
  }
  return `${Math.floor(ms / 60_000)}m ${Math.round((ms % 60_000) / 1000)}s`;
}
