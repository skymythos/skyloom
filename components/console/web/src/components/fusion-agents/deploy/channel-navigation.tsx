import { MessageSquare, Terminal } from "lucide-react";
import { Link } from "react-router-dom";
import type { AutopilotIMChannelBinding } from "../../../api/generated/models";
import { cn } from "../../../lib/utils";
import { PageSection } from "../../product/page";
import { Badge } from "../../ui/badge";
import { Button } from "../../ui/button";
import { useI18n } from "../../use-i18n";
import type { IMPlatform } from "./im-platforms";

export function ChannelNavigation({ workspaceId, platforms, bindings, enabledProviderIds, openApiEnabled, activeChannel, loading, error, onRetry, onSelect, detail = false, busy = false }: {
  workspaceId: string;
  platforms: readonly IMPlatform[];
  bindings: Map<string, AutopilotIMChannelBinding>;
  enabledProviderIds: Set<string>;
  openApiEnabled: boolean;
  activeChannel: string;
  loading: boolean;
  error: boolean;
  onRetry: () => void;
  onSelect: (channel: string) => void;
  detail?: boolean;
  busy?: boolean;
}) {
  const { t } = useI18n();
  const feedback = error ? (
    <div className="grid gap-1 px-2.5 py-1.5">
      <p role="alert" className="text-xs text-destructive">{t("autopilot.editor.imLoadFailed")}</p>
      <Button type="button" variant="ghost" size="xs" className="w-fit" onClick={onRetry}>{t("common.retry")}</Button>
    </div>
  ) : !loading && platforms.length === 0 ? (
    <div className="grid gap-1 px-2.5 py-1.5">
      <p className="text-xs text-muted-foreground">{t("autopilot.editor.imEmptyHint")}</p>
      <Link className="inline-flex w-fit items-center text-xs font-medium text-foreground underline underline-offset-4 hover:text-muted-foreground"
        to={`/w/${encodeURIComponent(workspaceId)}/settings?section=platform-im`}>{t("autopilot.editor.imGoConfigure")}</Link>
    </div>
  ) : null;
  const loadingMessage = loading && platforms.length === 0
    ? <p role="status" className="px-2.5 py-1.5 text-xs text-muted-foreground">{t("autopilot.editor.imLoading")}</p>
    : null;
  const badge = (binding?: AutopilotIMChannelBinding, enabledOnOrg = false) => (
    <Badge tone={binding?.enabled ? "success" : binding ? "muted" : enabledOnOrg ? "info" : "muted"}>
      {t(binding ? (binding.enabled ? "autopilot.editor.imBoundBadge" : "autopilot.editor.imDisabledBadge") : "autopilot.editor.imUnboundBadge")}
    </Badge>
  );
  const apiBadge = <Badge tone={openApiEnabled ? "success" : "muted"}>
    {t(openApiEnabled ? "autopilot.editor.openApiEnabledBadge" : "autopilot.editor.openApiDisabledBadge")}
  </Badge>;

  if (detail) {
    return (
      <PageSection variant="plain" title={t("managedChannels.intakeTitle")}>
        <div className="divide-y divide-border rounded-lg border border-border">
          <div className="flex items-center gap-3 p-4">
            <Terminal className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
            <div className="min-w-0 flex-1"><p className="text-sm font-medium text-foreground">{t("autopilot.editor.openApiTab")}</p>
              <p className="text-xs text-muted-foreground">{t("autopilot.editor.openApiDesc")}</p></div>
            {apiBadge}
            <Button type="button" variant="outline" size="sm" disabled={busy}
              aria-label={t("managedChannels.configureNamed", { name: t("autopilot.editor.openApiTab") })}
              onClick={() => onSelect("openapi")}>{t("managedChannels.configure")}</Button>
          </div>
          {platforms.map((platform) => {
            const binding = bindings.get(platform.id);
            return <div key={platform.id} className="flex items-center gap-3 p-4">
              <MessageSquare className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              <div className="min-w-0 flex-1"><p className="text-sm font-medium text-foreground">{t(platform.labelKey)}</p>
                <p className="text-xs text-muted-foreground">{binding?.botName || t("autopilot.editor.imProviderDesc", { provider: t(platform.labelKey) })}{binding?.statusText ? ` · ${binding.statusText}` : ""}</p></div>
              {badge(binding, enabledProviderIds.has(platform.id))}
              <Button type="button" variant="outline" size="sm" disabled={busy}
                aria-label={t("managedChannels.configureNamed", { name: t(platform.labelKey) })}
                onClick={() => onSelect(platform.id)}>{t("managedChannels.configure")}</Button>
            </div>;
          })}
          {(loadingMessage || feedback) && <div className="p-2">{loadingMessage}{feedback}</div>}
        </div>
      </PageSection>
    );
  }
  return (
    <div className="grid content-start gap-1 rounded-lg border border-border bg-muted/20 p-2">
      <Button type="button" variant={activeChannel === "openapi" ? "secondary" : "ghost"} size="sm"
        className={cn("h-auto w-full justify-between px-2.5 py-2 font-normal", activeChannel === "openapi" && "font-medium")}
        onClick={() => onSelect("openapi")}>
        <span className="flex items-center gap-2"><Terminal className="size-3.5" aria-hidden="true" />{t("autopilot.editor.openApiTab")}</span>{apiBadge}
      </Button>
      <p className="px-2.5 pt-2 pb-1 text-xs font-medium text-muted-foreground">{t("autopilot.editor.imSectionLabel")}</p>
      {loadingMessage}
      {platforms.map((platform) => (
        <Button key={platform.id} type="button" variant={activeChannel === platform.id ? "secondary" : "ghost"} size="sm"
          className={cn("h-auto w-full justify-between px-2.5 py-2 font-normal", activeChannel === platform.id && "font-medium")}
          onClick={() => onSelect(platform.id)}>
          <span className="flex items-center gap-2"><MessageSquare className="size-3.5" aria-hidden="true" />{t(platform.labelKey)}</span>
          {badge(bindings.get(platform.id), enabledProviderIds.has(platform.id))}
        </Button>
      ))}
      {feedback}
    </div>
  );
}
