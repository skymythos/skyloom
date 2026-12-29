import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, KeyRound, PlugZap } from "lucide-react";
import { Link, useLocation } from "react-router-dom";
import { useI18n } from "../use-i18n";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { CapabilityPicker } from "../capabilities/capability-picker";
import { McpToolPolicyEditor } from "../mcp-governance/mcp-tool-policy-editor";
import { PageSection } from "../product/page";
import { useCurrentIdentity } from "../../lib/auth-api";
import {
  ensureWorkspaceDefaultEnvironment,
  listEnvironmentVariables,
  type EnvironmentVariable,
} from "../../lib/environment-config-api";
import { canManageWorkspaceSettings } from "../../lib/workspace-settings-api";
import { capabilityReferenceKey } from "../../pages/agent-create-capabilities";
import { useAgentCapabilityCatalog, type AgentCapabilityOption } from "../../pages/agent-capability-data";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";

export function EmployeeMcpEditor({
  capabilities,
  onChange,
  workspaceId,
  employeeId,
  readOnly = false,
  showConnectionsLink = false,
  footer,
}: {
  capabilities: FusionManagedCapabilityRef[];
  onChange: (next: FusionManagedCapabilityRef[]) => void;
  workspaceId: string;
  employeeId?: string;
  readOnly?: boolean;
  showConnectionsLink?: boolean;
  footer?: ReactNode;
}) {
  const { t } = useI18n();
  const location = useLocation();
  const identity = useCurrentIdentity();
  const canManageShared = canManageWorkspaceSettings(identity.data, workspaceId);
  const catalog = useAgentCapabilityCatalog(workspaceId);
  const selected = capabilities.filter((ref) => ref.kind === "mcp");
  const currentPath = `${location.pathname}${location.search}`;
  const connectionsHref = `/w/${encodeURIComponent(workspaceId)}/connectors?${new URLSearchParams({
    scope: "shared",
    ...(employeeId ? { employeeId } : {}),
    returnTo: currentPath,
  }).toString()}`;

  const wsEnv = useQuery({
    queryKey: ["workspace-default-environment", workspaceId],
    queryFn: () => ensureWorkspaceDefaultEnvironment(workspaceId),
    enabled: Boolean(workspaceId && canManageShared && !readOnly),
    retry: false,
  });

  const sharedVars = useQuery({
    queryKey: ["workspace-shared-variables", workspaceId, wsEnv.data?.id ?? ""],
    queryFn: () => listEnvironmentVariables(wsEnv.data!.id),
    enabled: Boolean(wsEnv.data?.id && canManageShared && !readOnly),
    retry: false,
  });

  const varMap = new Map<string, EnvironmentVariable>();
  for (const v of sharedVars.data ?? []) varMap.set(v.key, v);

  const skillSecrets = capabilities
    .filter((ref) => ref.kind === "skill")
    .flatMap((ref) => {
      const opt = (catalog.data ?? []).find((item) => item.kind === "skill" && item.name === ref.name);
      return (opt?.requiredSecrets ?? []).map((key) => ({
        skillName: opt?.displayName || ref.name,
        key,
      }));
    });

  if (readOnly) {
    return (
      <PageSection variant="plain" title={t("employee.platform.editor.mcpSelected")}>
        {selected.length ? (
          <div className="flex flex-wrap gap-2">
            {selected.map((ref) => (
              <Badge key={capabilityReferenceKey(ref)} tone="muted" className="gap-1">
                <PlugZap aria-hidden="true" className="size-3" />
                {ref.name}
              </Badge>
            ))}
          </div>
        ) : (
          <p className="text-sm text-muted-foreground">{t("employee.platform.editor.mcpEmpty")}</p>
        )}
        {showConnectionsLink && (
          <Button asChild variant="ghost" size="sm" className="mt-4 w-fit">
            <Link to={connectionsHref}>{t("employee.platform.mcp.openConnectors")}</Link>
          </Button>
        )}
      </PageSection>
    );
  }

  const updateMcpRef = (target: FusionManagedCapabilityRef, nextRef: FusionManagedCapabilityRef) => {
    onChange(
      capabilities.map((item) =>
        capabilityReferenceKey(item) === capabilityReferenceKey(target) ? nextRef : item,
      ),
    );
  };

  const renderMcpControls = (
    ref: FusionManagedCapabilityRef,
    update: (next: FusionManagedCapabilityRef) => void,
  ) => {
    const opt = findMcpOption(catalog.data ?? [], ref);
    const effectiveMode = resolveEffectiveMode(ref, opt);
    const isBotOnly = opt?.authType === "enterprise_connector";
    const isOauthOnly = opt?.authType === "oauth";
    const sharedKeys = opt?.sharedEnvironmentKeys ?? [];
    const sharedState = evaluateSharedKeyState(sharedKeys, varMap, employeeId);
    const sharedLink = `/w/${encodeURIComponent(workspaceId)}/connectors?${new URLSearchParams({
      scope: "shared",
      ...(ref.assetId ? { connector: ref.assetId } : {}),
      ...(employeeId ? { employeeId } : {}),
      returnTo: currentPath,
    }).toString()}`;
    const personalLink = `/w/${encodeURIComponent(workspaceId)}/connectors?${new URLSearchParams({
      ...(ref.assetId ? { connector: `mcp:${ref.assetId}` } : {}),
      returnTo: currentPath,
    }).toString()}`;

    return (
      <div className="grid min-w-0 gap-2.5 pt-1">
        <div className="flex flex-wrap items-center justify-between gap-2">
          {isBotOnly ? (
            <Badge tone="info">{t("employee.platform.mcp.modeBot")}</Badge>
          ) : (
            <div className="inline-flex items-center gap-1 rounded-md border border-border bg-surface-subtle p-0.5">
              {!isOauthOnly && (
                <Button
                  type="button"
                  size="xs"
                  variant={effectiveMode === "workspace" ? "secondary" : "ghost"}
                  onClick={() => update({ ...ref, credentialMode: "workspace" })}
                >
                  {t("employee.platform.mcp.modeShared")}
                </Button>
              )}
              <Button
                type="button"
                size="xs"
                variant={effectiveMode === "obo" ? "secondary" : "ghost"}
                onClick={() => update({ ...ref, credentialMode: "obo" })}
              >
                {t("employee.platform.mcp.modePersonal")}
              </Button>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-2">
            {effectiveMode === "workspace" && sharedKeys.length > 0 && canManageShared && (
              <Badge tone={sharedState === "authorized" ? "success" : "warning"}>
                {t(
                  sharedState === "authorized"
                    ? "employee.platform.mcp.statusAuthorized"
                    : sharedState === "unauthorized"
                      ? "employee.platform.mcp.statusUnauthorized"
                      : "employee.platform.mcp.statusMissing",
                )}
              </Badge>
            )}
            {effectiveMode === "workspace" ? (
              <Button asChild variant="outline" size="xs">
                <Link to={sharedLink}>
                  {t("employee.platform.mcp.keysAndAccess")}
                  <ArrowUpRight className="size-3" aria-hidden="true" />
                </Link>
              </Button>
            ) : effectiveMode === "obo" ? (
              <Button asChild variant="outline" size="xs">
                <Link to={personalLink}>
                  {t("employee.platform.mcp.personalAuthorize")}
                  <ArrowUpRight className="size-3" aria-hidden="true" />
                </Link>
              </Button>
            ) : null}
          </div>
        </div>

        <McpToolPolicyEditor
          automatic
          workspaceId={workspaceId}
          environmentId={effectiveMode === "workspace" ? wsEnv.data?.id || "default" : "default"}
          credentialMode={effectiveMode}
          employeeId={employeeId}
          reference={ref}
          onChange={(toolPolicies) => update({ ...ref, credentialMode: effectiveMode, toolPolicies })}
        />
      </div>
    );
  };

  return (
    <div className="@container grid min-w-0 gap-5" data-slot="employee-mcp-editor">
      <CapabilityPicker
        value={capabilities}
        onChange={onChange}
        options={catalog.data ?? []}
        loading={catalog.isPending}
        failed={catalog.isError}
        onRetry={() => void catalog.refetch()}
        kinds={["mcp"]}
        initialKind="mcp"
        renderMcpTools={renderMcpControls}
      />

      {selected.length > 0 && (
        <div className="divide-y divide-border rounded-lg border border-border px-3.5" data-slot="employee-mounted-mcp-list">
          {selected.map((ref) => {
            const opt = findMcpOption(catalog.data ?? [], ref);
            return (
              <div key={capabilityReferenceKey(ref)} className="grid gap-2 py-3">
                <div className="flex items-center gap-2 text-sm font-medium text-foreground">
                  <PlugZap className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <span className="truncate">{opt?.displayName || ref.name}</span>
                </div>
                {renderMcpControls(ref, (nextRef) => updateMcpRef(ref, nextRef))}
              </div>
            );
          })}
        </div>
      )}

      {skillSecrets.length > 0 && (
        <PageSection variant="plain" title={t("employee.platform.mcp.scriptSecrets")}>
          <div className="divide-y divide-border rounded-lg border border-border px-3">
            {skillSecrets.map(({ skillName, key }) => {
              const state = evaluateSharedKeyState([key], varMap, employeeId);
              const link = `/w/${encodeURIComponent(workspaceId)}/connectors?${new URLSearchParams({
                scope: "shared",
                connector: key,
                ...(employeeId ? { employeeId } : {}),
                returnTo: currentPath,
              }).toString()}`;
              return (
                <div key={`${skillName}:${key}`} className="flex flex-wrap items-center justify-between gap-2 py-2.5 text-xs">
                  <div className="flex flex-wrap items-center gap-2">
                    <KeyRound className="size-3.5 text-muted-foreground" aria-hidden="true" />
                    <span className="font-medium text-foreground">{skillName}</span>
                    <code className="rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-2xs text-muted-foreground">
                      {key}
                    </code>
                  </div>
                  <div className="flex items-center gap-2">
                    {canManageShared && (
                      <Badge tone={state === "authorized" ? "success" : "warning"}>
                        {t(
                          state === "authorized"
                            ? "employee.platform.mcp.statusAuthorized"
                            : state === "unauthorized"
                              ? "employee.platform.mcp.statusUnauthorized"
                              : "employee.platform.mcp.statusMissing",
                        )}
                      </Badge>
                    )}
                    <Button asChild variant="outline" size="xs">
                      <Link to={link}>
                        {t("employee.platform.mcp.keysAndAccess")}
                        <ArrowUpRight className="size-3" aria-hidden="true" />
                      </Link>
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        </PageSection>
      )}

      {showConnectionsLink && (
        <Button asChild variant="ghost" size="sm" className="w-fit">
          <Link to={connectionsHref}>
            {t("employee.platform.mcp.openConnectors")}
            <ArrowUpRight className="size-3.5" aria-hidden="true" />
          </Link>
        </Button>
      )}
      {footer}
    </div>
  );
}

function findMcpOption(options: AgentCapabilityOption[], ref: FusionManagedCapabilityRef): AgentCapabilityOption | undefined {
  return options.find(
    (opt) => opt.kind === "mcp" && ((ref.assetId && opt.reference?.assetId === ref.assetId) || opt.name === ref.name),
  );
}

function resolveEffectiveMode(
  ref: FusionManagedCapabilityRef,
  opt?: AgentCapabilityOption,
): "workspace" | "obo" | "bot" {
  if (opt?.authType === "enterprise_connector") return "bot";
  if (opt?.authType === "oauth") return "obo";
  if (ref.credentialMode === "obo" || ref.credentialMode === "workspace" || ref.credentialMode === "bot") {
    return ref.credentialMode;
  }
  return opt?.personalParametersRequired ? "obo" : "workspace";
}

function evaluateSharedKeyState(
  keys: string[],
  varMap: Map<string, EnvironmentVariable>,
  employeeId?: string,
): "authorized" | "unauthorized" | "missing" {
  if (!keys.length) return "authorized";
  for (const key of keys) {
    const v = varMap.get(key);
    if (!v?.configured) return "missing";
    if (employeeId && v.employeeAllowlistSet && !(v.allowedEmployeeIds ?? []).includes(employeeId)) {
      return "unauthorized";
    }
  }
  return "authorized";
}
