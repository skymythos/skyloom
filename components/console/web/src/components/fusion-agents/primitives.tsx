import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { copyTextOrThrow } from "../../lib/clipboard";
import { useParams } from "react-router-dom";
import { useFusionAgentsApi } from "../../lib/fusion-agents/api-context";
import type { RunStatus } from "../../lib/fusion-agents/contract";
import type { MessageKey } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { Button } from "../ui/button";
import { useI18n } from "../use-i18n";

/** Fusion Agents 页面路径，挂在当前 Workspace 下。 */
export function useAgentsHref() {
  const { workspaceId = "demo" } = useParams();
  return (path = "") => `/w/${workspaceId}/agents/${path}`.replace(/\/$/, "");
}

const RUN_STATUS_LABEL: Record<RunStatus, MessageKey> = {
  queued: "agents.ui.status.queued",
  running: "agents.ui.status.running",
  waiting: "agents.ui.status.waiting",
  succeeded: "agents.ui.status.succeeded",
  failed: "agents.ui.status.failed",
  canceled: "agents.ui.status.canceled",
};

const STATUS_DOT: Record<RunStatus, string> = {
  queued: "bg-warning",
  running: "bg-info",
  waiting: "bg-warning",
  succeeded: "bg-success",
  failed: "bg-destructive",
  canceled: "bg-muted-foreground",
};

/** 运行状态：圆点表示颜色，文字保持正文色，表格中不加边框。 */
export function RunStatusText({ status }: { status: RunStatus }) {
  const { t } = useI18n();
  return (
    <span className="inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-foreground">
      <span className={cn("size-1.5 shrink-0 rounded-full", STATUS_DOT[status])} aria-hidden="true" />
      {t(RUN_STATUS_LABEL[status])}
    </span>
  );
}

export function CodeBlock({ code, label }: { code: string; label: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await copyTextOrThrow(code);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // 剪贴板不可用时，代码块可以手动全选复制。
    }
  };
  return (
    <div className="relative min-w-0">
      <pre aria-label={label} className="overflow-x-auto rounded-lg bg-surface-subtle p-3 pr-12 font-mono text-xs leading-relaxed whitespace-pre text-foreground select-all">{code}</pre>
      <Button variant="ghost" size="icon" className="absolute top-1.5 right-1.5 size-8" aria-label={copied ? t("agents.ui.copied") : t("agents.ui.copy", { label })} onClick={copy}>
        {copied ? <Check className="size-4" aria-hidden="true" /> : <Copy className="size-4" aria-hidden="true" />}
      </Button>
    </div>
  );
}

/** 只在使用示例数据时显示，接入内核后不显示。 */
export function SampleDataNotice() {
  const { t } = useI18n();
  if (!useFusionAgentsApi().sample) return null;
  return <span className="inline-block w-fit rounded-full bg-surface-subtle px-2.5 py-0.5 text-xs text-muted-foreground">{t("agents.ui.sampleData")}</span>;
}
