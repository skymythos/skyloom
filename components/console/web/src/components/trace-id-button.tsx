import { Copy } from "lucide-react";
import { copyTextToClipboard } from "../lib/clipboard";
import { traceIdOf } from "../lib/query-feedback";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { toast } from "./ui/sonner";
import { useI18n } from "./use-i18n";

/**
 * 可以复制的错误编号。错误没有编号时不渲染。
 * 可见文字就是“错误编号：…”，也是按钮的无障碍名称（WCAG 2.5.3）；“复制错误编号”作为说明放在 title 中。
 * inline 为 true 时显示为文字中的链接，用于行内错误；否则显示为小号 ghost 按钮。
 */
export function TraceIdButton({ error, inline = false, className }: { error: unknown; inline?: boolean; className?: string }) {
  const { t } = useI18n();
  const traceId = traceIdOf(error);
  if (!traceId) return null;
  const copy = () => {
    void copyTextToClipboard(traceId).then((ok) => { if (ok) toast.success(t("feedback.traceIdCopied")); });
  };
  return (
    <Button type="button" variant={inline ? "link" : "ghost"} size={inline ? "inline" : "sm"} title={t("feedback.copyTraceId")} data-slot="trace-id" className={cn("font-mono text-xs", inline && "ml-1 text-current", className)} onClick={copy}>
      <Copy className="size-3.5" aria-hidden="true" />{t("feedback.traceId", { id: traceId })}
    </Button>
  );
}
