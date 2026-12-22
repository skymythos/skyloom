import { cloneElement, isValidElement, type ReactElement, type ReactNode } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { PageColumn, PageFrame, PageState } from "./product/page";
import { Button } from "./ui/button";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";
import { useI18n } from "./use-i18n";
import { usePermissions, type PermissionKey } from "../lib/permissions";

export function RequirePermission({
  permission,
  anyOf,
  scope = "workspace",
  workspaceId: propWorkspaceId,
  embedded = false,
  children,
}: {
  permission?: PermissionKey;
  anyOf?: readonly PermissionKey[];
  scope?: "workspace" | "platform";
  workspaceId?: string;
  embedded?: boolean;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const params = useParams();
  const workspaceId = propWorkspaceId ?? params.workspaceId ?? "";
  const perms = usePermissions(workspaceId);

  if (perms.isLoading) {
    const loadingState = <PageState kind="loading" title={t("common.loading")} />;
    if (embedded) return loadingState;
    return (
      <PageFrame data-slot="permission-guard-loading">
        <PageColumn variant="settings">{loadingState}</PageColumn>
      </PageFrame>
    );
  }

  const required = anyOf ?? (permission ? [permission] : []);
  const allowed = required.length === 0
    ? true
    : scope === "platform"
      ? perms.canAnyPlatform(required)
      : perms.canAnyWorkspace(required);

  if (!allowed) {
    const deniedState = (
      <PageState
        kind="error"
        title={t("rbac.denied.title")}
        description={t("rbac.denied.description")}
        action={
          <Button
            variant="outline"
            onClick={() => navigate(workspaceId ? `/w/${encodeURIComponent(workspaceId)}/chat` : "/")}
          >
            {t("rbac.action.backHome")}
          </Button>
        }
      />
    );
    if (embedded) return deniedState;
    return (
      <PageFrame data-slot="permission-denied-page">
        <PageColumn variant="settings">{deniedState}</PageColumn>
      </PageFrame>
    );
  }

  return <>{children}</>;
}

export function ActionGuard({
  mode = "hide",
  allowed: explicitAllowed,
  permission,
  scope = "workspace",
  workspaceId: propWorkspaceId,
  reason,
  children,
}: {
  mode?: "hide" | "disable";
  allowed?: boolean;
  permission?: PermissionKey;
  scope?: "workspace" | "platform";
  workspaceId?: string;
  reason?: string;
  children: ReactElement;
}) {
  const params = useParams();
  const workspaceId = propWorkspaceId ?? params.workspaceId ?? "";
  const perms = usePermissions(workspaceId);

  const allowed = explicitAllowed !== undefined
    ? explicitAllowed
    : !permission
      ? true
      : scope === "platform"
        ? perms.canPlatform(permission)
        : perms.canWorkspace(permission);

  if (allowed) {
    return children;
  }

  if (mode === "hide") {
    return null;
  }

  const disabledChild = isValidElement(children)
    ? cloneElement(children as ReactElement<{ disabled?: boolean; onClick?: unknown }>, {
      disabled: true,
      onClick: undefined,
    })
    : children;

  if (!reason) {
    return <span className="inline-flex cursor-not-allowed">{disabledChild}</span>;
  }

  return (
    <TooltipProvider delayDuration={180}>
      <Tooltip>
        <TooltipTrigger asChild>
          <span className="inline-flex cursor-not-allowed rounded-md" tabIndex={0} aria-disabled="true" aria-label={reason}>
            {disabledChild}
          </span>
        </TooltipTrigger>
        <TooltipContent side="top" sideOffset={6}>
          {reason}
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  );
}
