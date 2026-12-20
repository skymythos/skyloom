import { useEffect, useState, type ReactNode, type RefObject } from "react";
import { useIsMutating, useMutation, useQueryClient } from "@tanstack/react-query";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import type { OverlayLayer } from "../components/ui/overlay-layer-context";
import { PageField, PageSection } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { beginGitAuthorization, deleteUserGitCredential } from "../lib/http-api";
import type { AuthIdentity, UserGitCredentialStatus, UserLLMCredentialStatus } from "../lib/types";
import {
  ConnectorCategoryBadge,
  ConnectorIdentityValue,
  ConnectorInfoCard,
  ConnectorMetaCard,
  ConnectorMetaItem,
  ConnectorStatusBadge,
  ConnectorWarningBanner,
  type ConnectorBadgeTone,
} from "./connectors/connector-dialog-chrome";
import { connectorDraftKey, useConnectorDrafts } from "./connector-drafts";
import { ConnectorEventsSection, type ConnectorEventsContext } from "./connector-events-section";
import { connectorOAuthReturnTo, useConnectorOAuth } from "./connector-oauth";
import { ConnectorLogo, useConnectorLabels } from "./connector-presentation";
import { connectorKeys, type OrdinaryConnector } from "./connector-types";
import { useOnboardingScope } from "./use-onboarding-scope";

type CredentialEntry = Extract<OrdinaryConnector, { kind: "git" | "model" }>;
type GitCredentialEntry = Extract<CredentialEntry, { kind: "git" }>;
type CredentialTarget = { id: string; userId: string; revision: number; draftKey: string; name: string; guard: () => void };
type CredentialProps = {
  entry: CredentialEntry;
  userId: string;
  identity?: AuthIdentity;
  workspaceName?: string;
  events?: ConnectorEventsContext;
  onAuthorizationUpdated?: () => void;
  workspaceId?: string;
};

function useCredential(entry: GitCredentialEntry, userId: string) {
  const client = useQueryClient();
  const drafts = useConnectorDrafts();
  const bind = useOnboardingScope(`${drafts.scope}:${userId}`);
  const draftKey = connectorDraftKey("git", entry.id);
  const pending = useIsMutating({ mutationKey: ["connector-write", drafts.scope, draftKey] }) > 0;
  const [revokeTarget, setRevokeTarget] = useState<CredentialTarget | null>(null);
  const known = entry.status !== "loading" && entry.status !== "unknown";
  const target = (): CredentialTarget => ({
    id: entry.site.id,
    userId,
    revision: entry.credential?.revision ?? 0,
    draftKey,
    name: entry.name,
    guard: bind(),
  });
  const mutationKey = ["connector-write", drafts.scope, draftKey];
  const remove = useMutation({
    mutationKey,
    mutationFn: removeCredential,
    onSuccess: (next, input) => {
      if (!scopeActive(input.guard)) return;
      client.setQueryData<UserGitCredentialStatus[]>(connectorKeys.git(input.userId), current => [...(current ?? []).filter(item => item.connectorId !== next.connectorId), next]);
      void client.invalidateQueries({ queryKey: ["user", "git-credentials"] });
      void client.invalidateQueries({ queryKey: ["git-repositories"] });
      drafts.discard(input.draftKey);
      setRevokeTarget(null);
    },
  });
  const canRevoke = known && Boolean(entry.credential && (entry.credential.configured || entry.credential.needsReauthorization || entry.credential.revision > 0));
  return {
    drafts,
    draftKey,
    known,
    pending,
    remove,
    canRevoke,
    revokeTarget,
    setRevokeTarget,
    target,
    refresh: () => void client.invalidateQueries({ queryKey: connectorKeys.git(userId) }),
  };
}

function scopeActive(guard: () => void) {
  try { guard(); return true; } catch { return false; }
}

async function removeCredential(input: CredentialTarget): Promise<UserGitCredentialStatus> {
  input.guard();
  return deleteUserGitCredential({ connectorId: input.id, expectedRevision: input.revision });
}

type CredentialDialogProps = CredentialProps & {
  onClose: () => void;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  selector?: ReactNode;
  layer?: OverlayLayer;
};

function modelStatusMeta(credential?: UserLLMCredentialStatus, status?: CredentialEntry["status"]) {
  const workspaceShared = Boolean(credential?.configured && !credential.needsReauthorization && credential.source === "workspace");
  const label = status === "loading"
    ? "onboarding.checklist.loading"
    : status === "unknown"
      ? "onboarding.checklist.unknown"
      : credential?.needsReauthorization
        ? "connectors.personal.modelNeedsAttention"
        : workspaceShared
          ? "connectors.personal.modelWorkspaceShared"
          : credential?.configured
            ? "connectors.personal.modelReady"
            : "connectors.personal.modelUnassigned";
  const tone: ConnectorBadgeTone = status === "loading" || status === "unknown"
    ? "muted"
    : credential?.needsReauthorization
      ? "warning"
      : workspaceShared
        ? "info"
        : credential?.configured
          ? "success"
          : "muted";
  const help = workspaceShared ? "connectors.personal.modelWorkspaceFallbackHelp" : "connectors.personal.modelProvisioning";
  return { label, tone, help } as const;
}

function gitStatusMeta(entry: GitCredentialEntry) {
  const label = entry.status === "loading"
    ? "onboarding.checklist.loading"
    : entry.status === "unknown"
      ? "onboarding.checklist.unknown"
      : entry.credential?.needsReauthorization
        ? "connectors.reauthorize"
        : entry.credential?.configured
          ? "onboarding.checklist.configured"
          : "onboarding.checklist.unconfigured";
  const tone: ConnectorBadgeTone = entry.status === "loading" || entry.status === "unknown"
    ? "muted"
    : entry.credential?.needsReauthorization
      ? "warning"
      : entry.credential?.configured
        ? "success"
        : "muted";
  return { label, tone } as const;
}

export function ConnectorCredentialDialog({ entry, ...props }: CredentialDialogProps) {
  const { t } = useI18n();
  const labels = useConnectorLabels();
  if (entry.kind === "git") return <GitCredentialDialog entry={entry} {...props} />;
  const meta = modelStatusMeta(entry.credential, entry.status);
  return (
    <Dialog
      open
      title={entry.name}
      layer={props.layer}
      fallbackFocusRef={props.fallbackFocusRef}
      onClose={props.onClose}
      headerLeading={<ConnectorLogo entry={entry} size="md" />}
      titleAside={
        <>
          <ConnectorCategoryBadge>{labels.kind(entry)}</ConnectorCategoryBadge>
          <ConnectorStatusBadge tone={meta.tone} label={t(meta.label)} />
        </>
      }
      description={t("connectors.personal.modelUsage")}
      bodyClassName="space-y-4 text-sm leading-5"
      footer={<Button variant="outline" onClick={props.onClose}>{t("common.close")}</Button>}
    >
      {props.selector && <div className="min-w-0">{props.selector}</div>}
      <ConnectorMetaCard title={t("connectors.personal.connectionInfo")}>
        <ConnectorMetaItem label={t("connectors.personal.account")}>
          <ConnectorIdentityValue userId={props.userId} identity={props.identity ?? props.events?.identity} />
        </ConnectorMetaItem>
        {props.workspaceName && (
          <ConnectorMetaItem label={t("connectors.personal.workspace")}>{props.workspaceName}</ConnectorMetaItem>
        )}
        {entry.models && entry.models.length > 0 && (
          <ConnectorMetaItem label={t("catalog.connectorsPage.model")} span={2}>
            {entry.models.join(" · ")}
          </ConnectorMetaItem>
        )}
      </ConnectorMetaCard>
      <ConnectorInfoCard items={[{ text: t(meta.help) }]} />
    </Dialog>
  );
}

function GitCredentialDialog({ entry, userId, workspaceId, identity, workspaceName, events, onClose, fallbackFocusRef, selector, layer, onAuthorizationUpdated }: Omit<CredentialDialogProps, "entry"> & { entry: GitCredentialEntry }) {
  const { t } = useI18n();
  const labels = useConnectorLabels();
  const credential = useCredential(entry, userId);
  const { drafts, draftKey, pending } = credential;
  const oauth = useGitOAuth(entry, userId, workspaceId ?? events?.workspaceId ?? "", onAuthorizationUpdated);
  useEffect(() => () => drafts.discard(draftKey), [drafts.discard, draftKey]);
  const statusMeta = gitStatusMeta(entry);
  const handleClose = () => {
    if (!pending) {
      drafts.discard(draftKey);
      onClose();
    }
  };
  const isConnected = Boolean(entry.credential?.configured && !entry.credential.needsReauthorization);
  const reauthorize = Boolean(entry.credential?.configured || entry.credential?.needsReauthorization || entry.status === "reauthorize");

  return (
    <Dialog
      open
      title={entry.name}
      layer={layer}
      busy={pending}
      closeDisabled={pending}
      fallbackFocusRef={fallbackFocusRef}
      onClose={handleClose}
      headerLeading={<ConnectorLogo entry={entry} size="md" />}
      titleAside={
        <>
          <ConnectorCategoryBadge>{labels.kind(entry)}</ConnectorCategoryBadge>
          <ConnectorStatusBadge tone={statusMeta.tone} label={t(statusMeta.label)} />
        </>
      }
      description={t("connectors.personal.gitUsage")}
      footerClassName="justify-between"
      bodyClassName="space-y-4 text-sm leading-5"
      footer={
        <>
          {credential.canRevoke ? (
            <Button variant="destructive-ghost" disabled={pending} onClick={() => credential.setRevokeTarget(credential.target())}>
              {t("connectors.personal.revoke")}
            </Button>
          ) : (
            <span />
          )}
          <div className="flex flex-wrap items-center gap-2.5">
            <Button variant="outline" disabled={pending} onClick={handleClose}>
              {t("connectors.personal.cancel")}
            </Button>
            <Button
              variant={isConnected ? "outline" : "default"}
              disabled={!credential.known || pending || oauth.pending || !oauth.available}
              onClick={oauth.begin}
            >
              {t(oauth.pending ? "connectors.personal.authorizing" : reauthorize ? "connectors.personal.reauthorizeAction" : "connectors.personal.authorize")}
            </Button>
          </div>
        </>
      }
    >
      {selector && <fieldset disabled={pending} className="min-w-0 border-0 p-0">{selector}</fieldset>}
      {entry.credential?.needsReauthorization && (
        <ConnectorWarningBanner>{t("connectors.personal.reauthorizeBanner")}</ConnectorWarningBanner>
      )}
      <ConnectorMetaCard title={t("connectors.personal.connectionInfo")}>
        <ConnectorMetaItem label={t("connectors.personal.account")}>
          <ConnectorIdentityValue userId={userId} identity={identity ?? events?.identity} />
        </ConnectorMetaItem>
        {workspaceName && (
          <ConnectorMetaItem label={t("connectors.personal.workspace")}>{workspaceName}</ConnectorMetaItem>
        )}
        <ConnectorMetaItem label={t("connectors.personal.authMethod")}>{t("connectors.oauth")}</ConnectorMetaItem>
        <ConnectorMetaItem label="URL" span={2} mono copyValue={entry.site.baseUrl} copyLabel="URL">
          {entry.site.baseUrl}
        </ConnectorMetaItem>
      </ConnectorMetaCard>
      <CredentialFeedback credential={credential} oauth={oauth} />
      {events && entry.site.provider === "github" && (
        <ConnectorEventsSection workspaceId={events.workspaceId} connectorId={entry.site.id} identity={events.identity} />
      )}
    </Dialog>
  );
}

export function CredentialDetail({ entry, userId, workspaceId, identity, workspaceName, onAuthorizationUpdated }: CredentialProps) {
  const { t } = useI18n();
  if (entry.kind === "git") {
    return (
      <GitCredentialDetail
        entry={entry}
        userId={userId}
        workspaceId={workspaceId}
        identity={identity}
        workspaceName={workspaceName}
        onAuthorizationUpdated={onAuthorizationUpdated}
      />
    );
  }
  return (
    <PageSection title={t("connectors.personal.credential")}>
      <ModelCredentialStatus credential={entry.credential} status={entry.status} models={entry.models} />
    </PageSection>
  );
}

export function ModelCredentialStatus({ credential, status, models }: { credential?: UserLLMCredentialStatus; status?: CredentialEntry["status"]; models?: string[] }) {
  const { t } = useI18n();
  const meta = modelStatusMeta(credential, status);
  return <>
    <PageField label={t("catalog.connectorsPage.status")}>{t(meta.label)}</PageField>
    {models && models.length > 0 && <PageField label={t("catalog.connectorsPage.model")}>{models.join(" · ")}</PageField>}
    <p className="mt-3 text-xs text-muted-foreground">{t(meta.help)}</p>
  </>;
}

function GitCredentialDetail({ entry, userId, workspaceId, identity, workspaceName, onAuthorizationUpdated }: Omit<CredentialProps, "entry"> & { entry: GitCredentialEntry }) {
  const { t } = useI18n();
  const credential = useCredential(entry, userId);
  const oauth = useGitOAuth(entry, userId, workspaceId ?? "", onAuthorizationUpdated);
  const statusMeta = gitStatusMeta(entry);
  const isConnected = Boolean(entry.credential?.configured && !entry.credential.needsReauthorization);
  const reauthorize = Boolean(entry.credential?.configured || entry.credential?.needsReauthorization || entry.status === "reauthorize");
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-xs font-semibold text-foreground">{t("connectors.personal.authorization")}</span>
        <ConnectorStatusBadge tone={statusMeta.tone} label={t(statusMeta.label)} />
      </div>
      <ConnectorMetaCard title={t("connectors.personal.connectionInfo")}>
        <ConnectorMetaItem label={t("connectors.personal.account")}>
          <ConnectorIdentityValue userId={userId} identity={identity} />
        </ConnectorMetaItem>
        {workspaceName && (
          <ConnectorMetaItem label={t("connectors.personal.workspace")}>{workspaceName}</ConnectorMetaItem>
        )}
        <ConnectorMetaItem label="URL" span={2} mono copyValue={entry.site.baseUrl} copyLabel="URL">
          {entry.site.baseUrl}
        </ConnectorMetaItem>
      </ConnectorMetaCard>
      <div className="flex flex-wrap gap-2">
        <Button
          variant={isConnected ? "outline" : "default"}
          disabled={!credential.known || credential.pending || oauth.pending || !oauth.available}
          onClick={oauth.begin}
        >
          {t(oauth.pending ? "connectors.personal.authorizing" : reauthorize ? "connectors.personal.reauthorizeAction" : "connectors.personal.authorize")}
        </Button>
        {credential.canRevoke && (
          <Button variant="destructive-ghost" disabled={credential.pending} onClick={() => credential.setRevokeTarget(credential.target())}>
            {t("connectors.personal.revoke")}
          </Button>
        )}
      </div>
      <CredentialFeedback credential={credential} oauth={oauth} />
    </div>
  );
}

type CredentialController = ReturnType<typeof useCredential>;

function CredentialFeedback({ credential: c, oauth }: { credential: CredentialController; oauth: ReturnType<typeof useGitOAuth> }) {
  const { t } = useI18n();
  return <>
    {!oauth.available && <p role="status" className="text-xs text-muted-foreground">{t("connectors.personal.providerUnavailable")}</p>}
    {oauth.url && <p className="text-xs"><a className="text-primary underline" href={oauth.url} target="_blank" rel="noopener noreferrer">{t("connectors.personal.oauthFallback")}</a> <Button variant="outline" size="sm" onClick={oauth.refresh}>{t("connectors.personal.refresh")}</Button></p>}
    {oauth.error != null && <p role="alert" className="text-xs text-destructive">{t("connectors.personal.gitOAuthFailed")}</p>}
    {!c.known && <p role="status" className="text-xs text-muted-foreground">{t("connectors.personal.statusUnavailable")}</p>}
    {c.remove.isError && <div role="alert" className="flex flex-wrap items-center gap-2 text-xs"><span className="text-destructive">{t("connectors.personal.writeFailed")}</span><Button variant="outline" size="sm" onClick={c.refresh}>{t("connectors.personal.refresh")}</Button></div>}
    <Dialog open={Boolean(c.revokeTarget)} layer="nested" tone="warning" title={t("connectors.personal.revokeTitle")} busy={c.remove.isPending} closeDisabled={c.remove.isPending} onClose={() => c.setRevokeTarget(null)} footer={<><Button variant="outline" disabled={c.remove.isPending} onClick={() => c.setRevokeTarget(null)}>{t("connectors.personal.cancel")}</Button><Button variant="destructive" disabled={c.pending} onClick={() => { if (c.revokeTarget && !c.pending) c.remove.mutate(c.revokeTarget); }}>{t("connectors.personal.revoke")}</Button></>}>
      <p className="text-xs leading-5 text-muted-foreground">{c.revokeTarget?.name} — {t("connectors.personal.revokeHelp")}</p>
    </Dialog>
  </>;
}

function useGitOAuth(entry: GitCredentialEntry, userId: string, workspaceId: string, onAuthorizationUpdated?: () => void) {
  const client = useQueryClient();
  const oauth = useConnectorOAuth(async () => {
    await Promise.all([client.invalidateQueries({ queryKey: connectorKeys.git(userId) }), client.invalidateQueries({ queryKey: ["user", "git-credentials"] }), client.invalidateQueries({ queryKey: ["git-repositories"] })]);
    onAuthorizationUpdated?.();
  }, connectorDraftKey(entry.kind, entry.id));
  return {
    ...oauth,
    refresh: () => { void Promise.all([client.invalidateQueries({ queryKey: connectorKeys.git(userId) }), client.invalidateQueries({ queryKey: ["user", "git-credentials"] }), client.invalidateQueries({ queryKey: ["git-repositories"] })]); },
    available: Boolean(workspaceId),
    begin: () => {
      if (!workspaceId) return;
      void oauth.start(async () => ({ url: (await beginGitAuthorization({ connectorId: entry.site.id, returnTo: connectorOAuthReturnTo(workspaceId, entry.id) })).authorizationUrl }));
    },
  };
}
