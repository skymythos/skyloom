import type { ReactNode } from "react";
import { PageSection, PageState } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";
import { useI18n } from "../../components/use-i18n";
import type { DashboardKey } from "../../lib/i18n/dashboard";
export function useDashboardText() {
  const { t } = useI18n();
  return (key: DashboardKey, values?: Record<string, string | number>) => t(`dashboard.${key}`, values);
}
export const usd = (value: number) => `US$${value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 6 })}`;
export function Section({ title, note, children, actions }: { title: string; note: string; children: ReactNode; actions?: ReactNode }) {
  return <PageSection title={title} actions={actions}><p className="mb-4 text-xs leading-5 text-muted-foreground">{note}</p>{children}</PageSection>;
}
function SourceState({ pending, error, retry }: { pending: boolean; error: boolean; retry: () => void }) {
  const text = useDashboardText();
  return pending ? <PageState kind="loading" title={text("loading")} /> : error ? <PageState kind="error" title={text("unavailable")} action={<Button variant="outline" onClick={retry}>{text("retry")}</Button>} /> : null;
}
export function MetricCard({ title, value, change, note, warning, onClick }: { title: string; value: string; change?: string; note?: string; warning?: boolean; onClick: () => void }) {
  return <article className="min-w-0 border-l border-border pl-4 first:border-l-0 first:pl-0"><p className="mb-2 text-xs text-muted-foreground">{title}</p><Button variant="link" size="inline" className="text-2xl font-semibold tabular-nums text-foreground" onClick={onClick}>{value}</Button>{change && <p className="my-2 text-xs text-muted-foreground">{change}</p>}{note && <p className={`mt-2 text-xs leading-5 ${warning ? "text-warning" : "text-muted-foreground"}`}>{note}</p>}</article>;
}
const colors = ["text-console-action", "text-success", "text-warning"];
function chartNumber(value: number) {
  if (value === 0) return "0";
  if (Math.abs(value) < 0.001) return value.toExponential(2);
  if (Math.abs(value) < 0.1) return Number(value.toPrecision(3)).toString();
  return Number(value.toFixed(1)).toString();
}
/** null 保持空洞；未知耗时/成功率不补为0，日期和系列均来自后端同范围聚合。 */
export function MetricChart({ title, note, dates, series, onDetail, unit = "", status }: { title: string; note: string; dates: string[]; series: { name: string; values: (number | null)[] }[]; onDetail: () => void; unit?: string; status?: ReactNode }) {
  const text = useDashboardText();
  const valid = series.flatMap(row => row.values).filter((value): value is number => value !== null && Number.isFinite(value));
  const highest = Math.max(0, ...valid);
  const max = unit === "%" ? 100 : highest > 0 ? highest * 1.1 : 1;
  const plotLeft = 72, plotRight = 645;
  const x = (i: number) => plotLeft + i * (plotRight - plotLeft) / Math.max(1, dates.length - 1);
  const y = (value: number) => 154 - value / max * 130;
  return <Section title={title} note={note}>
    {status ?? <>{valid.length > 0 ? <>
      <div className="mb-2 flex flex-wrap gap-4 text-xs">{series.map((row, index) => <span key={row.name} className={colors[index]}><span aria-hidden="true">● </span>{row.name}{unit && ` · ${unit}`}</span>)}</div>
      <svg role="img" aria-label={title} viewBox="0 0 670 185" className="h-48 w-full">
        {[0, .5, 1].map(ratio => <g key={ratio} className="text-muted-foreground"><line x1={plotLeft} x2={plotRight} y1={y(max * ratio)} y2={y(max * ratio)} className="stroke-border" strokeDasharray="3 4" /><text x={plotLeft - 10} y={y(max * ratio) + 4} textAnchor="end" className="fill-current text-xs">{chartNumber(max * ratio)}</text></g>)}
        {series.map((row, index) => <g key={row.name} className={colors[index]}>{row.values.map((value, i) => value === null ? null : <g key={i}>{i > 0 && row.values[i - 1] != null && <line x1={x(i - 1)} y1={y(row.values[i - 1]!)} x2={x(i)} y2={y(value)} stroke="currentColor" strokeWidth="2.5" />}<circle cx={x(i)} cy={y(value)} r="3" fill="currentColor"><title>{`${dates[i]} · ${row.name}: ${Math.abs(value) < 0.1 ? chartNumber(value) : value.toFixed(1)} ${unit}`}</title></circle></g>)}</g>)}
        {[...new Set([0, Math.floor((dates.length - 1) / 2), dates.length - 1])].filter(i => i >= 0).map(i => <text key={i} x={x(i)} y="179" textAnchor="middle" className="fill-muted-foreground text-xs">{dates[i]}</text>)}
      </svg>
    </> : <p className="py-10 text-sm text-muted-foreground">{text("empty")}</p>}
    <Button variant="link" size="inline" onClick={onDetail}>{text("details")}</Button></>}
  </Section>;
}
export function MissingFacts() {
  const text = useDashboardText();
  return <Section title={text("quality")} note={text("qualityNote")}><div className="grid gap-5 @3xl:grid-cols-2">{(["acceptance", "lead", "unitCost", "reviewCi"] as const).map(key => <div className="border-l border-border pl-4" key={key}><div className="flex flex-wrap items-center gap-2"><h3 className="text-sm font-medium">{text(key)}</h3><Badge tone="warning">{text("missing")}</Badge></div><p className="mt-2 text-xs leading-5 text-muted-foreground">{text(`${key}Gap`)}</p></div>)}</div></Section>;
}
export function queryStatus(query: { isPending: boolean; isError: boolean; refetch: () => unknown }) {
  return query.isPending || query.isError ? <SourceState pending={query.isPending} error={query.isError} retry={() => { void query.refetch(); }} /> : undefined;
}

export function useDuration() {
  const text = useDashboardText();
  return (milliseconds: number | null | undefined) => {
    if (milliseconds == null) return text("unknown");
    const [key, divisor] = milliseconds < 1000 ? ["milliseconds", 1] as const : milliseconds < 60000 ? ["seconds", 1000] as const : milliseconds < 3600000 ? ["minutes", 60000] as const : ["hours", 3600000] as const;
    return text(key, { value: Number((milliseconds / divisor).toFixed(2)) });
  };
}
