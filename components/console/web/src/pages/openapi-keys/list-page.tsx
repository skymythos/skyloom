import { useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { Plus } from "lucide-react";
import { PageColumn, PageCount, PageFrame, PageHeader, PageSearch, PageState, PageToolbar } from "../../components/product/page";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { ExpiryDatePicker, expiryPayload, type ExpiryValue } from "../../components/ui/expiry-date-picker";
import { SelectControl } from "../../components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { useI18n } from "../../components/use-i18n";
import { useCurrentIdentity } from "../../lib/auth-api";
import {
  getOpenApiKeyScopeCatalog,
  listOpenApiKeys,
  openApiKeyCreateHref,
  openApiKeyDetailHref,
  openApiKeysQueryKeys,
  renewOpenApiKey,
  type OpenApiKey,
  type OpenApiKeyDomain,
  type OpenApiKeyStatus,
} from "../../lib/openapi-keys-api";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { ActionGuard } from "../../components/permission-guard";
import { hasWorkspacePermission } from "../../lib/permissions";
import { canManageWorkspaceSettings, getWorkspaceSettings } from "../../lib/workspace-settings-api";
import { formatWorkspaceName } from "../../lib/workspace-name";

export function OpenApiKeysListPage() {
  const { t, formatDateTime } = useI18n();
  const { workspaceId = "" } = useParams();
  const client = useQueryClient();
  const [search, setSearch] = useState("");
  const [domain, setDomain] = useState<"" | OpenApiKeyDomain>("");
  const [status, setStatus] = useState<"" | OpenApiKeyStatus>("");

  const identity = useCurrentIdentity();
  const isAdmin = hasWorkspacePermission(identity.data, workspaceId, "openapi.key:manage_any") || canManageWorkspaceSettings(identity.data, workspaceId);
  const workspace = useQuery({
    queryKey: ["workspace-settings", workspaceId],
    queryFn: () => getWorkspaceSettings(workspaceId),
    enabled: Boolean(workspaceId && isAdmin),
    retry: false,
  });
  const catalog = useQuery({
    queryKey: openApiKeysQueryKeys.catalog(workspaceId),
    queryFn: () => getOpenApiKeyScopeCatalog(workspaceId),
    enabled: Boolean(workspaceId && isAdmin),
    retry: false,
  });
  const keys = useQuery({
    queryKey: openApiKeysQueryKeys.list(workspaceId, { domain, status, query: search.trim() }),
    queryFn: () => listOpenApiKeys({ workspaceId, domain, status, query: search.trim() }),
    enabled: Boolean(workspaceId),
    retry: false,
  });

  const renewMutation = useSettingsMutation({
    meta: { feedback: { success: "openApiKeys.renewSuccess", error: "toast" } },
    mutationFn: ({ item, expiry }: { item: OpenApiKey; expiry: ExpiryValue }) =>
      renewOpenApiKey({
        workspaceId: item.workspaceId,
        keyId: item.id,
        expectedRevision: item.revision,
        ...expiryPayload(expiry),
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: openApiKeysQueryKeys.all(workspaceId) });
    },
  });

  const items = keys.data ?? [];
  const activeCount = catalog.data?.activeCount ?? items.filter((item) => item.status !== "revoked").length;
  const maxActive = catalog.data?.maxActive ?? 50;
  const quotaReached = activeCount >= maxActive;

  const domainOptions = useMemo(() => ([
    { value: "all", label: t("openApiKeys.domainAll") },
    { value: "automation", label: t("openApiKeys.domainAutomation") },
    { value: "knowledge", label: t("openApiKeys.domainKnowledge") },
    { value: "autopilot", label: t("openApiKeys.domainAutopilot") },
  ]), [t]);

  const statusOptions = useMemo(() => ([
    { value: "all", label: t("openApiKeys.statusAll") },
    { value: "active", label: t("openApiKeys.status.active") },
    { value: "expiring_soon", label: t("openApiKeys.status.expiring_soon") },
    { value: "expired", label: t("openApiKeys.status.expired") },
    { value: "owner_inactive", label: t("openApiKeys.status.owner_inactive") },
    { value: "revoked", label: t("openApiKeys.status.revoked") },
  ]), [t]);

  return (
    <PageFrame>
      <PageColumn variant="settings" className="gap-5">
        <PageHeader
          breadcrumb={(workspace.data ? formatWorkspaceName(t, workspace.data.name, workspace.data.public) : "") || t("workspaceSettings.title")}
          title={t("openApiKeys.title")}
          description={t("openApiKeys.description")}
          actions={
            <ActionGuard mode="hide" allowed={isAdmin}>
              {quotaReached ? (
                <Button type="button" disabled title={t("openApiKeys.quotaReached", { max: maxActive })}>
                  <Plus className="size-4" aria-hidden="true" />
                  {t("openApiKeys.create")}
                </Button>
              ) : (
                <Button asChild>
                  <Link to={openApiKeyCreateHref(workspaceId)}>
                    <Plus className="size-4" aria-hidden="true" />
                    {t("openApiKeys.create")}
                  </Link>
                </Button>
              )}
            </ActionGuard>
          }
        />

        {identity.data && !isAdmin && (
          <p role="status" className="rounded-lg border border-border bg-muted/60 px-3.5 py-2.5 text-xs text-muted-foreground">
            {t("openApiKeys.readonlyNotice")}
          </p>
        )}

        <PageToolbar>
          <PageSearch
            label={t("openApiKeys.searchPlaceholder")}
            placeholder={t("openApiKeys.searchPlaceholder")}
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
          <SelectControl
            ariaLabel={t("openApiKeys.filterDomain")}
            placeholder={t("openApiKeys.domainAll")}
            width="auto"
            value={domain || "all"}
            options={domainOptions}
            onChange={(next) => setDomain(next === "all" ? "" : next as OpenApiKeyDomain)}
          />
          <SelectControl
            ariaLabel={t("openApiKeys.filterStatus")}
            placeholder={t("openApiKeys.statusAll")}
            width="auto"
            value={status || "all"}
            options={statusOptions}
            onChange={(next) => setStatus(next === "all" ? "" : next as OpenApiKeyStatus)}
          />
          <PageCount>{t("openApiKeys.quotaCount", { active: activeCount, max: maxActive })}</PageCount>
        </PageToolbar>

        {keys.isLoading ? (
          <PageState kind="loading" title={t("common.loading")} />
        ) : keys.isError ? (
          <PageState
            kind="error"
            title={t("feedback.loadFailed.title")}
            action={<Button type="button" variant="outline" onClick={() => void keys.refetch()}>{t("common.retry")}</Button>}
          />
        ) : items.length === 0 ? (
          <PageState
            kind="empty"
            title={search || domain || status ? t("openApiKeys.emptyFiltered") : t("openApiKeys.emptyTitle")}
            description={!search && !domain && !status ? t("openApiKeys.emptyDescription") : undefined}
          />
        ) : (
          <Table className="w-full table-fixed text-xs" aria-label={t("openApiKeys.tableAria")}>
            <TableHeader>
              <TableRow>
                <TableHead className="w-2/12 whitespace-normal">{t("openApiKeys.colName")}</TableHead>
                <TableHead className="w-2/12 whitespace-normal">{t("openApiKeys.colGrants")}</TableHead>
                <TableHead className="w-16 whitespace-normal">{t("openApiKeys.colStatus")}</TableHead>
                <TableHead className="w-2/12 whitespace-normal">{t("openApiKeys.colOwner")}</TableHead>
                <TableHead className="w-2/12 whitespace-normal">{t("openApiKeys.colLastUsed")}</TableHead>
                <TableHead className="w-3/12 whitespace-normal">{t("openApiKeys.colExpires")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => {
                const isLegacy = item.hashScheme !== "fok_v1";
                const statusTone = item.status === "active"
                  ? "success"
                  : item.status === "expiring_soon"
                    ? "warning"
                    : item.status === "owner_inactive" || item.status === "expired"
                      ? "destructive"
                      : "muted";
                return (
                  <TableRow key={item.id}>
                    <TableCell className="min-w-0 overflow-hidden whitespace-normal">
                      <div className="space-y-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Link className="font-semibold text-primary hover:underline" to={openApiKeyDetailHref(workspaceId, item.id)}>
                            {item.name}
                          </Link>
                          {isLegacy && <Badge tone="warning">{t("openApiKeys.legacyBadge")}</Badge>}
                        </div>
                        <code className="block truncate font-mono text-2xs text-muted-foreground" title={item.displayPrefix}>{item.displayPrefix}</code>
                      </div>
                    </TableCell>
                    <TableCell className="min-w-0 overflow-hidden whitespace-normal">
                      <div className="flex flex-wrap gap-1">
                        {item.grants.map((grant) => (
                          <Badge key={grant.scope} tone={grant.resourceType === "workspace" ? "info" : "default"}>
                            <span className="font-mono">{grant.scope}</span>
                          </Badge>
                        ))}
                      </div>
                    </TableCell>
                    <TableCell className="min-w-0 overflow-hidden whitespace-normal">
                      <Badge tone={statusTone}>{t(`openApiKeys.status.${item.status}`)}</Badge>
                    </TableCell>
                    <TableCell className="min-w-0 overflow-hidden whitespace-normal">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span>{item.createdByName || item.createdBy}</span>
                        {!item.ownerActive && <Badge tone="destructive">{t("openApiKeys.ownerInactiveBadge")}</Badge>}
                      </div>
                    </TableCell>
                    <TableCell className="min-w-0 overflow-hidden whitespace-normal text-muted-foreground">
                      {item.lastUsedAt ? formatDateTime(item.lastUsedAt) : t("openApiKeys.neverUsed")}
                    </TableCell>
                    <TableCell className="min-w-0 overflow-hidden whitespace-normal">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className={item.status === "expired" ? "font-medium text-destructive" : "text-muted-foreground"}>
                          {formatDateTime(item.expiresAt)}
                        </span>
                        {isAdmin && item.status !== "revoked" && (
                          <ExpiryDatePicker
                            compact
                            align="end"
                            disabled={renewMutation.isPending}
                            triggerLabel={t("openApiKeys.renewAction")}
                            ariaLabel={`${t("openApiKeys.renewAction")} ${item.name}`}
                            value={{ mode: "custom", expiresAt: item.expiresAt }}
                            onChange={(expiry) => renewMutation.mutate({ item, expiry })}
                          />
                        )}
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </PageColumn>
    </PageFrame>
  );
}
