import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { canManageWorkspaceSettings } from "../../lib/workspace-settings-api";
import { useCurrentIdentity } from "../../lib/auth-api";
import {
  filterKeysForResource,
  listOpenApiKeys,
  openApiKeyCreateHref,
  openApiKeyDetailHref,
  openApiKeysHref,
  openApiKeysQueryKeys,
  type OpenApiKeyResourceType,
  type OpenApiKeyScope,
} from "../../lib/openapi-keys-api";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";
import { useI18n } from "../use-i18n";
import { PageSection, PageState } from "./page";

export function ResourceOpenApiKeysSummary({
  workspaceId,
  resourceId,
  resourceType,
  primaryScope,
  scopes,
}: {
  workspaceId: string;
  resourceId: string;
  resourceType: OpenApiKeyResourceType;
  primaryScope: OpenApiKeyScope;
  scopes: readonly OpenApiKeyScope[];
}) {
  const { t, formatDateTime } = useI18n();
  const identity = useCurrentIdentity();
  const isAdmin = canManageWorkspaceSettings(identity.data, workspaceId);
  const keysQuery = useQuery({
    queryKey: openApiKeysQueryKeys.list(workspaceId, { resourceType, resourceId }),
    queryFn: () => listOpenApiKeys({ workspaceId, resourceType, resourceId }),
    enabled: Boolean(workspaceId && resourceId),
    retry: false,
  });

  const matchingKeys = filterKeysForResource(keysQuery.data ?? [], scopes, resourceId);

  const actions = isAdmin ? (
    <div className="flex flex-wrap items-center gap-2">
      <Button asChild size="sm" variant="outline">
        <Link to={openApiKeyCreateHref(workspaceId, { scope: primaryScope, resourceType, resourceId })}>
          {t("openApiKeys.resourceSummary.createForResource")}
        </Link>
      </Button>
      <Button asChild size="sm" variant="ghost">
        <Link to={openApiKeysHref(workspaceId)}>
          {t("openApiKeys.resourceSummary.manageAll")}
        </Link>
      </Button>
    </div>
  ) : undefined;

  return (
    <PageSection
      title={t("openApiKeys.resourceSummary.title")}
      description={t("openApiKeys.resourceSummary.description")}
      actions={actions}
      variant="plain"
    >
      {!isAdmin && identity.data && (
        <p className="mb-3 rounded-md bg-muted px-3 py-2 text-xs text-muted-foreground">
          {t("openApiKeys.resourceSummary.nonAdminHint")}
        </p>
      )}
      {keysQuery.isLoading ? (
        <PageState size="compact" kind="loading" title={t("common.loading")} />
      ) : keysQuery.isError ? (
        <PageState
          size="compact"
          kind="error"
          title={t("feedback.loadFailed.title")}
          action={<Button type="button" size="sm" variant="outline" onClick={() => void keysQuery.refetch()}>{t("common.retry")}</Button>}
        />
      ) : matchingKeys.length === 0 ? (
        <p className="text-xs text-muted-foreground">{t("openApiKeys.resourceSummary.empty")}</p>
      ) : (
        <Table className="text-xs" aria-label={t("openApiKeys.resourceSummary.title")}>
          <TableHeader>
            <TableRow>
              <TableHead>{t("openApiKeys.colName")}</TableHead>
              <TableHead>{t("openApiKeys.colGrants")}</TableHead>
              <TableHead>{t("openApiKeys.colStatus")}</TableHead>
              <TableHead>{t("openApiKeys.colExpires")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {matchingKeys.map((item) => {
              const hasWildcard = item.grants.some(
                (g) => scopes.includes(g.scope) && g.resourceType === "workspace",
              );
              const statusTone = item.status === "active"
                ? "success"
                : item.status === "expiring_soon"
                  ? "warning"
                  : item.status === "owner_inactive" || item.status === "expired"
                    ? "destructive"
                    : "muted";
              return (
                <TableRow key={item.id}>
                  <TableCell>
                    <div className="flex flex-col gap-0.5">
                      {isAdmin ? (
                        <Link className="font-semibold text-primary hover:underline" to={openApiKeyDetailHref(workspaceId, item.id)}>
                          {item.name}
                        </Link>
                      ) : (
                        <span className="font-semibold text-foreground">{item.name}</span>
                      )}
                      <code className="font-mono text-2xs text-muted-foreground">{item.displayPrefix}</code>
                    </div>
                  </TableCell>
                  <TableCell>
                    <Badge tone={hasWildcard ? "info" : "default"}>
                      {t(hasWildcard ? "openApiKeys.resourceSummary.scopeAll" : "openApiKeys.resourceSummary.scopeTargeted")}
                    </Badge>
                  </TableCell>
                  <TableCell>
                    <Badge tone={statusTone}>{t(`openApiKeys.status.${item.status}`)}</Badge>
                  </TableCell>
                  <TableCell className="text-muted-foreground">{formatDateTime(item.expiresAt)}</TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
    </PageSection>
  );
}
