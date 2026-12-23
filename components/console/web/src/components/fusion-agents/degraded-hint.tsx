import { CircleAlert } from "lucide-react";
import { cn } from "../../lib/utils";
import { Button } from "../ui/button";
import { useI18n } from "../use-i18n";

/**
 * 次要数据是否缺失：读取失败，而且没有之前读到的数据。
 * 后台刷新失败时页面仍显示之前的数据，不显示提示，否则提示与页面上的内容不符。
 */
export function isDegraded(query: { isError: boolean; data: unknown }): boolean {
  return query.isError && query.data === undefined;
}

/**
 * 次要数据读取失败时的小提示。页面照常显示，缺少的名称用 ID 代替，缺少的选项留空。
 * 放在原有的说明文字位置，不新增布局块；onRetry 给出时显示“重试”。
 * role="status" 的元素一直挂载，active 只切换内容，屏幕阅读器才能读出新出现的提示。
 * active 为 false 时元素为空，并且不参与布局（sr-only）。
 */
export function DegradedHint({ active, message, onRetry }: { active: boolean; message: string; onRetry?: () => void }) {
  const { t } = useI18n();
  return (
    <span role="status" data-slot="degraded-hint" data-active={active || undefined} className={cn(active ? "inline-flex flex-wrap items-center gap-1 text-xs text-muted-foreground" : "sr-only")}>
      {active && <>
        <CircleAlert className="size-3.5 shrink-0 text-warning" aria-hidden="true" />
        {message}
        {onRetry && <Button variant="link" size="inline" className="text-xs" onClick={onRetry}>{t("common.retry")}</Button>}
      </>}
    </span>
  );
}
