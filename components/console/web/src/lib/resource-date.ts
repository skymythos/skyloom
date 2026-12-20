/** 历史资源可能没有有效时间；不把缺失值或 Go 零时间显示成 Invalid Date 或公元 1 年。 */
export function resourceDate(value: string | undefined, locale: string): string {
  if (!value || value.startsWith("0001-01-01T") || !Number.isFinite(Date.parse(value))) return "—";
  return new Date(value).toLocaleDateString(locale);
}
