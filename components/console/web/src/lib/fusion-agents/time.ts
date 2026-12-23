/**
 * 内核返回 ISO 时间。页面显示本地时间，例如“10-07 12:10”；不是今年的时间加上年份。
 * 空值、无法解析的值和 Go 的零时间（0001 年）显示为空。
 */
export function displayTime(iso: string | undefined, now = new Date()): string {
  const at = iso ? new Date(iso) : null;
  if (!at || Number.isNaN(at.getTime()) || at.getFullYear() <= 1) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  const day = `${pad(at.getMonth() + 1)}-${pad(at.getDate())} ${pad(at.getHours())}:${pad(at.getMinutes())}`;
  return at.getFullYear() === now.getFullYear() ? day : `${at.getFullYear()}-${day}`;
}
