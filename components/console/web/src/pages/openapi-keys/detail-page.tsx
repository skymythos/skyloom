import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { PageColumn, PageField, PageFrame, PageHeader, PageSection, PageState } from "../../components/product/page";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { ExpiryDatePicker, expiryPayload, type ExpiryValue } from "../../components/ui/expiry-date-picker";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { useI18n } from "../../components/use-i18n";
import { useCurrentIdentity } from "../../lib/auth-api";
import {
  getOpenApiKey,
  listOpenApiKeyEvents,
  openApiKeyEditHref,
  openApiKeysHref,
  openApiKeysQueryKeys,
  renewOpenApiKey,
  type OpenApiKeyCreated,
} from "../../lib/openapi-keys-api";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { ActionGuard } from "../../components/permission-guard";
import { hasWorkspacePermission } from "../../lib/permissions";
import { canManageWorkspaceSettings } from "../../lib/workspace-settings-api";
import { CreatedSecretDialog, RebindOwnerDialog, RevokeKeyDialog, RotateKeyDialog } from "./dialogs";

export function OpenApiKeyDetailPage() {
  const { t, formatDateTime } = useI18n();
  const { workspaceId = "", keyId = "" } = useParams();
  const client = useQueryClient();
  const [rotating, setRotating] = useState(false);
  const [revoking, setRevoking] = useState(false);
  const [rebinding, setRebinding] = useState(false);
  const [rotatedSecret, setRotatedSecret] = useState<OpenApiKeyCreated | null>(null);

  const identity = useCurrentIdentity();
  const isAdmin = hasWorkspacePermission(identity.data, workspaceId, "openapi.key:manage_any") || canManageWorkspaceSettings(identity.data, workspaceId);

  const keyQuery = useQuery({
    queryKey: openApiKeysQueryKeys.detail(workspaceId, keyId),
    queryFn: () => getOpenApiKey(workspaceId, keyId),
    enabled: Boolean(workspaceId && keyId),
    retry: false,
  });
  const eventsQuery = useQuery({
    queryKey: openApiKeysQueryKeys.events(workspaceId, keyId),
    queryFn: () => listOpenApiKeyEvents(workspaceId, keyId),
    enabled: Boolean(workspaceId && keyId),
    retry: false,
  });

  const renewMutation = useSettingsMutation({
    meta: { feedback: { success: "openApiKeys.renewSuccess", error: "toast" } },
    mutationFn: (expiry: ExpiryValue) => {
      if (!keyQuery.data) throw new Error("Missing key");
      return renewOpenApiKey({
        workspaceId: keyQuery.data.workspaceId,
        keyId: keyQuery.data.id,
        expectedRevision: keyQuery.data.revision,
        ...expiryPayload(expiry),
      });
    },
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: openApiKeysQueryKeys.all(workspaceId) });
    },
  });

  const item = keyQuery.data;
  const isRevoked = item?.status === "revoked";
  const statusTone = !item
    ? "default"
    : item.status === "active"
      ? "success"
      : item.status === "expiring_soon"
        ? "warning"
        : item.status === "owner_inactive" || item.status === "expired"
          ? "destructive"
          : "muted";

  return (
    <PageFrame>
      <PageColumn variant="settings" className="gap-5">
        <PageHeader
          back={{ label: t("openApiKeys.back"), to: openApiKeysHref(workspaceId) }}
          title={item ? (
            <>
              <span className="min-w-0 truncate">{item.name}</span>
              <Badge tone={statusTone}>{t(`openApiKeys.status.${item.status}`)}</Badge>
              {item.hashScheme !== "fok_v1" && <Badge tone="warning">{t("openApiKeys.legacyBadge")}</Badge>}
            </>
          ) : t("openApiKeys.title")}
          description={item?.description || undefined}
          actions={item && !isRevoked ? (
            <ActionGuard mode="hide" allowed={isAdmin}>
              <div className="flex flex-wrap items-center gap-2">
                {!item.ownerActive && (
                  <Button type="button" variant="outline" onClick={() => setRebinding(true)}>
                    {t("openApiKeys.rebindAction")}
                  </Button>
                )}
                {item.hashScheme !== "legacy_ksk" && (
                  <Button asChild variant="outline">
                    <Link to={openApiKeyEditHref(workspaceId, item.id)}>{t("openApiKeys.editAction")}</Link>
                  </Button>
                )}
                <Button type="button" variant="outline" onClick={() => setRotating(true)}>
                  {t("openApiKeys.rotateAction")}
                </Button>
                <Button type="button" variant="destructive" onClick={() => setRevoking(true)}>
                  {t("openApiKeys.revokeAction")}
                </Button>
              </div>
            </ActionGuard>
          ) : undefined}
        />

        {keyQuery.isLoading ? (
          <PageState kind="loading" title={t("common.loading")} />
        ) : keyQuery.isError || !item ? (
          <PageState
            kind="error"
            title={t("feedback.loadFailed.title")}
            action={<Button type="button" variant="outline" onClick={() => void keyQuery.refetch()}>{t("common.retry")}</Button>}
          />
        ) : (
          <>
            {item.hashScheme === "legacy_ksk" && (
              <p role="status" className="rounded-lg border border-warning bg-warning-soft p-3 text-xs leading-5 text-foreground">
                {t("openApiKeys.legacyKskNotice")}
              </p>
            )}
            {!item.ownerActive && !isRevoked && (
              <p role="alert" className="rounded-lg border border-destructive bg-destructive-soft p-3 text-xs leading-5 text-destructive">
                {t("openApiKeys.ownerInactiveNotice")}
              </p>
            )}

            <PageSection title={t("openApiKeys.basicSection")}>
              <PageField label={t("openApiKeys.fieldPrefix")}>
                <code className="font-mono text-xs">{item.displayPrefix}</code>
              </PageField>
              <PageField label={t("openApiKeys.fieldScheme")}>
                <code className="font-mono text-xs">{item.hashScheme}</code>
              </PageField>
              <PageField label={t("openApiKeys.colOwner")}>
                <div className="flex flex-wrap items-center gap-2">
                  <span>{item.createdByName || item.createdBy}</span>
                  {!item.ownerActive && <Badge tone="destructive">{t("openApiKeys.ownerInactiveBadge")}</Badge>}
                </div>
              </PageField>
              <PageField label={t("openApiKeys.fieldCreatedAt")}>{formatDateTime(item.createdAt)}</PageField>
              <PageField label={t("openApiKeys.colLastUsed")}>
                {item.lastUsedAt ? formatDateTime(item.lastUsedAt) : t("openApiKeys.neverUsed")}
              </PageField>
              <PageField label={t("openApiKeys.colExpires")}>
                <div className="flex flex-wrap items-center gap-3">
                  <span className={item.status === "expired" ? "font-semibold text-destructive" : undefined}>
                    {formatDateTime(item.expiresAt)}
                  </span>
                  {isAdmin && !isRevoked && (
                    <ExpiryDatePicker
                      compact
                      disabled={renewMutation.isPending}
                      triggerLabel={t("openApiKeys.renewAction")}
                      ariaLabel={t("openApiKeys.renewAction")}
                      value={{ mode: "custom", expiresAt: item.expiresAt }}
                      onChange={(expiry) => renewMutation.mutate(expiry)}
                    />
                  )}
                </div>
              </PageField>
            </PageSection>

            <PageSection title={t("openApiKeys.grantsDetailSection")}>
              <div className="divide-y divide-border">
                {item.grants.map((grant) => (
                  <div key={grant.scope} className="flex items-start justify-between gap-4 py-3 first:pt-0 last:pb-0">
                    <div className="space-y-1">
                      <code className="font-mono text-xs font-semibold text-foreground">{grant.scope}</code>
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {grant.resourceType === "workspace" ? (
                        <Badge tone="info">{t("openApiKeys.resourceAllLabel")}</Badge>
                      ) : (grant.resources && grant.resources.length > 0 ? (
                        grant.resources.map((res) => (
                          <Badge key={res.id} tone={res.resourceMissing ? "destructive" : "default"}>
                            {res.resourceMissing ? t("openApiKeys.resourceMissing", { id: res.id }) : res.name}
                          </Badge>
                        ))
                      ) : (
                        <Badge tone="muted">{t("openApiKeys.resourceSelectedLabel", { count: grant.resourceIds?.length ?? 0 })}</Badge>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            </PageSection>

            <PageSection title={t("openApiKeys.eventsSection")}>
              {eventsQuery.isLoading ? (
                <PageState size="compact" kind="loading" title={t("common.loading")} />
              ) : (eventsQuery.data ?? []).length === 0 ? (
                <p className="text-xs text-muted-foreground">{t("openApiKeys.eventEmpty")}</p>
              ) : (
                <Table className="text-xs" aria-label={t("openApiKeys.eventsSection")}>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("openApiKeys.eventTime")}</TableHead>
                      <TableHead>{t("openApiKeys.eventAction")}</TableHead>
                      <TableHead>{t("openApiKeys.eventActor")}</TableHead>
                      <TableHead>{t("openApiKeys.eventSummary")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {(eventsQuery.data ?? []).map((ev) => (
                      <TableRow key={ev.id}>
                        <TableCell className="text-muted-foreground">{formatDateTime(ev.createdAt)}</TableCell>
                        <TableCell><Badge tone="default">{t(`openApiKeys.action.${ev.action}`)}</Badge></TableCell>
                        <TableCell>{ev.actorName || ev.actorId}</TableCell>
                        <TableCell className="text-muted-foreground">{ev.summary}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </PageSection>
          </>
        )}
      </PageColumn>

      <RotateKeyDialog
        keyItem={rotating ? (item ?? null) : null}
        onClose={() => setRotating(false)}
        onRotated={(created) => setRotatedSecret(created)}
      />
      <RevokeKeyDialog
        keyItem={revoking ? (item ?? null) : null}
        onClose={() => setRevoking(false)}
      />
      <RebindOwnerDialog
        keyItem={rebinding ? (item ?? null) : null}
        actorName={identity.data?.displayName || identity.data?.userId || ""}
        onClose={() => setRebinding(false)}
      />
      <CreatedSecretDialog
        created={rotatedSecret}
        onClose={() => setRotatedSecret(null)}
      />
    </PageFrame>
  );
}
