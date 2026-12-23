import { useEffect, useId, useState, type RefObject } from "react";
import { useIsMutating, useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { ExternalLink } from "lucide-react";
import { ApiClientError } from "../api/errors";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import type { OverlayLayer } from "../components/ui/overlay-layer-context";
import { PageFormField, PageFormGrid, PageSection } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { deleteTrackerCredential, setTrackerCredential } from "../api/tracker-connectors";
import type { MessageKey } from "../lib/i18n";
import type { TrackerCredentialStatus } from "../api/generated/models";
import {
  ConnectorCategoryBadge,
  ConnectorMetaCard,
  ConnectorMetaItem,
  ConnectorStatusBadge,
  ConnectorWarningBanner,
  type ConnectorBadgeTone,
} from "./connectors/connector-dialog-chrome";
import { TrackerEvents, TrackerOAuthDetail, TrackerOAuthDialog } from "./connectors/tracker-oauth-dialog";
import { clearSubmittedValue, connectorDraftKey, useConnectorDrafts } from "./connector-drafts";
import { ConnectorLogo, useConnectorLabels } from "./connector-presentation";
import { connectorKeys, type OrdinaryConnector } from "./connector-types";
import { useOnboardingScope } from "./use-onboarding-scope";

type TrackerEntry = Extract<OrdinaryConnector, { kind: "tracker" }>;
type TrackerTarget = { entry: TrackerEntry; userId: string; revision: number; draftKey: string; name: string; guard: () => void };
type TrackerWrite = TrackerTarget & { rawValue: string; value: string };
type TrackerCredentialController = ReturnType<typeof useTrackerCredential>;

function trackerStatusMessage(entry: TrackerEntry): MessageKey {
  if (entry.status === "loading") return "common.loading";
  if (entry.status === "unknown") return "connectors.personal.statusUnavailable";
  if (entry.status === "reauthorize") return "connectors.personal.reauthorize";
  return entry.status === "connected" ? "connectors.personal.connected" : "connectors.personal.disconnected";
}

function trackerStatusTone(status: TrackerEntry["status"]): ConnectorBadgeTone {
  if (status === "connected") return "success";
  if (status === "reauthorize") return "warning";
  return "muted";
}

/** 409 表示 revision 过期，412 表示部署未配置凭据加密；其余写入失败按可重试处理。 */
function trackerWriteErrorKey(error: unknown): MessageKey {
  if (error instanceof ApiClientError) {
    if (error.status === 409) return "connectors.tracker.conflict";
    if (error.status === 412) return "connectors.tracker.encryptionUnavailable";
  }
  return "connectors.personal.writeFailed";
}

function useTrackerCredential(entry: TrackerEntry, userId: string, onSaved?: () => void) {
  const client = useQueryClient();
  const drafts = useConnectorDrafts();
  const bind = useOnboardingScope(`${drafts.scope}:${userId}`);
  const draftKey = connectorDraftKey(entry.kind, entry.id);
  const value = drafts.get(draftKey).values.token ?? "";
  const mutationKey = ["connector-write", drafts.scope, draftKey];
  const pending = useIsMutating({ mutationKey }) > 0;
  const known = entry.status !== "loading" && entry.status !== "unknown";
  const revision = entry.credential?.revision ?? 0;
  const [revokeTarget, setRevokeTarget] = useState<TrackerTarget | null>(null);
  const target = (): TrackerTarget => ({ entry, userId, revision, draftKey, name: entry.name, guard: bind() });
  const save = useMutation({
    mutationKey,
    mutationFn: writeTrackerCredential,
    onSuccess: (next, input) => {
      if (!scopeActive(input.guard)) return;
      updateTrackerCache(client, input.userId, next);
      drafts.update(input.draftKey, current => clearSubmittedValue(current, "token", input.rawValue));
      onSaved?.();
    },
  });
  const remove = useMutation({
    mutationKey,
    mutationFn: removeTrackerCredential,
    onSuccess: (next, input) => {
      if (!scopeActive(input.guard)) return;
      updateTrackerCache(client, input.userId, next);
      drafts.discard(input.draftKey);
      setRevokeTarget(null);
    },
  });
  const submitted = value.trim();
  const saveValue = () => {
    if (!known || pending || !submitted) return;
    save.mutate({ ...target(), rawValue: value, value: submitted });
  };
  const canRevoke = known && Boolean(entry.credential && (entry.credential.configured || entry.credential.needsReauthorization || entry.credential.revision > 0));
  const refresh = () => void client.invalidateQueries({ queryKey: connectorKeys.tracker(userId) });
  return { drafts, draftKey, value, known, pending, save, remove, saveValue, canRevoke, revokeTarget, setRevokeTarget, target, refresh, submitted };
}

function scopeActive(guard: () => void) {
  try { guard(); return true; } catch { return false; }
}

async function writeTrackerCredential(input: TrackerWrite): Promise<TrackerCredentialStatus> {
  input.guard();
  return setTrackerCredential({ connectorId: input.entry.site.id, token: input.value, expectedRevision: input.revision });
}

async function removeTrackerCredential(input: TrackerTarget): Promise<TrackerCredentialStatus> {
  input.guard();
  return deleteTrackerCredential({ connectorId: input.entry.site.id, expectedRevision: input.revision });
}

function updateTrackerCache(client: QueryClient, userId: string, next: TrackerCredentialStatus) {
  client.setQueryData<TrackerCredentialStatus[]>(connectorKeys.tracker(userId), current => [
    ...(current ?? []).filter(item => item.connectorId !== next.connectorId),
    next,
  ]);
}

/** tracker 详情按 provider 分支：Jira 用 OAuth 授权，Linear 用个人 API Key。 */
export function TrackerCredentialDialog({ entry, userId, workspaceName, onClose, fallbackFocusRef, layer }: {
  entry: TrackerEntry; userId: string; workspaceName?: string; onClose: () => void; fallbackFocusRef?: RefObject<HTMLElement | null>; layer?: OverlayLayer;
}) {
  return entry.site.provider === "jira"
    ? <TrackerOAuthDialog entry={entry} workspaceName={workspaceName} onClose={onClose} fallbackFocusRef={fallbackFocusRef} layer={layer} />
    : <TrackerApiKeyDialog entry={entry} userId={userId} workspaceName={workspaceName} onClose={onClose} fallbackFocusRef={fallbackFocusRef} layer={layer} />;
}

/** 保留独立详情入口，与清单弹窗共享保存/授权语义。 */
export function TrackerCredentialDetail({ entry, userId }: { entry: TrackerEntry; userId: string }) {
  return entry.site.provider === "jira" ? <TrackerOAuthDetail entry={entry} /> : <TrackerApiKeyDetail entry={entry} userId={userId} />;
}

function TrackerApiKeyDialog({ entry, userId, workspaceName, onClose, fallbackFocusRef, layer }: {
  entry: TrackerEntry; userId: string; workspaceName?: string; onClose: () => void; fallbackFocusRef?: RefObject<HTMLElement | null>; layer?: OverlayLayer;
}) {
  const { t, formatDateTime } = useI18n();
  const labels = useConnectorLabels();
  const credential = useTrackerCredential(entry, userId, onClose);
  useEffect(() => () => credential.drafts.discard(credential.draftKey), [credential.drafts.discard, credential.draftKey]);
  const handleClose = () => {
    if (!credential.pending) {
      credential.drafts.discard(credential.draftKey);
      onClose();
    }
  };

  return (
    <Dialog
      open
      title={entry.name}
      layer={layer}
      busy={credential.pending}
      closeDisabled={credential.pending}
      fallbackFocusRef={fallbackFocusRef}
      onClose={handleClose}
      headerLeading={<ConnectorLogo entry={entry} size="md" />}
      titleAside={
        <>
          <ConnectorCategoryBadge>{labels.kind(entry)}</ConnectorCategoryBadge>
          <ConnectorStatusBadge tone={trackerStatusTone(entry.status)} label={t(trackerStatusMessage(entry))} />
        </>
      }
      description={t("connectors.tracker.usageHint")}
      footerClassName="justify-between"
      bodyClassName="space-y-4 text-sm leading-5"
      footer={
        <>
          {credential.canRevoke ? (
            <Button variant="destructive-ghost" disabled={credential.pending} onClick={() => credential.setRevokeTarget(credential.target())}>
              {t("connectors.personal.revoke")}
            </Button>
          ) : (
            <span />
          )}
          <div className="flex flex-wrap items-center gap-2.5">
            <Button variant="outline" disabled={credential.pending} onClick={() => { credential.drafts.discard(credential.draftKey); onClose(); }}>
              {t("connectors.personal.cancel")}
            </Button>
            <Button disabled={!credential.known || credential.pending || !credential.submitted} onClick={credential.saveValue}>
              {t(entry.credential?.configured ? "connectors.personal.rotate" : "connectors.personal.save")}
            </Button>
          </div>
        </>
      }
    >
      {entry.status === "reauthorize" && (
        <ConnectorWarningBanner>{t("connectors.tracker.reauthorizeHint")}</ConnectorWarningBanner>
      )}
      <ConnectorMetaCard title={t("connectors.personal.connectionInfo")}>
        <ConnectorMetaItem label={t("connectors.tracker.provider")}>{entry.site.provider}</ConnectorMetaItem>
        {entry.credential?.updatedAt ? (
          <ConnectorMetaItem label={t("connectors.tracker.updatedAt")}>{formatDateTime(entry.credential.updatedAt)}</ConnectorMetaItem>
        ) : workspaceName ? (
          <ConnectorMetaItem label={t("connectors.personal.workspace")}>{workspaceName}</ConnectorMetaItem>
        ) : (
          <ConnectorMetaItem label={t("connectors.personal.authMethod")}>{t("connectors.trackerMethod")}</ConnectorMetaItem>
        )}
        <ConnectorMetaItem label={t("connectors.tracker.site")} span={2} mono copyValue={entry.site.baseUrl} copyLabel={t("connectors.tracker.site")}>
          {entry.site.baseUrl}
        </ConnectorMetaItem>
      </ConnectorMetaCard>
      <div className="space-y-3 rounded-xl border border-border-card px-4 py-3.5">
        <TrackerCredentialFields entry={entry} credential={credential} />
        {entry.status === "disconnected" && (
          <p role="status" className="text-xs leading-5 text-muted-foreground">{t("connectors.tracker.notConfiguredHint")}</p>
        )}
      </div>
      <TrackerCredentialFeedback entry={entry} credential={credential} />
      <TrackerEvents entry={entry} />
    </Dialog>
  );
}

function TrackerApiKeyDetail({ entry, userId }: { entry: TrackerEntry; userId: string }) {
  const { t } = useI18n();
  const credential = useTrackerCredential(entry, userId);
  return <PageSection title={t("connectors.tracker.apiKey")} description={t("connectors.tracker.apiKeyHint")}>
    <TrackerCredentialFields entry={entry} credential={credential} lockWhilePending={false} />
    <TrackerCredentialFeedback entry={entry} credential={credential} />
    <div className="mt-4 flex gap-2"><TrackerCredentialActions entry={entry} credential={credential} /></div>
    <TrackerEvents entry={entry} />
  </PageSection>;
}

function TrackerCredentialFields({ entry, credential: c, lockWhilePending = true }: { entry: TrackerEntry; credential: TrackerCredentialController; lockWhilePending?: boolean }) {
  const { t } = useI18n();
  const inputId = useId();
  const hintId = useId();
  return <PageFormGrid>
    <PageFormField htmlFor={inputId} label={t("connectors.tracker.apiKey")} hint={<div id={hintId}>{t("connectors.tracker.apiKeyHint")}<TrackerCredentialGuide entry={entry} /></div>}>
      <Input id={inputId} aria-describedby={hintId} disabled={!c.known || lockWhilePending && c.pending} type="password" autoComplete="off" placeholder={t("connectors.personal.enterSecret")} value={c.value}
        onChange={event => { const next = event.target.value; c.drafts.update(c.draftKey, current => ({ ...current, values: { ...current.values, token: next } })); }} />
    </PageFormField>
  </PageFormGrid>;
}

/** 站点地址来自部署级 connector；只有官方 Linear 站点才生成 API 设置外链，避免把用户导向相似域名。 */
function apiKeySettingsURL(entry: TrackerEntry) {
  if (entry.site.provider !== "linear") return undefined;
  try {
    const url = new URL(entry.site.baseUrl);
    if (url.protocol !== "https:" || url.hostname !== "linear.app" || url.port || url.username || url.password) return undefined;
    return `${url.origin}/settings/api`;
  } catch {
    return undefined;
  }
}

function TrackerCredentialGuide({ entry }: { entry: TrackerEntry }) {
  const { t } = useI18n();
  const url = apiKeySettingsURL(entry);
  return <div className="mt-3 grid gap-2 text-xs leading-5 text-muted-foreground">
    <div className="font-medium text-foreground">
      {url
        ? <Button asChild variant="link" size="inline" className="text-xs font-medium"><a href={url} target="_blank" rel="noopener noreferrer">{t("connectors.tracker.openSettings")}<ExternalLink className="size-3" aria-hidden="true" /></a></Button>
        : t("connectors.tracker.guideTitle")}
    </div>
    <ol className="grid list-decimal gap-1 pl-4">
      <li>{t("connectors.tracker.guideStep1")}</li>
      <li>{t("connectors.tracker.guideStep2")}</li>
      <li>{t("connectors.tracker.guideStep3")}</li>
    </ol>
  </div>;
}

function TrackerCredentialActions({ entry, credential: c, onCancel }: { entry: TrackerEntry; credential: TrackerCredentialController; onCancel?: () => void }) {
  const { t } = useI18n();
  return <>
    {c.canRevoke && <Button variant="outline" disabled={c.pending} onClick={() => c.setRevokeTarget(c.target())}>{t("connectors.personal.revoke")}</Button>}
    <Button variant="outline" disabled={c.pending || (!onCancel && !c.value)} onClick={onCancel ?? (() => c.drafts.discard(c.draftKey))}>{t(onCancel ? "connectors.personal.cancel" : "connectors.personal.discard")}</Button>
    <Button disabled={!c.known || c.pending || !c.submitted} onClick={c.saveValue}>{t(entry.credential?.configured ? "connectors.personal.rotate" : "connectors.personal.save")}</Button>
  </>;
}

function TrackerCredentialFeedback({ entry, credential: c }: { entry: TrackerEntry; credential: TrackerCredentialController }) {
  const { t } = useI18n();
  return <>
    {!c.known && <p role="status" className="text-xs text-muted-foreground">{t("connectors.personal.statusUnavailable")}</p>}
    {(c.save.isError || c.remove.isError) && <div role="alert" className="flex flex-wrap items-center gap-2 text-xs">
      <span className="text-destructive">{t(trackerWriteErrorKey(c.save.error ?? c.remove.error))}</span>
      <Button variant="outline" size="sm" onClick={c.refresh}>{t("connectors.personal.refresh")}</Button>
    </div>}
    <Dialog open={Boolean(c.revokeTarget)} layer="nested" tone="warning" title={t("connectors.personal.revokeTitle")} busy={c.remove.isPending} closeDisabled={c.remove.isPending} onClose={() => c.setRevokeTarget(null)}
      footer={<><Button variant="outline" disabled={c.remove.isPending} onClick={() => c.setRevokeTarget(null)}>{t("connectors.personal.cancel")}</Button><Button variant="destructive" disabled={c.pending} onClick={() => { if (c.revokeTarget && !c.pending) c.remove.mutate(c.revokeTarget); }}>{t("connectors.personal.revoke")}</Button></>}>
      <p className="text-xs leading-5 text-muted-foreground">{c.revokeTarget?.name} — {t("connectors.tracker.revokeHelp")}</p>
    </Dialog>
  </>;
}
