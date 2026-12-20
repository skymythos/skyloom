import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Info } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "../../components/ui/popover";
import { useI18n } from "../../components/use-i18n";

export function SkyBotScopeGuide() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [params, setParams] = useSearchParams();

  function navigateScope(targetTab: "about" | "recalls" | "memory", memorySource?: "project") {
    setOpen(false);
    const next = new URLSearchParams(params);
    next.set("section", "skybot");
    next.set("tab", targetTab);
    next.delete("memoryId");
    next.delete("memoryScope");
    if (memorySource) next.set("memorySource", memorySource);
    else next.delete("memorySource");
    if (targetTab !== "recalls") {
      next.delete("recallView");
      next.delete("recallCursor");
      next.delete("recallId");
    } else {
      next.delete("recallView");
    }
    setParams(next);
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button type="button" variant="outline" size="sm">
          <Info aria-hidden="true" className="size-3.5" />
          {t("skybot.scopeGuide.button")}
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-96 max-w-full space-y-3 p-4">
        <div className="space-y-1">
          <h2 className="text-sm font-semibold">{t("skybot.scopeGuide.title")}</h2>
          <p className="text-xs leading-5 text-muted-foreground">{t("skybot.scopeGuide.subtitle")}</p>
        </div>

        <div className="space-y-2.5">
          <div className="space-y-1.5 rounded-lg border border-border p-3">
            <div className="flex items-center justify-between gap-2">
              <Badge tone="info">{t("skybot.scopeGuide.personalTitle")}</Badge>
              <Button type="button" variant="link" size="inline" onClick={() => navigateScope("about")}>
                {t("skybot.scopeGuide.personalAction")}
              </Button>
            </div>
            <p className="text-xs leading-5 text-muted-foreground">{t("skybot.scopeGuide.personalDetail")}</p>
          </div>

          <div className="space-y-1.5 rounded-lg border border-border p-3">
            <div className="flex items-center justify-between gap-2">
              <Badge tone="muted">{t("skybot.scopeGuide.workspaceTitle")}</Badge>
              <Button type="button" variant="link" size="inline" onClick={() => navigateScope("recalls")}>
                {t("skybot.scopeGuide.workspaceAction")}
              </Button>
            </div>
            <p className="text-xs leading-5 text-muted-foreground">{t("skybot.scopeGuide.workspaceDetail")}</p>
          </div>

          <div className="space-y-1.5 rounded-lg border border-border p-3">
            <div className="flex items-center justify-between gap-2">
              <Badge tone="assistant">{t("skybot.scopeGuide.projectTitle")}</Badge>
              <Button type="button" variant="link" size="inline" onClick={() => navigateScope("memory", "project")}>
                {t("skybot.scopeGuide.projectAction")}
              </Button>
            </div>
            <p className="text-xs leading-5 text-muted-foreground">{t("skybot.scopeGuide.projectDetail")}</p>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
