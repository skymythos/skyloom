import { useIsMutating } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router-dom";
import type { RefObject } from "react";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { useI18n } from "../components/use-i18n";
import type { AuthIdentity } from "../lib/types";
import { personalModelConnectorId } from "../lib/skybot-personal-models";
import { ConnectorCredentialDialog } from "./connector-credential-dialog";
import { ConnectorCategoryBadge, ConnectorStatusBadge, connectorStatusBadgeTone } from "./connectors/connector-dialog-chrome";
import { useConnectorDrafts } from "./connector-drafts";
import { MCPConnectorDetail } from "./connector-mcp-detail";
import { PersonalOAuthDialog } from "./connector-personal-detail";
import { ConnectorLogo, connectorStatusText, useConnectorLabels } from "./connector-presentation";
import { TrackerCredentialDialog } from "./tracker-credential-dialog";
import type { ConnectorEntry, MCPConnector } from "./connector-types";
import { SkybotSubscriptionDialog } from "./skybot-subscription-dialog";

type DetailDialogProps = {
  entry: ConnectorEntry;
  userId: string;
  workspaceId: string;
  identity: AuthIdentity;
  workspaceName: string;
  organizationId: string;
  onClose: () => void;
  fallbackFocusRef: RefObject<HTMLElement | null>;
  onAuthorizationUpdated?: () => void;
  importReturn?: string;
};

export function ConnectorListDialog(props: DetailDialogProps) {
  const { entry, userId, workspaceId, identity, workspaceName, organizationId, onClose, fallbackFocusRef, onAuthorizationUpdated, importReturn } = props;
  const navigate = useNavigate();
  if (entry.id === personalModelConnectorId) {
    return (
      <SkybotSubscriptionDialog
        key={`${userId}/${workspaceId}`}
        userId={userId}
        workspaceId={workspaceId}
        onOpenClaude={() => { onClose(); navigate(`/w/${encodeURIComponent(workspaceId)}/chat?mode=agent&claudeCode=1`); }}
        onOpenCodex={() => { onClose(); navigate(`/w/${encodeURIComponent(workspaceId)}/chat?mode=agent&codex=1`); }}
        onOpenQwen={() => { onClose(); navigate(`/w/${encodeURIComponent(workspaceId)}/chat?mode=agent&qwenCode=1`); }}
        onOpenAgy={() => { onClose(); navigate(`/w/${encodeURIComponent(workspaceId)}/chat?mode=agent&agy=1`); }}
        onClose={onClose}
        fallbackFocusRef={fallbackFocusRef}
      />
    );
  }
  if (entry.kind === "tracker") {
    return <TrackerCredentialDialog entry={entry} userId={userId} workspaceName={workspaceName} onClose={onClose} fallbackFocusRef={fallbackFocusRef} />;
  }
  if (entry.kind === "git" || entry.kind === "model") {
    return (
      <ConnectorCredentialDialog
        entry={entry}
        userId={userId}
        workspaceId={workspaceId}
        identity={identity}
        workspaceName={workspaceName}
        events={{ workspaceId, identity }}
        onAuthorizationUpdated={onAuthorizationUpdated}
        onClose={onClose}
        fallbackFocusRef={fallbackFocusRef}
      />
    );
  }
  if (entry.kind === "enterprise" || entry.kind === "custom") {
    return (
      <PersonalOAuthDialog
        entry={entry}
        workspaceId={workspaceId}
        userId={userId}
        identity={identity}
        workspaceName={workspaceName}
        organizationId={organizationId}
        importReturn={importReturn}
        onAuthorizationUpdated={onAuthorizationUpdated}
        onClose={onClose}
        fallbackFocusRef={fallbackFocusRef}
      />
    );
  }
  return <ServiceDialog entry={entry} workspaceId={workspaceId} userId={userId} workspaceName={workspaceName} importReturn={importReturn} onClose={onClose} fallbackFocusRef={fallbackFocusRef} />;
}

/** 写请求由原详情拥有；外壳只负责关闭保护与稳定回焦。 */
function ServiceDialog({
  entry,
  workspaceId,
  userId,
  workspaceName,
  onClose,
  fallbackFocusRef,
  importReturn,
}: {
  entry: MCPConnector;
  workspaceId: string;
  userId: string;
  workspaceName: string;
  importReturn?: string;
  onClose: () => void;
  fallbackFocusRef: RefObject<HTMLElement | null>;
}) {
  const { t } = useI18n();
  const labels = useConnectorLabels();
  const drafts = useConnectorDrafts();
  const connectorPending = useIsMutating({ mutationKey: ["connector-write", drafts.scope] }) > 0;
  const environmentPending = useIsMutating({ mutationKey: ["personal-environment-write", userId] }) > 0;
  const pending = connectorPending || environmentPending;
  const statusLabel = connectorStatusText(t, entry.status, { oauth: labels.method(entry) === t("connectors.oauth") });

  return (
    <Dialog
      open
      title={entry.name}
      onClose={onClose}
      busy={pending}
      closeDisabled={pending}
      fallbackFocusRef={fallbackFocusRef}
      className="w-full max-w-5xl"
      bodyClassName="text-sm leading-5"
      headerLeading={<ConnectorLogo entry={entry} size="md" />}
      titleAside={
        <>
          <ConnectorCategoryBadge>{labels.publisher(entry) || labels.kind(entry)}</ConnectorCategoryBadge>
          <ConnectorStatusBadge tone={connectorStatusBadgeTone(entry.status)} label={statusLabel} />
        </>
      }
      description={entry.description || undefined}
      footer={
        <>
          {importReturn && !pending && (
            <Button asChild variant="outline">
              <Link to={importReturn}>{t("skybot.import.returnResult")}</Link>
            </Button>
          )}
          <Button variant="outline" disabled={pending} onClick={onClose}>
            {t("common.close")}
          </Button>
        </>
      }
    >
      <MCPConnectorDetail entry={entry} workspaceId={workspaceId} userId={userId} workspaceName={workspaceName} />
    </Dialog>
  );
}
