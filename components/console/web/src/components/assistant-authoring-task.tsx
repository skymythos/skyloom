import { Check, Copy } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { copyTextToClipboard } from "../lib/clipboard";
import type { AuthoringApplyResult, AuthoringTask } from "./assistant-authoring-context";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";

export function AssistantAuthoringTask({ task, candidate, onDismiss }: {
  task: AuthoringTask;
  candidate?: string;
  onDismiss: () => void;
}) {
  const { t } = useI18n();
  const [error, setError] = useState<Exclude<AuthoringApplyResult, "applied">>();
  const [copied, setCopied] = useState(false);
  const resetTimerRef = useRef<number | undefined>(undefined);
  useEffect(() => {
    setCopied(false);
    window.clearTimeout(resetTimerRef.current);
  }, [candidate]);
  useEffect(() => () => window.clearTimeout(resetTimerRef.current), []);
  const apply = () => {
    if (!candidate) return;
    const result = task.apply(candidate);
    if (result === "applied") onDismiss();
    else setError(result);
  };
  const copy = () => {
    if (!candidate) return;
    void copyTextToClipboard(candidate).then((ok) => {
      if (!ok) return;
      setCopied(true);
      window.clearTimeout(resetTimerRef.current);
      resetTimerRef.current = window.setTimeout(() => setCopied(false), 1500);
    });
  };
  return <section className="grid shrink-0 gap-2 border-t border-border bg-muted/40 px-4 py-3" aria-label={t("authoring.working", { field: task.label })}>
    <p className="text-xs font-semibold">{t("authoring.working", { field: task.label })}</p>
    <p className="text-xs text-muted-foreground">{t("authoring.review")}</p>
    {error && <p role="alert" className="text-xs text-destructive">{t(`authoring.${error}`)}</p>}
    <div className="flex flex-wrap gap-2">
      <Button type="button" size="sm" disabled={!candidate} onClick={apply}>{t("authoring.apply")}</Button>
      <Button type="button" variant="outline" size="sm" disabled={!candidate} onClick={copy}>
        {copied ? <Check className="size-3.5" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
        {t(copied ? "authoring.copied" : "authoring.copy")}
      </Button>
      <Button type="button" variant="ghost" size="sm" onClick={onDismiss}>{t("authoring.dismiss")}</Button>
    </div>
  </section>;
}
