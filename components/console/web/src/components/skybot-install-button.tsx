import { Check, ChevronDown, ExternalLink, KeyRound, LoaderCircle, Plus, Trash2 } from "lucide-react";
import { Link } from "react-router-dom";
import { HTTPClientError } from "../lib/http-api";
import {
  useSkybotCapabilities,
  useSkybotCapabilityMutations,
  type SkybotCapabilityKind,
  type SkybotInstalledCapability,
} from "../lib/skybot-capabilities-api";
import { Button } from "./ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./ui/dropdown-menu";
import { useI18n } from "./use-i18n";

function connectorTarget(item: SkybotInstalledCapability): string {
  const prefix = item.sourceType === "capability" ? "registry:" : "mcp:";
  return `${prefix}${item.id}`;
}

export function SkybotInstallButton({
  kind,
  id,
  name,
  workspaceId,
  compact = false,
}: {
  kind: SkybotCapabilityKind;
  id: string;
  name: string;
  workspaceId: string;
  compact?: boolean;
}) {
  const { t, formatError } = useI18n();
  const snapshot = useSkybotCapabilities(workspaceId);
  const { install, uninstall } = useSkybotCapabilityMutations(workspaceId);
  const installed = snapshot.data?.items.find(
    (entry) => entry.kind === kind && entry.id === id,
  );
  const pending =
    (install.isPending && install.variables?.id === id && install.variables?.kind === kind) ||
    (uninstall.isPending && uninstall.variables?.id === id && uninstall.variables?.kind === kind);
  const activeError =
    (install.isError && install.variables?.id === id && install.error) ||
    (uninstall.isError && uninstall.variables?.id === id && uninstall.error) ||
    null;

  const size = compact ? "xs" : "default";
  const manageHref = `/w/${encodeURIComponent(workspaceId)}/development-environments?tab=extensions`;

  if (!installed) {
    return (
      <div className="inline-flex min-w-0 items-center gap-1.5">
        <Button
          type="button"
          size={size}
          variant={compact ? "outline" : "default"}
          disabled={pending}
          aria-label={t("skybot.capabilities.installNamed", { name })}
          onClick={() => install.mutate({ kind, id })}
        >
          {pending ? (
            <LoaderCircle size={13} className="animate-spin" aria-hidden="true" />
          ) : (
            <Plus size={13} aria-hidden="true" />
          )}
          <span>
            {t(pending ? "skybot.capabilities.installing" : "skybot.capabilities.installAction")}
          </span>
        </Button>
        {activeError && (
          <span role="alert" className="max-w-44 truncate text-xs text-destructive">
            {activeError instanceof HTTPClientError && activeError.status === 409
              ? t("skybot.capabilities.reservedSkillError")
              : formatError(activeError, "skybot.capabilities.operationFailed")}
          </span>
        )}
      </div>
    );
  }

  const connectorsHref = `/w/${encodeURIComponent(workspaceId)}/connectors?connector=${encodeURIComponent(connectorTarget(installed))}`;

  return (
    <div className="inline-flex min-w-0 items-center gap-1">
      {kind === "mcp" && installed.status === "auth_required" && (
        <Button asChild type="button" size={size} variant="outline">
          <Link to={connectorsHref} aria-label={t("skybot.capabilities.authorizeNamed", { name })}>
            <KeyRound size={12} aria-hidden="true" />
            <span>{t("skybot.capabilities.authorizeAction")}</span>
          </Link>
        </Button>
      )}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            type="button"
            size={size}
            variant="secondary"
            disabled={pending}
            aria-label={t("skybot.capabilities.installedMenuFor", { name })}
          >
            {pending ? (
              <LoaderCircle size={12} className="animate-spin" aria-hidden="true" />
            ) : (
              <Check size={12} aria-hidden="true" />
            )}
            <span>
              {t(
                installed.enabled
                  ? "skybot.capabilities.installed"
                  : "skybot.capabilities.installedDisabled",
              )}
            </span>
            <ChevronDown size={11} aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {kind === "mcp" && (
            <DropdownMenuItem asChild>
              <Link to={connectorsHref}>
                <KeyRound size={14} aria-hidden="true" />
                {t("skybot.capabilities.authorizeAction")}
              </Link>
            </DropdownMenuItem>
          )}
          <DropdownMenuItem asChild>
            <Link to={manageHref}>
              <ExternalLink size={14} aria-hidden="true" />
              {t("skybot.capabilities.manageInCloud")}
            </Link>
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            variant="destructive"
            disabled={pending}
            onSelect={() => uninstall.mutate({ kind, id })}
          >
            <Trash2 size={14} aria-hidden="true" />
            {t("skybot.capabilities.uninstallAction")}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {activeError && (
        <span role="alert" className="max-w-44 truncate text-xs text-destructive">
          {formatError(activeError, "skybot.capabilities.operationFailed")}
        </span>
      )}
    </div>
  );
}
