import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, KeyRound, PlugZap, Plus, Sparkles } from "lucide-react";
import { Link, useSearchParams } from "react-router-dom";
import { employeesList } from "../../api/generated/employee/employee";
import {
  SharedConnectionDialog,
  type SharedConnectionEmployeeOption,
  type SharedConnectionItem,
} from "./shared-connection-dialog";
import { PageSection, PageState } from "../product/page";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";
import { useI18n } from "../use-i18n";
import {
  ensureWorkspaceDefaultEnvironment,
  getArtifactEnvironmentTemplate,
  listEnvironmentVariables,
  saveEnvironmentVariable,
  type EnvironmentVariable,
} from "../../lib/environment-config-api";
import { listMarketplaceAssets, listSkillDrafts } from "../../lib/http-api";
import { mcpAssetEnvironmentVariables } from "../../lib/mcp-assets-api";
import type { AuthIdentity, MarketplaceAsset } from "../../lib/types";
import { canManageWorkspaceSettings } from "../../lib/workspace-settings-api";
import { connectorMCPContent } from "../../pages/connector-types";
import { WorkspaceCredentialSettings } from "../../pages/workspace-credential-settings";

export function ConnectorWorkspaceShared({
  workspaceId,
  identity,
}: {
  workspaceId: string;
  identity: AuthIdentity;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [params, setParams] = useSearchParams();
  const focusConnector = params.get("connector") ?? "";
  const focusEmployeeId = params.get("employeeId") ?? "";
  const canManage = canManageWorkspaceSettings(identity, workspaceId);

  const [editingItem, setEditingItem] = useState<SharedConnectionItem | null>(null);
  const [creatingCustom, setCreatingCustom] = useState(false);
  const [autoOpenedFor, setAutoOpenedFor] = useState("");

  const wsEnv = useQuery({
    queryKey: ["workspace-default-environment", workspaceId],
    queryFn: () => ensureWorkspaceDefaultEnvironment(workspaceId),
    enabled: Boolean(workspaceId && canManage),
    retry: false,
  });

  const variables = useQuery({
    queryKey: ["workspace-shared-variables", workspaceId, wsEnv.data?.id ?? ""],
    queryFn: () => listEnvironmentVariables(wsEnv.data!.id),
    enabled: Boolean(wsEnv.data?.id && canManage),
    retry: false,
  });

  const mcpAssets = useQuery({
    queryKey: ["workspace-shared-mcp-assets", workspaceId],
    queryFn: async () => {
      const [workspaceAssets, publicAssets] = await Promise.all([
        listMarketplaceAssets({ scope: "workspace", workspaceId, kind: "mcp" }),
        listMarketplaceAssets({ scope: "public", workspaceId, kind: "mcp" }),
      ]);
      const seen = new Set<string>();
      const assets = [...workspaceAssets, ...publicAssets].filter((asset) => {
        if (seen.has(asset.id)) return false;
        seen.add(asset.id);
        return true;
      });
      const withKeys = await Promise.all(
        assets.map(async (asset) => {
          const keys = await resolveMCPSharedKeys(asset, workspaceId);
          return { asset, keys };
        }),
      );
      return withKeys.filter((item) => item.keys.length > 0);
    },
    enabled: Boolean(workspaceId),
    retry: false,
  });

  const skillDrafts = useQuery({
    queryKey: ["workspace-shared-skills", workspaceId],
    queryFn: () => listSkillDrafts({ workspaceId }),
    enabled: Boolean(workspaceId),
    retry: false,
  });

  const employees = useQuery({
    queryKey: ["workspace-shared-employees", workspaceId],
    queryFn: async () => {
      const res = await employeesList({ workspaceId, kind: "professional", lifecycle: "active", page: 1, size: 100 });
      return (res.data ?? []).map((emp): SharedConnectionEmployeeOption => ({
        id: emp.employeeId,
        name: emp.displayName,
        responsibility: emp.responsibility ?? "",
      }));
    },
    enabled: Boolean(workspaceId),
    retry: false,
  });

  const variableMap = useMemo(() => {
    const map = new Map<string, EnvironmentVariable>();
    for (const v of variables.data ?? []) map.set(v.key, v);
    return map;
  }, [variables.data]);

  const items = useMemo<SharedConnectionItem[]>(() => {
    const result: SharedConnectionItem[] = [];
    const claimedKeys = new Set<string>();
    for (const { asset, keys } of mcpAssets.data ?? []) {
      for (const k of keys) claimedKeys.add(k);
      result.push({
        id: `mcp:${asset.id}`,
        kind: "mcp",
        name: asset.displayName || asset.name,
        assetId: asset.id,
        version: asset.latestVersion || asset.releases.at(-1)?.version || "current",
        keys,
      });
    }
    for (const skill of skillDrafts.data ?? []) {
      const keys = (skill.requiredSecrets ?? []).filter(Boolean);
      if (!keys.length) continue;
      for (const k of keys) claimedKeys.add(k);
      result.push({
        id: `skill:${skill.capabilityId}`,
        kind: "skill",
        name: skill.displayName || skill.name,
        keys,
      });
    }
    for (const v of variables.data ?? []) {
      if (claimedKeys.has(v.key)) continue;
      result.push({
        id: `key:${v.key}`,
        kind: "custom",
        name: v.key,
        keys: [v.key],
      });
    }
    return result;
  }, [mcpAssets.data, skillDrafts.data, variables.data]);

  useEffect(() => {
    if (!focusConnector || !canManage || autoOpenedFor === focusConnector || !items.length) return;
    const matched = items.find(
      (item) =>
        item.id === focusConnector ||
        item.assetId === focusConnector ||
        item.keys.includes(focusConnector),
    );
    if (matched) {
      setAutoOpenedFor(focusConnector);
      setEditingItem(matched);
    }
  }, [autoOpenedFor, canManage, focusConnector, items]);

  const quickGrant = useMutation({
    mutationFn: async ({ item, employeeId }: { item: SharedConnectionItem; employeeId: string }) => {
      if (!wsEnv.data) return;
      for (const key of item.keys) {
        const existing = variableMap.get(key);
        if (!existing?.configured) continue;
        const nextAllowed = [...new Set([...(existing.allowedEmployeeIds ?? []), employeeId])];
        await saveEnvironmentVariable({
          environmentId: wsEnv.data.id,
          key,
          binding: { kind: "literal", secret: true },
          secret: existing.secret,
          allowedHosts: existing.allowedHosts,
          allowedEmployeeIds: nextAllowed,
          expectedRevision: existing.revision,
        });
      }
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["workspace-shared-variables", workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["mcp-binding-tools"] });
    },
  });

  const clearConnectorParam = () => {
    if (!params.has("connector")) return;
    const next = new URLSearchParams(params);
    next.delete("connector");
    setParams(next, { replace: true });
  };

  if (!canManage) {
    return (
      <PageSection>
        <p className="text-xs text-muted-foreground">{t("connectors.shared.readOnly")}</p>
      </PageSection>
    );
  }

  const focusEmployee = (employees.data ?? []).find((e) => e.id === focusEmployeeId);
  const loading = wsEnv.isLoading || variables.isLoading || mcpAssets.isLoading;

  return (
    <div className="grid gap-6" data-slot="connector-workspace-shared">
      <PageSection
        title={t("connectors.shared.sectionSystems")}
        actions={
          <Button size="sm" variant="outline" onClick={() => setCreatingCustom(true)}>
            <Plus className="size-3.5" aria-hidden="true" />
            {t("connectors.shared.newKey")}
          </Button>
        }
      >
        {loading ? (
          <PageState size="compact" kind="loading" title={t("common.loading")} />
        ) : !items.length ? (
          <PageState size="compact" kind="empty" title={t("connectors.shared.empty")} />
        ) : (
          <Table aria-label={t("connectors.shared.sectionSystems")} className="text-xs">
            <TableHeader>
              <TableRow>
                <TableHead>{t("connectors.shared.colService")}</TableHead>
                <TableHead>{t("connectors.shared.colKeys")}</TableHead>
                <TableHead>{t("connectors.shared.colEmployees")}</TableHead>
                <TableHead className="w-28">{t("connectors.shared.colStatus")}</TableHead>
                <TableHead className="w-52 text-right">{t("connectors.shared.colActions")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => {
                const vars = item.keys.map((k) => variableMap.get(k)).filter((v): v is EnvironmentVariable => Boolean(v));
                const ready = item.keys.every((k) => variableMap.get(k)?.configured);
                const allowlistSet = vars.some((v) => v.employeeAllowlistSet);
                const allowedIds = allowlistSet
                  ? [...new Set(vars.flatMap((v) => v.allowedEmployeeIds ?? []))]
                  : [];
                const allowedEmployees = (employees.data ?? []).filter((e) => allowedIds.includes(e.id));
                const needsFocusGrant = Boolean(
                  ready &&
                    focusEmployee &&
                    allowlistSet &&
                    !allowedIds.includes(focusEmployee.id),
                );
                return (
                  <TableRow key={item.id}>
                    <TableCell className="py-3 whitespace-normal">
                      <div className="flex items-center gap-2">
                        {item.kind === "mcp" ? (
                          <PlugZap className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                        ) : item.kind === "skill" ? (
                          <Sparkles className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                        ) : (
                          <KeyRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                        )}
                        <span className="font-medium text-foreground">{item.name}</span>
                        <Badge tone="muted">
                          {t(
                            item.kind === "mcp"
                              ? "connectors.shared.typeMcp"
                              : item.kind === "skill"
                                ? "connectors.shared.typeSkill"
                                : "connectors.shared.typeCustom",
                          )}
                        </Badge>
                      </div>
                    </TableCell>
                    <TableCell className="py-3 whitespace-normal">
                      <div className="flex flex-wrap gap-1">
                        {item.keys.map((k) => (
                          <code key={k} className="rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-2xs text-muted-foreground">
                            {k}
                          </code>
                        ))}
                      </div>
                    </TableCell>
                    <TableCell className="py-3 whitespace-normal">
                      {!ready ? (
                        <span className="text-muted-foreground">—</span>
                      ) : !allowlistSet ? (
                        <Badge tone="muted">{t("connectors.shared.allEmployeesLegacy")}</Badge>
                      ) : allowedEmployees.length === 0 ? (
                        <span className="text-warning">{t("connectors.shared.noEmployees")}</span>
                      ) : (
                        <div className="flex flex-wrap items-center gap-1.5">
                          {allowedEmployees.map((emp) => (
                            <Link
                              key={emp.id}
                              to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(emp.id)}&tab=mcp`}
                              className="inline-flex items-center gap-0.5 rounded-full border border-border bg-surface-subtle px-2 py-0.5 text-2xs font-medium text-foreground hover:border-console-action"
                            >
                              @{emp.name}
                              <ArrowUpRight className="size-3 text-muted-foreground" aria-hidden="true" />
                            </Link>
                          ))}
                        </div>
                      )}
                    </TableCell>
                    <TableCell className="py-3">
                      <Badge tone={ready ? "success" : "warning"}>
                        {t(ready ? "connectors.shared.statusReady" : "connectors.shared.statusPending")}
                      </Badge>
                    </TableCell>
                    <TableCell className="py-3 text-right">
                      <TableActions>
                        {needsFocusGrant && focusEmployee && (
                          <TableActionButton
                            disabled={quickGrant.isPending}
                            onClick={() => quickGrant.mutate({ item, employeeId: focusEmployee.id })}
                          >
                            {t("connectors.shared.grantEmployee", { name: focusEmployee.name })}
                          </TableActionButton>
                        )}
                        <TableActionButton onClick={() => setEditingItem(item)}>
                          {t(ready ? "connectors.shared.configureAuth" : "connectors.shared.setupAuth")}
                        </TableActionButton>
                      </TableActions>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </PageSection>

      <PageSection title={t("connectors.shared.sectionPlatform")}>
        <WorkspaceCredentialSettings workspaceId={workspaceId} />
      </PageSection>

      {(editingItem || creatingCustom) && wsEnv.data && (
        <SharedConnectionDialog
          workspaceId={workspaceId}
          environmentId={wsEnv.data.id}
          item={editingItem}
          variableMap={variableMap}
          employees={employees.data ?? []}
          focusEmployeeId={focusEmployeeId}
          onClose={() => {
            setEditingItem(null);
            setCreatingCustom(false);
            clearConnectorParam();
          }}
        />
      )}
    </div>
  );
}

async function resolveMCPSharedKeys(asset: MarketplaceAsset, workspaceId: string): Promise<string[]> {
  const content = connectorMCPContent(asset);
  const envRefKeys = content ? mcpAssetEnvironmentVariables(content) : [];
  if (envRefKeys.length > 0) return envRefKeys;
  const version = asset.latestVersion || asset.releases.at(-1)?.version;
  if (!version) return [];
  try {
    const tpl = await getArtifactEnvironmentTemplate({
      artifactKind: "mcp",
      artifactId: asset.id,
      artifactVersion: version,
      workspaceId,
    });
    return tpl.platformKeys ?? [];
  } catch {
    return [];
  }
}
