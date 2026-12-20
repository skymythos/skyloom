import { useI18n } from "../../components/use-i18n";
import type { RunStepSummary } from "../../lib/fusion-agents/contract";
import { stepStatusLabel } from "../../lib/fusion-agents/run-projection";

/** 单步的执行尝试列表。 */
export function RunStepAttempts({ step }: { step: RunStepSummary }) {
  const { t } = useI18n();
  const attempts = step.attempts ?? [];
  if (!attempts.length) return null;
  return (
    <div className="grid gap-1">
      <span className="text-xs font-semibold text-foreground">{t("agents.runs.detail.stepAttempts")}</span>
      <ol className="grid gap-2 text-xs">
        {attempts.map((a) => (
          <li key={a.number} className="rounded-md border border-border bg-background/60 p-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-semibold tabular-nums">#{a.number}</span>
              {a.at && <span className="font-mono tabular-nums text-muted-foreground">{a.at}</span>}
              <span className="text-muted-foreground">{t(stepStatusLabel(a.status))}</span>
              {a.model && <span className="text-muted-foreground">{a.model}</span>}
            </div>
            {a.error && <pre className="mt-1 overflow-x-auto whitespace-pre-wrap font-mono text-destructive">{a.error}</pre>}
          </li>
        ))}
      </ol>
    </div>
  );
}
