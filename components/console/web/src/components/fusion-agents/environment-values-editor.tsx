import { Button } from "../ui/button";
import { useI18n } from "../use-i18n";

/** 已保存的值：只显示保存时间和替换按钮。环境页的工具设置也用它。 */
export function SavedValue({ at, onReplace }: { at?: string; onReplace: () => void }) {
  const { t } = useI18n();
  return (
    <span className="flex items-center gap-2 text-xs text-muted-foreground">
      {at ? t("agents.environments.values.savedAt", { time: at }) : t("agents.environments.values.saved")}
      <Button variant="ghost" size="sm" onClick={onReplace}>{t("agents.environments.values.replace")}</Button>
    </span>
  );
}
