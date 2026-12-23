import { useState } from "react";
import { DegradedHint } from "../../components/fusion-agents/degraded-hint";
import { PageFormField } from "../../components/product/page";
import { Input } from "../../components/ui/input";
import { SelectControl } from "../../components/ui/select";
import { useI18n } from "../../components/use-i18n";
import type { useConcurrencySettings } from "../../lib/fusion-agents/api-context";

export function RunLimitField({ label, customLabel, value, presets, max, step = 1, unit, format, onChange }: {
  label: string; customLabel: string; value: number; presets: number[]; max: number; step?: number; unit?: string;
  format: (value: number) => string; onChange: (value: number) => void;
}) {
  const { t } = useI18n();
  const [custom, setCustom] = useState(!presets.includes(value));
  return <PageFormField label={label}>
    <SelectControl ariaLabel={label} value={custom ? "custom" : String(value)} placeholder={label}
      options={[...presets.map(v => ({ value: String(v), label: format(v) })), { value: "custom", label: t("agents.flows.customLimit") }]}
      onChange={next => { setCustom(next === "custom"); if (next !== "custom") onChange(Number(next)); }} />
    {custom && <div className="flex items-center gap-2"><Input type="number" aria-label={customLabel} min={0} max={max} step={step} value={Number.isFinite(value) ? value : ""}
      aria-invalid={!Number.isFinite(value) || value < 0 || value > max || step === 1 && !Number.isInteger(value)}
      onChange={event => onChange(event.target.value === "" ? Number.NaN : Number(event.target.value))} />{unit && <span className="shrink-0 text-xs text-muted-foreground">{unit}</span>}</div>}
  </PageFormField>;
}

export function FlowConcurrencyField({ value, query, onChange }: { value: number; query: ReturnType<typeof useConcurrencySettings>; onChange: (value: number) => void }) {
  const { t } = useI18n();
  const [custom, setCustom] = useState(value !== 0);
  const limits = query.data;
  const maximum = limits ? Math.min(limits.workspaceLimit, limits.automationLimit) : 1000;
  const inheritLabel = limits ? t("agents.flows.inheritConcurrency", { count: maximum }) : t("agents.flows.inheritConcurrencyFallback");
  return <PageFormField label={t("agents.flows.concurrency")}>
    <SelectControl ariaLabel={t("agents.flows.concurrency")} value={custom ? "custom" : "inherit"} placeholder={inheritLabel}
      options={[{ value: "inherit", label: inheritLabel }, { value: "custom", label: t("agents.flows.customConcurrency") }]}
      onChange={next => { setCustom(next === "custom"); onChange(next === "inherit" ? 0 : Math.min(value || 1, maximum)); }} />
    {custom && (
      <>
        <Input type="number" aria-label={t("agents.flows.customConcurrency")} min={1} max={maximum} step={1}
          value={Number.isFinite(value) ? value : ""} aria-invalid={!Number.isInteger(value) || value < 1 || value > maximum}
          onChange={event => onChange(Number(event.target.value) === 0 ? Number.NaN : Number(event.target.value))} />
        <p className="text-xs text-muted-foreground">{t("agents.flows.concurrencyCustomHint", { max: maximum })}</p>
      </>
    )}
    <DegradedHint active={query.isError} message={t("agents.flows.concurrencyLoadFailed")} onRetry={() => void query.refetch()} />
  </PageFormField>;
}
