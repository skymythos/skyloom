import { ExternalLink } from "lucide-react";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { getSkyBotOpenSourceUrl } from "../../lib/local-connector-api";

export function SkyBotImportDownload() {
  const { t } = useI18n();
  const openSourceUrl = getSkyBotOpenSourceUrl();

  return (
    <div className="grid gap-3">
      <p className="m-0 text-xs leading-5 text-muted-foreground">
        {t("skybot.import.downloadHelp")}
      </p>
      <div className="flex flex-wrap items-center gap-3">
        <Button asChild variant="outline" size="sm">
          <a href={openSourceUrl} target="_blank" rel="noopener noreferrer">
            <ExternalLink className="size-3.5" aria-hidden="true" />
            {t("skybot.import.downloadDesktop")}
          </a>
        </Button>
      </div>
    </div>
  );
}
