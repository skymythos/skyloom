import { RefreshCw } from "lucide-react";
import { useI18n } from "../../components/use-i18n";
import { Button } from "../../components/ui/button";
import { colleagueFailure } from "../../store/colleague-store";

export function QueryError({ error, retry }: { error: unknown; retry: () => void }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-wrap items-center gap-3">
      <p role="alert" className="text-sm text-destructive">
        {colleagueFailure(error, t)}
      </p>
      <Button type="button" variant="outline" size="sm" onClick={retry}>
        <RefreshCw size={14} />
        {t("chat.myAiPage.retryLoading")}</Button>
    </div>
  );
}
