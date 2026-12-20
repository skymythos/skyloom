import { lazy, Suspense, useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import { copyTextOrThrow } from "../../lib/clipboard";
import { useParams } from "react-router-dom";
import { useConsolePreferences } from "../../components/console-preferences";
import { PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { cn } from "../../lib/utils";
import { jsonDocument } from "./run-output-view";

const MonacoFileViewer = lazy(() => import("../../components/monaco-file-viewer").then(module => ({ default: module.MonacoFileViewer })));

/** 运行结果的原文检查器保留完整内容，不将 Markdown 或 JSON 转换为展示字段。 */
export function RunResultSource({ runId, text }: { runId: string; text: string }) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const { resolvedTheme } = useConsolePreferences();
  const [feedback, setFeedback] = useState<{ text: string; kind: "copied" | "failed" }>();
  const label = t("agents.runs.detail.resultSource");
  const language = jsonDocument(text) ? "json" : "markdown";
  const currentFeedback = feedback?.text === text ? feedback.kind : undefined;
  const message = currentFeedback ? t(currentFeedback === "copied" ? "agents.ui.copied" : "agents.runs.detail.resultCopyFailed") : "";
  useEffect(() => {
    if (!feedback) return;
    const timer = window.setTimeout(() => setFeedback(undefined), 2000);
    return () => window.clearTimeout(timer);
  }, [feedback]);
  const copy = async () => {
    try {
      await copyTextOrThrow(text);
      setFeedback({ text, kind: "copied" });
    } catch {
      setFeedback({ text, kind: "failed" });
    }
  };
  return <PageSection title={label} actions={<>
    <span role="status" className={cn("text-xs", currentFeedback === "failed" ? "text-destructive" : "text-muted-foreground")}>{message}</span>
    <Button type="button" variant="ghost" size="sm" onClick={() => { void copy(); }}>
      {currentFeedback === "copied" ? <Check className="size-3.5" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}{t("agents.runs.detail.copyResultSource")}
    </Button>
  </>}>
    <div data-slot="run-result-source" className="h-80 min-h-0 min-w-0 overflow-hidden rounded-lg border border-border">
      <Suspense fallback={<pre aria-label={label} className="h-full overflow-auto p-3 font-mono text-xs whitespace-pre-wrap text-foreground">{text}</pre>}>
        <MonacoFileViewer path={`runs/${workspaceId}/${runId}/result.${language === "json" ? "json" : "md"}`} language={language} value={text} theme={resolvedTheme} ariaLabel={label} wordWrap="on" />
      </Suspense>
    </div>
  </PageSection>;
}
