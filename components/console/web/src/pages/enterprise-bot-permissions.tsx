import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { ChevronDown, Copy } from "lucide-react";
import { useI18n } from "../components/use-i18n";
import { Button } from "../components/ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../components/ui/disclosure";
import { LocalizedError } from "../lib/i18n-errors";
import { copyTextOrThrow } from "../lib/clipboard";
import { LARK_BOT_RECOMMENDED_PERMISSIONS, LARK_BOT_RECOMMENDED_PERMISSIONS_JSON } from "../lib/lark-bot-permissions";

export function EnterpriseBotPermissions({ providerLabel }: { providerLabel: string }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const copy = useMutation({
    mutationKey: ["enterprise-bot-permissions-copy"],
    networkMode: "always",
    meta: { feedback: { success: "settings.enterpriseBotPermissions.copied", error: "toast" } },
    mutationFn: async () => {
      try {
        await copyTextOrThrow(LARK_BOT_RECOMMENDED_PERMISSIONS_JSON);
      } catch {
        throw new LocalizedError("settings.enterpriseBotPermissions.copyFailed");
      }
    },
    onError: () => setOpen(true),
  });
  return <div className="mt-3 min-w-0 space-y-2 pl-7" data-slot="enterprise-bot-permissions">
    <p className="text-xs font-medium text-foreground">{t("settings.enterpriseBotPermissions.title")}</p>
    <p className="text-xs leading-5 text-muted-foreground">{t("settings.enterpriseBotPermissions.description", { provider: providerLabel })}</p>
    <DisclosureRoot open={open} onOpenChange={setOpen} className="min-w-0 space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="outline" size="sm" onClick={() => copy.mutate()}><Copy className="size-3" aria-hidden="true" />{t("settings.enterpriseBotPermissions.copy")}</Button>
        <DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm"><ChevronDown className={`size-3 ${open ? "rotate-180" : ""}`} aria-hidden="true" />{t(open ? "settings.enterpriseBotPermissions.hide" : "settings.enterpriseBotPermissions.view")}</Button></DisclosureTrigger>
        <span className="text-xs text-muted-foreground">{t("settings.enterpriseBotPermissions.counts", { tenant: LARK_BOT_RECOMMENDED_PERMISSIONS.scopes.tenant.length, user: LARK_BOT_RECOMMENDED_PERMISSIONS.scopes.user.length })}</span>
      </div>
      <DisclosureContent>
        <pre role="region" aria-label={t("settings.enterpriseBotPermissions.jsonLabel")} tabIndex={0} className="max-h-80 max-w-full overflow-auto overscroll-contain rounded-xl border border-border bg-muted/40 p-3 font-mono text-xs leading-5 text-foreground outline-none focus-visible:ring-3 focus-visible:ring-focus-soft"><code>{LARK_BOT_RECOMMENDED_PERMISSIONS_JSON}</code></pre>
      </DisclosureContent>
    </DisclosureRoot>
  </div>;
}
