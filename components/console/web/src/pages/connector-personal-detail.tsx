import { useState, type RefObject } from "react";
import { useIsMutating, useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { useI18n } from "../components/use-i18n";
import { beginCustomConnectorAuthorization, beginEnterpriseContentGrant, revokeCustomConnectorAuthorization, revokeEnterpriseConnection } from "../lib/http-api";
import type { AuthIdentity, CustomConnectorAuthorizationStatus, EnterpriseContentConnection } from "../lib/types";
import {
  ConnectorCategoryBadge,
  ConnectorIdentityValue,
  ConnectorInfoCard,
  ConnectorMetaCard,
  ConnectorMetaItem,
  ConnectorStatusBadge,
  ConnectorWarningBanner,
} from "./connectors/connector-dialog-chrome";
import { connectorDraftKey, useConnectorDrafts } from "./connector-drafts";
import { connectorOAuthReturnTo, useConnectorOAuth } from "./connector-oauth";
import { ConnectorLogo, useConnectorLabels } from "./connector-presentation";
import { connectorKeys, type OrdinaryConnector } from "./connector-types";
import { CredentialDetail } from "./connector-credential-dialog";
import { TrackerCredentialDetail } from "./tracker-credential-dialog";

type DetailProps = {
  entry: OrdinaryConnector;
  workspaceId: string;
  userId: string;
  identity?: AuthIdentity;
  workspaceName: string;
  organizationId: string;
  onAuthorizationUpdated?: () => void;
};
type OAuthEntry = Extract<OrdinaryConnector, { kind: "enterprise" | "custom" }>;
type OAuthDialogProps = Omit<DetailProps, "entry"> & {
  entry: OAuthEntry;
  importReturn?: string;
  onClose: () => void;
  fallbackFocusRef: RefObject<HTMLElement | null>;
};
type OAuthRemove =
  | { kind: "enterprise"; connectionId: string; workspaceId: string; userId: string; draftKey: string; name: string }
  | { kind: "custom"; connectorId: string; revision: number; workspaceId: string; userId: string; draftKey: string; name: string };
type OAuthResult = { kind: "enterprise" } | { kind: "custom"; status: CustomConnectorAuthorizationStatus };

/** 详情只接收当前 catalog 快照；保存变量固定目标与版本，切换列表项不影响晚到响应。 */
export function PersonalConnectorDetail({ entry, workspaceId, userId, identity, workspaceName, organizationId, onAuthorizationUpdated }: DetailProps) {
  return <div className="grid min-w-0 gap-4" data-slot="personal-connector-detail">
    {entry.kind === "git" || entry.kind === "model"
      ? <CredentialDetail entry={entry} userId={userId} workspaceId={workspaceId} identity={identity} workspaceName={workspaceName} onAuthorizationUpdated={onAuthorizationUpdated} />
      : entry.kind === "tracker"
        ? <TrackerCredentialDetail entry={entry} userId={userId} />
        : <OAuthDetail entry={entry} workspaceId={workspaceId} userId={userId} identity={identity} workspaceName={workspaceName} organizationId={organizationId} onAuthorizationUpdated={onAuthorizationUpdated} />}
  </div>;
}

export function PersonalOAuthDialog({
  entry,
  workspaceId,
  userId,
  identity,
  workspaceName,
  organizationId,
  importReturn,
  onAuthorizationUpdated,
  onClose,
  fallbackFocusRef,
}: OAuthDialogProps) {
  const { t } = useI18n();
  const labels = useConnectorLabels();
  const state = usePersonalOAuth(entry, workspaceId, userId, organizationId, onAuthorizationUpdated);
  const description = entry.kind === "enterprise" ? t("connectors.personal.enterpriseUsage") : entry.description || t("connectors.personal.customUsage");

  return (
    <Dialog
      open
      title={entry.name}
      onClose={onClose}
      busy={state.pending}
      closeDisabled={state.pending}
      fallbackFocusRef={fallbackFocusRef}
      headerLeading={<ConnectorLogo entry={entry} size="md" />}
      titleAside={
        <>
          <ConnectorCategoryBadge>{labels.kind(entry)}</ConnectorCategoryBadge>
          <ConnectorStatusBadge tone={state.statusTone} label={state.statusLabel} />
        </>
      }
      description={description}
      footerClassName="justify-between"
      bodyClassName="text-sm leading-5"
      footer={
        <>
          {state.canRevoke ? (
            <Button variant="destructive-ghost" disabled={state.pending} onClick={state.openRevoke}>
              {t("connectors.personal.revoke")}
            </Button>
          ) : (
            <span />
          )}
          <div className="flex flex-wrap items-center gap-2.5">
            {importReturn && !state.pending && (
              <Button asChild variant="outline">
                <Link to={importReturn}>{t("skybot.import.returnResult")}</Link>
              </Button>
            )}
            <Button variant="outline" disabled={state.pending} onClick={onClose}>
              {t("common.close")}
            </Button>
            <Button
              variant={entry.status === "connected" && !state.expired ? "outline" : "default"}
              disabled={!state.canAuthorize || state.oauth.pending || state.pending}
              onClick={state.begin}
            >
              {state.oauth.pending
                ? t("connectors.personal.authorizing")
                : t(state.reauthorize ? "connectors.personal.reauthorizeAction" : "connectors.personal.authorize")}
            </Button>
          </div>
        </>
      }
    >
      <fieldset disabled={entry.status === "unknown" || entry.status === "loading"} className="min-w-0 space-y-4 border-0 p-0">
        <PersonalOAuthBody
          entry={entry}
          workspaceId={workspaceId}
          userId={userId}
          identity={identity}
          workspaceName={workspaceName}
          state={state}
        />
      </fieldset>
    </Dialog>
  );
}

function WriteError({ onRefresh }: { onRefresh: () => void }) {
  const { t } = useI18n();
  return <div className="flex flex-wrap items-center gap-2 text-xs" role="alert"><span className="text-destructive">{t("connectors.personal.writeFailed")}</span><Button variant="outline" size="sm" onClick={onRefresh}>{t("connectors.personal.refresh")}</Button></div>;
}

function RevokeDialog({ name, pending, onClose, onConfirm }: { name?: string; pending: boolean; onClose: () => void; onConfirm: () => void }) {
  const { t } = useI18n();
  return <Dialog layer="nested" tone="warning" open={Boolean(name)} title={t("connectors.personal.revokeTitle")} busy={pending} closeDisabled={pending} onClose={onClose} footer={<><Button variant="outline" disabled={pending} onClick={onClose}>{t("connectors.personal.cancel")}</Button><Button variant="destructive" disabled={pending} onClick={onConfirm}>{t("connectors.personal.revoke")}</Button></>}>
    <p className="text-xs leading-5 text-muted-foreground">{name} — {t("connectors.personal.revokeHelp")}</p>
  </Dialog>;
}

function usePersonalOAuth(entry: OAuthEntry, workspaceId: string, userId: string, organizationId: string, onAuthorizationUpdated?: () => void) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const drafts = useConnectorDrafts();
  const draftKey = connectorDraftKey(entry.kind, entry.id);
  const queryKey = entry.kind === "enterprise" ? connectorKeys.enterprise(workspaceId, userId) : connectorKeys.custom(workspaceId, userId);
  const oauth = useConnectorOAuth(async () => {
    await queryClient.invalidateQueries({ queryKey });
    if (entry.kind !== "enterprise") return;
    const next = queryClient.getQueryData<EnterpriseContentConnection[]>(queryKey)?.find(item => item.ownerUserId === userId && item.provider === entry.provider.id && item.status === "active");
    if (next && (next.id !== entry.connection?.id || next.revision !== entry.connection?.revision || next.updatedAt !== entry.connection?.updatedAt)) onAuthorizationUpdated?.();
  }, draftKey);
  const [revokeTarget, setRevokeTarget] = useState<OAuthRemove | null>(null);
  const pending = useIsMutating({ mutationKey: ["connector-write", drafts.scope, draftKey] }) > 0;
  const known = entry.status !== "loading" && entry.status !== "unknown";
  const connection = entry.kind === "enterprise" ? entry.connection : undefined;
  const authorization = entry.kind === "custom" ? entry.authorization : undefined;
  const expired = authorization?.expiresAt ? Date.parse(authorization.expiresAt) <= Date.now() : false;
  const canRevoke = known && (entry.kind === "enterprise" ? Boolean(connection && connection.status !== "revoked") : Boolean(authorization && authorization.revision > 0));
  const provider = entry.kind === "enterprise" ? entry.provider.id : undefined;
  const canAuthorize = known && (entry.kind === "custom" || provider === "lark" || provider === "feishu" || provider === "slack");
  const reauthorize = entry.status === "connected" || entry.status === "reauthorize" || expired;
  const statusTone: "success" | "warning" | "muted" = expired || entry.status === "reauthorize"
    ? "warning"
    : known && entry.status === "connected"
      ? "success"
      : "muted";
  const statusLabel = expired
    ? t("connectors.personal.expired")
    : entry.status === "reauthorize"
      ? t("connectors.personal.reauthorize")
      : known
        ? t(entry.status === "connected" ? "connectors.personal.connected" : "connectors.personal.disconnected")
        : t("connectors.personal.statusUnavailable");
  const begin = () => {
    if (!canAuthorize || oauth.pending || pending) return;
    beginAuthorization(entry, workspaceId, organizationId, oauth.start);
  };
  const remove = useMutation({
    mutationKey: ["connector-write", drafts.scope, draftKey],
    mutationFn: async (input: OAuthRemove): Promise<OAuthResult> => {
      if (input.kind === "enterprise") {
        await revokeEnterpriseConnection(input.connectionId);
        return { kind: "enterprise" };
      }
      return { kind: "custom", status: await revokeCustomConnectorAuthorization(input.workspaceId, input.connectorId, input.revision) };
    },
    onSuccess: (next, input) => {
      if (next.kind === "custom") queryClient.setQueryData<CustomConnectorAuthorizationStatus[]>(connectorKeys.custom(input.workspaceId, input.userId), current => upsertAuthorization(current, next.status));
      else void queryClient.invalidateQueries({ queryKey: connectorKeys.enterprise(input.workspaceId, input.userId) });
      drafts.discard(input.draftKey);
      setRevokeTarget(null);
    },
  });
  const openRevoke = () => {
    if (!canRevoke) return;
    if (entry.kind === "enterprise" && connection) setRevokeTarget({ kind: "enterprise", connectionId: connection.id, workspaceId, userId, draftKey, name: entry.name });
    if (entry.kind === "custom" && authorization) setRevokeTarget({ kind: "custom", connectorId: entry.definition.id, revision: authorization.revision, workspaceId, userId, draftKey, name: entry.name });
  };
  return {
    queryClient,
    queryKey,
    oauth,
    revokeTarget,
    setRevokeTarget,
    pending,
    known,
    connection,
    expired,
    canRevoke,
    provider,
    canAuthorize,
    reauthorize,
    statusTone,
    statusLabel,
    begin,
    remove,
    openRevoke,
  };
}

function PersonalOAuthBody({
  entry,
  userId,
  identity,
  workspaceName,
  workspaceId,
  state,
}: {
  entry: OAuthEntry;
  userId: string;
  identity?: AuthIdentity;
  workspaceName: string;
  workspaceId: string;
  state: ReturnType<typeof usePersonalOAuth>;
}) {
  const { t } = useI18n();
  const { oauth, known, connection, expired, provider, canAuthorize, remove, revokeTarget, setRevokeTarget, pending, queryClient, queryKey } = state;

  return (
    <>
      {(expired || entry.status === "reauthorize") && (
        <ConnectorWarningBanner>{t("connectors.personal.reauthorizeBanner")}</ConnectorWarningBanner>
      )}
      <ConnectorMetaCard title={t("connectors.personal.connectionInfo")}>
        <ConnectorMetaItem label={t("connectors.personal.account")}>
          <ConnectorIdentityValue userId={userId} identity={identity} />
        </ConnectorMetaItem>
        <ConnectorMetaItem label={t("connectors.personal.workspace")}>
          {workspaceName || workspaceId}
        </ConnectorMetaItem>
        <ConnectorMetaItem label={t("connectors.personal.authMethod")}>
          {t("connectors.oauth")}
        </ConnectorMetaItem>
        {entry.kind === "enterprise" && (
          connection?.externalTenantId ? (
            <ConnectorMetaItem
              label={t("connectors.personal.tenant")}
              mono
              copyValue={connection.externalTenantId}
              copyLabel={t("connectors.personal.tenant")}
            >
              {connection.externalTenantId}
            </ConnectorMetaItem>
          ) : (
            <ConnectorMetaItem label={t("connectors.personal.tenant")}>
              <span className="font-normal text-muted-foreground">{t("connectors.personal.tenantPending")}</span>
            </ConnectorMetaItem>
          )
        )}
        {entry.kind === "custom" && (
          <ConnectorMetaItem label={t("connectors.personal.environmentName")} span={2}>
            <code className="rounded-md border border-border-card bg-surface-card px-2 py-0.5 font-mono text-xs text-foreground">
              {entry.definition.environmentName}
            </code>
            <span className="font-normal text-muted-foreground">{t("connectors.personal.environmentHint")}</span>
          </ConnectorMetaItem>
        )}
      </ConnectorMetaCard>
      {entry.kind === "enterprise" && (provider === "lark" || provider === "feishu") && (
        <ConnectorInfoCard
          title={t("connectors.personal.grantGuideTitle")}
          items={[
            { label: t("connectors.personal.grantEffectLabel"), text: t("connectors.personal.larkCLIGrantEffect") },
            { label: t("connectors.personal.grantScopeLabel"), text: t("connectors.personal.larkCLIGrantScope") },
          ]}
        />
      )}
      {!canAuthorize && (
        <p role="status" className="text-xs text-muted-foreground">
          {known ? t("connectors.personal.providerUnavailable") : t("connectors.personal.statusUnavailable")}
        </p>
      )}
      {oauth.url && (
        <p className="text-xs">
          <a className="text-primary underline" href={oauth.url} target="_blank" rel="noopener noreferrer">
            {t("connectors.personal.oauthFallback")}
          </a>
        </p>
      )}
      {oauth.error != null && (
        <p role="alert" className="text-xs text-destructive">
          {t(entry.kind === "enterprise" && (provider === "lark" || provider === "feishu") && typeof oauth.error === "object" && "code" in oauth.error && oauth.error.code === "enterprise_connector.application_scope_missing"
            ? "connectors.personal.applicationScopeMissing"
            : "connectors.personal.oauthFailed")}
        </p>
      )}
      {remove.isError && <WriteError onRefresh={() => void queryClient.invalidateQueries({ queryKey })} />}
      <RevokeDialog
        name={revokeTarget?.name}
        pending={remove.isPending}
        onClose={() => setRevokeTarget(null)}
        onConfirm={() => { if (revokeTarget && !pending) remove.mutate(revokeTarget); }}
      />
    </>
  );
}

function OAuthDetail({ entry, workspaceId, userId, identity, workspaceName, organizationId, onAuthorizationUpdated }: {
  entry: OAuthEntry;
  workspaceId: string;
  userId: string;
  identity?: AuthIdentity;
  workspaceName: string;
  organizationId: string;
  onAuthorizationUpdated?: () => void;
}) {
  const { t } = useI18n();
  const state = usePersonalOAuth(entry, workspaceId, userId, organizationId, onAuthorizationUpdated);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-xs font-semibold text-foreground">{t("connectors.personal.authorization")}</span>
        <ConnectorStatusBadge tone={state.statusTone} label={state.statusLabel} />
      </div>
      <PersonalOAuthBody
        entry={entry}
        workspaceId={workspaceId}
        userId={userId}
        identity={identity}
        workspaceName={workspaceName}
        state={state}
      />
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant={entry.status === "connected" && !state.expired ? "outline" : "default"}
          disabled={!state.canAuthorize || state.oauth.pending || state.pending}
          onClick={state.begin}
        >
          {state.oauth.pending
            ? t("connectors.personal.authorizing")
            : t(state.reauthorize ? "connectors.personal.reauthorizeAction" : "connectors.personal.authorize")}
        </Button>
        {state.canRevoke && (
          <Button variant="destructive-ghost" disabled={state.pending} onClick={state.openRevoke}>
            {t("connectors.personal.revoke")}
          </Button>
        )}
      </div>
    </div>
  );
}

function beginAuthorization(entry: OAuthEntry, workspaceId: string, organizationId: string, start: (begin: () => Promise<{ url: string }>) => Promise<void>) {
  const returnTo = connectorOAuthReturnTo(workspaceId, entry.id);
  if (entry.kind === "custom") void start(() => beginCustomConnectorAuthorization({ workspaceId, connectorId: entry.definition.id, returnTo }));
  else if (entry.provider.id === "lark" || entry.provider.id === "feishu" || entry.provider.id === "slack") {
    const provider = entry.provider.id;
    void start(() => beginEnterpriseContentGrant({ organizationId, provider, workspaceId, returnTo }));
  }
}

function upsertAuthorization(current: CustomConnectorAuthorizationStatus[] | undefined, next: CustomConnectorAuthorizationStatus) {
  return [...(current ?? []).filter(item => item.connectorId !== next.connectorId), next];
}
