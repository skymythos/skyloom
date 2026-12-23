import { useEffect, useState, type RefObject } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useLocation, useParams, useSearchParams } from "react-router-dom";
import { ApiClientError } from "../../api/errors";
import { beginTrackerOAuth, getTrackerOAuthStatus, refreshTrackerOAuth, revokeTrackerOAuth } from "../../api/tracker-connectors";
import type { TrackerOAuthGrantStatus } from "../../api/generated/models";
import { PageField, PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import type { OverlayLayer } from "../../components/ui/overlay-layer-context";
import { useI18n } from "../../components/use-i18n";
import type { MessageKey } from "../../lib/i18n";
import type { AuthIdentity } from "../../lib/types";
import { ConnectorEventsSection, connectorEventsProvider } from "../connector-events-section";
import { ConnectorLogo, useConnectorLabels } from "../connector-presentation";
import { connectorKeys, type OrdinaryConnector } from "../connector-types";
import {
  ConnectorCategoryBadge,
  ConnectorInfoCard,
  ConnectorMetaCard,
  ConnectorMetaItem,
  ConnectorStatusBadge,
  ConnectorWarningBanner,
  type ConnectorBadgeTone,
} from "./connector-dialog-chrome";

type TrackerEntry = Extract<OrdinaryConnector, { kind: "tracker" }>;
type TrackerOAuthController = ReturnType<typeof useTrackerOAuth>;

/** OAuth begin/status/refresh/revoke 的错误语义与后端 tracker 域错误映射保持一致。 */
function trackerOAuthErrorKey(error: unknown): MessageKey {
  if (!(error instanceof ApiClientError)) return "connectors.tracker.oauthFailed";
  switch (error.status) {
    case 401: return "connectors.tracker.oauthUnauthorized";
    case 403: return "connectors.tracker.oauthForbidden";
    case 404: return "connectors.tracker.oauthNotFound";
    case 409: return "connectors.tracker.oauthConflict";
    case 412: return "connectors.tracker.oauthReauthorize";
    case 502: return "connectors.tracker.oauthProviderUnavailable";
    case 503: return "connectors.tracker.oauthUnavailable";
    default: return "connectors.tracker.oauthFailed";
  }
}

/** 路由上的 workspaceId：Jira 授权按 (user, connector, workspace) 归属。 */
function useTrackerWorkspaceId() {
  const { workspaceId = "" } = useParams<{ workspaceId: string }>();
  return workspaceId;
}

function useTrackerOAuth(entry: TrackerEntry, workspaceId: string) {
  const client = useQueryClient();
  const location = useLocation();
  const queryKey = connectorKeys.trackerOAuth(workspaceId, entry.site.id);
  const status = useQuery({
    queryKey,
    queryFn: () => getTrackerOAuthStatus(entry.site.id, workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const [revokeTarget, setRevokeTarget] = useState<TrackerOAuthGrantStatus | null>(null);
  const begin = useMutation({
    mutationFn: () => beginTrackerOAuth({ connectorId: entry.site.id, workspaceId, returnTo: `${location.pathname}${location.search}` }),
    onSuccess: (result) => { window.location.assign(result.authorizationUrl); },
  });
  const refresh = useMutation({
    mutationFn: () => refreshTrackerOAuth({ connectorId: entry.site.id, workspaceId }),
    onSuccess: (grant) => client.setQueryData(queryKey, grant),
  });
  const remove = useMutation({
    mutationFn: (grant: TrackerOAuthGrantStatus) => revokeTrackerOAuth({ connectorId: entry.site.id, workspaceId, expectedRevision: grant.revision }),
    onSuccess: () => {
      client.setQueryData<TrackerOAuthGrantStatus | undefined>(queryKey, current => current
        ? { ...current, authorized: false, revision: current.revision + 1, cloudId: undefined, accountId: undefined, scopes: undefined, expiresAt: undefined }
        : current);
      setRevokeTarget(null);
    },
  });
  const retry = () => void status.refetch();
  return { status, begin, refresh, remove, retry, revokeTarget, setRevokeTarget, pending: begin.isPending || refresh.isPending || remove.isPending };
}

/**
 * 读取 OAuth 回跳标记（trackerAuthorization=ok|error&connectorId=...），提示一次并清理
 * URL；失败/取消不改写已有授权状态，只刷新授权状态。
 */
function useTrackerCallbackNotice(connectorId: string, workspaceId: string) {
  const [params, setParams] = useSearchParams();
  const client = useQueryClient();
  const [notice, setNotice] = useState<"ok" | "error" | null>(null);
  const marker = params.get("trackerAuthorization");
  const markedConnector = params.get("connectorId");
  useEffect(() => {
    if (!marker || markedConnector !== connectorId) return;
    setNotice(marker === "ok" ? "ok" : "error");
    if (workspaceId) void client.invalidateQueries({ queryKey: connectorKeys.trackerOAuth(workspaceId, connectorId) });
    const next = new URLSearchParams(params);
    next.delete("trackerAuthorization");
    next.delete("connectorId");
    setParams(next, { replace: true });
  }, [marker, markedConnector, connectorId, workspaceId]);
  return notice;
}

export function TrackerOAuthDialog({ entry, workspaceName, onClose, fallbackFocusRef, layer }: {
  entry: TrackerEntry; workspaceName?: string; onClose: () => void; fallbackFocusRef?: RefObject<HTMLElement | null>; layer?: OverlayLayer;
}) {
  const { t } = useI18n();
  const labels = useConnectorLabels();
  const workspaceId = useTrackerWorkspaceId();
  const oauth = useTrackerOAuth(entry, workspaceId);
  const notice = useTrackerCallbackNotice(entry.site.id, workspaceId);
  const statusKey = oauthStatusMessage(oauth);
  const statusTone = oauthStatusTone(statusKey);
  const grant = oauth.status.data;
  const authorized = Boolean(grant?.authorized);
  const canConnect = !authorized || oauth.refresh.isError;

  return (
    <Dialog
      open
      title={entry.name}
      layer={layer}
      busy={oauth.pending}
      closeDisabled={oauth.pending}
      fallbackFocusRef={fallbackFocusRef}
      onClose={() => { if (!oauth.pending) onClose(); }}
      headerLeading={<ConnectorLogo entry={entry} size="md" />}
      titleAside={
        <>
          <ConnectorCategoryBadge>{labels.kind(entry)}</ConnectorCategoryBadge>
          <ConnectorStatusBadge tone={statusTone} label={t(statusKey)} />
        </>
      }
      description={t("connectors.tracker.jiraUsageHint")}
      footerClassName="justify-between"
      bodyClassName="space-y-4 text-sm leading-5"
      footer={
        <>
          {authorized ? (
            <Button variant="destructive-ghost" disabled={oauth.pending} onClick={() => { if (grant) oauth.setRevokeTarget(grant); }}>
              {t("connectors.tracker.revokeAuthorization")}
            </Button>
          ) : (
            <span />
          )}
          <div className="flex flex-wrap items-center gap-2.5">
            <Button variant="outline" disabled={oauth.pending} onClick={onClose}>
              {t("common.close")}
            </Button>
            {canConnect ? (
              <Button disabled={oauth.pending || oauth.status.isPending} onClick={() => oauth.begin.mutate()}>
                {t("connectors.tracker.connectJira")}
              </Button>
            ) : (
              <Button variant="outline" disabled={oauth.pending} onClick={() => oauth.refresh.mutate()}>
                {t("connectors.tracker.refreshAuthorization")}
              </Button>
            )}
          </div>
        </>
      }
    >
      {statusKey === "connectors.personal.reauthorize" && (
        <ConnectorWarningBanner>{t("connectors.tracker.oauthReauthorizeHint")}</ConnectorWarningBanner>
      )}
      <TrackerOAuthSummaryCard entry={entry} oauth={oauth} workspaceName={workspaceName} />
      {statusKey === "connectors.personal.disconnected" && (
        <ConnectorInfoCard items={[{ text: t("connectors.tracker.oauthConnectHint") }]} />
      )}
      {notice && (
        <p role="status" className={notice === "ok" ? "text-xs leading-5 text-success" : "text-xs leading-5 text-warning"}>
          {t(notice === "ok" ? "connectors.tracker.oauthCallbackOk" : "connectors.tracker.oauthCallbackError")}
        </p>
      )}
      <TrackerOAuthFeedback entry={entry} oauth={oauth} />
      <TrackerEvents entry={entry} />
    </Dialog>
  );
}

export function TrackerOAuthDetail({ entry }: { entry: TrackerEntry }) {
  const { t } = useI18n();
  const workspaceId = useTrackerWorkspaceId();
  const oauth = useTrackerOAuth(entry, workspaceId);
  const notice = useTrackerCallbackNotice(entry.site.id, workspaceId);
  return <PageSection title={t("connectors.tracker.jiraAuthorization")} description={t("connectors.tracker.jiraUsageHint")}>
    <TrackerOAuthSummary entry={entry} oauth={oauth} />
    {notice && <p role="status" className={notice === "ok" ? "mt-3 text-xs leading-5 text-success" : "mt-3 text-xs leading-5 text-warning"}>{t(notice === "ok" ? "connectors.tracker.oauthCallbackOk" : "connectors.tracker.oauthCallbackError")}</p>}
    <TrackerOAuthFeedback entry={entry} oauth={oauth} />
    <div className="mt-4 flex flex-wrap gap-2"><TrackerOAuthActions entry={entry} oauth={oauth} /></div>
    <TrackerEvents entry={entry} />
  </PageSection>;
}

function oauthStatusMessage(oauth: TrackerOAuthController): MessageKey {
  const grant = oauth.status.data;
  if (oauth.status.isPending) return "common.loading";
  if (oauth.status.isError) return "connectors.personal.statusUnavailable";
  if (!grant?.authorized) return "connectors.personal.disconnected";
  return grant.expiresAt && Date.parse(grant.expiresAt) <= Date.now() ? "connectors.personal.reauthorize" : "connectors.personal.connected";
}

function oauthStatusTone(key: MessageKey): ConnectorBadgeTone {
  if (key === "connectors.personal.connected") return "success";
  if (key === "connectors.personal.reauthorize") return "warning";
  return "muted";
}

function TrackerOAuthSummaryCard({ entry, oauth, workspaceName }: { entry: TrackerEntry; oauth: TrackerOAuthController; workspaceName?: string }) {
  const { t, formatDateTime } = useI18n();
  const grant = oauth.status.data;
  const authorized = Boolean(grant?.authorized);

  return (
    <ConnectorMetaCard title={t("connectors.personal.connectionInfo")}>
      <ConnectorMetaItem label={t("connectors.tracker.provider")}>{entry.site.provider}</ConnectorMetaItem>
      {authorized && grant?.expiresAt ? (
        <ConnectorMetaItem label={t("connectors.tracker.oauthExpires")}>{formatDateTime(grant.expiresAt)}</ConnectorMetaItem>
      ) : workspaceName ? (
        <ConnectorMetaItem label={t("connectors.personal.workspace")}>{workspaceName}</ConnectorMetaItem>
      ) : (
        <ConnectorMetaItem label={t("connectors.personal.authMethod")}>{t("connectors.oauth")}</ConnectorMetaItem>
      )}
      <ConnectorMetaItem label={t("connectors.tracker.site")} span={2} mono copyValue={entry.site.baseUrl} copyLabel={t("connectors.tracker.site")}>
        {entry.site.baseUrl}
      </ConnectorMetaItem>
      {authorized && grant?.cloudId && (
        <ConnectorMetaItem label={t("connectors.tracker.oauthCloud")} mono copyValue={grant.cloudId} copyLabel={t("connectors.tracker.oauthCloud")}>
          {grant.cloudId}
        </ConnectorMetaItem>
      )}
      {authorized && grant?.accountId && (
        <ConnectorMetaItem label={t("connectors.tracker.oauthAccount")} mono>
          {grant.accountId}
        </ConnectorMetaItem>
      )}
      {authorized && grant?.scopes?.length ? (
        <ConnectorMetaItem label={t("connectors.tracker.oauthScopes")} span={2} mono>
          {grant.scopes.join(" · ")}
        </ConnectorMetaItem>
      ) : null}
    </ConnectorMetaCard>
  );
}

function TrackerOAuthSummary({ entry, oauth }: { entry: TrackerEntry; oauth: TrackerOAuthController }) {
  const { t, formatDateTime } = useI18n();
  const grant = oauth.status.data;
  const authorized = Boolean(grant?.authorized);
  const status = oauthStatusMessage(oauth);
  return <>
    <PageField label={t("connectors.tracker.provider")}>{entry.site.provider}</PageField>
    <PageField label={t("connectors.tracker.site")}><span className="break-all">{entry.site.baseUrl}</span></PageField>
    <PageField label={t("catalog.connectorsPage.status")}>{t(status)}</PageField>
    {authorized && grant?.cloudId && <PageField label={t("connectors.tracker.oauthCloud")}><span className="break-all">{grant.cloudId}</span></PageField>}
    {authorized && grant?.accountId && <PageField label={t("connectors.tracker.oauthAccount")}>{grant.accountId}</PageField>}
    {authorized && grant?.scopes?.length ? <PageField label={t("connectors.tracker.oauthScopes")}><span className="break-all">{grant.scopes.join(" · ")}</span></PageField> : null}
    {authorized && grant?.expiresAt && <PageField label={t("connectors.tracker.oauthExpires")}>{formatDateTime(grant.expiresAt)}</PageField>}
    <p className="mt-3 text-xs leading-5 text-muted-foreground">{t("connectors.tracker.jiraUsageHint")}</p>
    {status === "connectors.personal.reauthorize" && <p role="status" className="mt-2 text-xs leading-5 text-warning">{t("connectors.tracker.oauthReauthorizeHint")}</p>}
    {status === "connectors.personal.disconnected" && <p role="status" className="mt-2 text-xs leading-5 text-muted-foreground">{t("connectors.tracker.oauthConnectHint")}</p>}
  </>;
}

function TrackerOAuthFeedback({ entry, oauth }: { entry: TrackerEntry; oauth: TrackerOAuthController }) {
  const { t } = useI18n();
  const mutationError = oauth.begin.error ?? oauth.refresh.error ?? oauth.remove.error;
  return <>
    {oauth.status.isError && <div role="alert" className="flex flex-wrap items-center gap-2 text-xs">
      <span className="text-destructive">{t(trackerOAuthErrorKey(oauth.status.error))}</span>
      <Button variant="outline" size="sm" onClick={oauth.retry}>{t("connectors.personal.refresh")}</Button>
    </div>}
    {mutationError && <div role="alert" className="flex flex-wrap items-center gap-2 text-xs">
      <span className="text-destructive">{t(trackerOAuthErrorKey(mutationError))}</span>
      <Button variant="outline" size="sm" onClick={oauth.retry}>{t("connectors.personal.refresh")}</Button>
    </div>}
    <Dialog open={Boolean(oauth.revokeTarget)} layer="nested" tone="warning" title={t("connectors.tracker.revokeOAuthTitle")} busy={oauth.remove.isPending} closeDisabled={oauth.remove.isPending} onClose={() => oauth.setRevokeTarget(null)}
      footer={<><Button variant="outline" disabled={oauth.remove.isPending} onClick={() => oauth.setRevokeTarget(null)}>{t("connectors.personal.cancel")}</Button><Button variant="destructive" disabled={oauth.pending} onClick={() => { if (oauth.revokeTarget && !oauth.pending) oauth.remove.mutate(oauth.revokeTarget); }}>{t("connectors.tracker.revokeAuthorization")}</Button></>}>
      <p className="text-xs leading-5 text-muted-foreground">{entry.name} — {t("connectors.tracker.revokeOAuthHelp")}</p>
    </Dialog>
  </>;
}

function TrackerOAuthActions({ entry, oauth, onClose }: { entry: TrackerEntry; oauth: TrackerOAuthController; onClose?: () => void }) {
  const { t } = useI18n();
  const grant = oauth.status.data;
  const authorized = Boolean(grant?.authorized);
  const canConnect = !authorized || oauth.refresh.isError;
  return <>
    {onClose && <Button variant="outline" disabled={oauth.pending} onClick={onClose}>{t("common.close")}</Button>}
    <Button variant="outline" disabled={oauth.pending || !authorized} onClick={() => { if (grant) oauth.setRevokeTarget(grant); }}>{t("connectors.tracker.revokeAuthorization")}</Button>
    {canConnect
      ? <Button disabled={oauth.pending || oauth.status.isPending} onClick={() => oauth.begin.mutate()}>{t("connectors.tracker.connectJira")}</Button>
      : <Button disabled={oauth.pending} onClick={() => oauth.refresh.mutate()}>{t("connectors.tracker.refreshAuthorization")}</Button>}
  </>;
}

export function TrackerEvents({ entry }: { entry: TrackerEntry }) {
  const { workspaceId, identity } = useTrackerEventsContext();
  if (!workspaceId || !identity) return null;
  return <ConnectorEventsSection workspaceId={workspaceId} connectorId={entry.site.id} identity={identity} provider={connectorEventsProvider(entry.site.provider)} embedded />;
}

/**
 * 事件配置需要 workspace 与当前身份：连接器页面在路由与 identity 查询缓存里已提供，
 * 弹窗不新增必填 props（调用方不在本任务范围）；缺少上下文时不渲染事件区块。
 */
function useTrackerEventsContext() {
  const workspaceId = useTrackerWorkspaceId();
  const client = useQueryClient();
  const identity = client.getQueryData<AuthIdentity>(["auth", "me"]);
  return { workspaceId, identity };
}
