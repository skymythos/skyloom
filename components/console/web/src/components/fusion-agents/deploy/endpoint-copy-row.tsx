import { useEffect, useRef, useState } from "react";
import { Check, Copy } from "lucide-react";
import { Button } from "../../ui/button";
import { useI18n } from "../../use-i18n";
import { copyTextToClipboard } from "../../../lib/clipboard";

export function EndpointCopyRow({ label, url }: { label: string; url: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const resetTimerRef = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(resetTimerRef.current), []);
  const copy = () => {
    void copyTextToClipboard(url).then((ok) => {
      if (!ok) return;
      setCopied(true);
      window.clearTimeout(resetTimerRef.current);
      resetTimerRef.current = window.setTimeout(() => setCopied(false), 1500);
    });
  };
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-background px-3 py-2">
      <div className="min-w-0 grid gap-0.5">
        <span className="text-xs font-medium text-foreground">{label}</span>
        <code className="truncate font-mono text-xs text-muted-foreground">{t("autopilot.editor.httpPostUrl", { url })}</code>
      </div>
      <Button type="button" variant="outline" size="sm" onClick={copy}>
        {copied ? <Check className="size-3.5" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
        {t(copied ? "autopilot.editor.copied" : "autopilot.editor.copyUrl")}
      </Button>
    </div>
  );
}
