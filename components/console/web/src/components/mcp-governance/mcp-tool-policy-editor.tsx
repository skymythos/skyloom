import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, Lock, Plus } from "lucide-react";
import { useState } from "react";
import {
  discoverMCPTools,
  getMCPAssetPolicy,
  MCPAssetError,
  mcpAssetErrorMessage,
  type MCPAssetPolicy,
  type MCPToolExecutionPolicy,
} from "../../lib/mcp-assets-api";
import { createRequestId } from "../../lib/request-id";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { SelectControl } from "../ui/select";
import { useI18n } from "../use-i18n";

type Rules = Record<string, MCPToolExecutionPolicy>;
type Props = {
  workspaceId: string;
  environmentId: string;
  credentialMode?: "workspace" | "obo" | "bot";
  employeeId?: string;
  environmentMissing?: boolean;
  automatic?: boolean;
  reference: Pick<FusionManagedCapabilityRef, "assetId" | "version" | "toolPolicies">;
  onChange: (rules: Rules) => void;
};

function marketRule(policy: MCPAssetPolicy, tool: string): MCPToolExecutionPolicy {
  if (!policy.enabled) return "deny";
  const rule = Object.hasOwn(policy.toolPolicies, tool) ? policy.toolPolicies[tool] : policy.defaultPolicy;
  return rule || "allow";
}

export function McpToolPolicyEditor({ workspaceId, environmentId, credentialMode, employeeId, environmentMissing = false, automatic, reference, onChange }: Props) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [manual, setManual] = useState("");
  const { assetId = "", version, toolPolicies: rules = {} } = reference;
  const tools = useQuery({
    queryKey: ["mcp-binding-tools", workspaceId, assetId, version, environmentId, credentialMode ?? "", employeeId ?? ""],
    queryFn: () =>
      discoverMCPTools(
        t,
        {
          assetId,
          version,
          workspaceId,
          environmentId,
          ...(credentialMode ? { credentialMode } : {}),
          ...(employeeId ? { employeeId } : {}),
        },
        createRequestId(),
      ),
    enabled: open && !environmentMissing && Boolean(assetId && workspaceId),
    retry: false,
  });
  const policy = useQuery({
    queryKey: ["mcp-binding-policy", workspaceId, assetId],
    queryFn: () => getMCPAssetPolicy(assetId),
    enabled: open && Boolean(assetId),
    retry: false,
  });
  const market = policy.isSuccess ? policy.data : undefined;
  const entries = new Map((tools.data?.tools ?? []).map((tool) => [tool.name, tool.description]));
  for (const name of Object.keys(rules)) if (!entries.has(name)) entries.set(name, "");
  const count = Object.keys(rules).length;
  const reason = tools.error instanceof MCPAssetError ? mcpAssetErrorMessage(t, tools.error.code, tools.error.details, { credentialMode }) : "";
  const name = manual.trim();
  const canAdd =
    market?.enabled && /^[A-Za-z0-9_.:-]{1,128}$/.test(name) && !entries.has(name) && marketRule(market, name) !== "deny";
  function edit(tool: string, value: string) {
    if (!market) return;
    const base = marketRule(market, tool);
    const next = { ...rules };
    if (value === "inherit") delete next[tool];
    else if (value === "deny" || (value === "ask" && base !== "deny") || (value === "allow" && base === "allow")) {
      onChange({ ...rules, [tool]: value });
      return;
    } else return;
    onChange(next);
  }
  return (
    <div className="grid min-w-0 gap-2 pb-2">
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" size="sm" variant="outline" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? (
            <ChevronDown className="size-3.5" aria-hidden="true" />
          ) : (
            <ChevronRight className="size-3.5" aria-hidden="true" />
          )}
          {t(open ? "autopilot.editor.catalogCollapse" : "autopilot.editor.catalogConfigure")}
        </Button>
        {count > 0 && <Badge tone="info">{t("agentCreate.customPolicies", { count })}</Badge>}
        {open && market && count > 0 && (
          <Button type="button" size="xs" variant="ghost" onClick={() => onChange({})}>
            {t("autopilot.editor.resetRules")}
          </Button>
        )}
      </div>
      {open && (
        <div className="grid min-w-0 gap-2 rounded-lg border border-border-soft bg-background p-3">
          {!assetId ? (
            <p role="status" className="text-xs text-warning">
              {t("autopilot.editor.catalogNoAssetId")}
            </p>
          ) : (
            <>
              {environmentMissing && (
                <p role="status" className="text-xs text-warning">
                  {t("autopilot.editor.catalogWorkspaceEnvRequired")}
                </p>
              )}
              {(policy.isPending || (!environmentMissing && tools.isPending)) && (
                <p role="status" className="text-xs text-muted-foreground">
                  {t("autopilot.editor.catalogLoading")}
                </p>
              )}
              {(policy.isError || (!environmentMissing && tools.isError)) && (
                <div role="alert" className="flex flex-wrap items-center justify-between gap-2 text-xs text-warning">
                  <span>
                    {t(policy.isError ? "autopilot.editor.policyFailed" : "autopilot.editor.catalogFailed")} {reason}
                  </span>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    onClick={() => {
                      if (policy.isError) void policy.refetch();
                      if (tools.isError) void tools.refetch();
                    }}
                  >
                    {t("mcp.allowedTools.retry")}
                  </Button>
                </div>
              )}
              {market && !market.enabled && (
                <p role="status" className="text-xs text-destructive">
                  {t("autopilot.editor.marketDisabledNotice")}
                </p>
              )}
              {market?.enabled && automatic && (
                <p className="text-xs text-muted-foreground">{t("autopilot.editor.automaticNotice")}</p>
              )}
              {market && !environmentMissing && tools.isSuccess && !entries.size && (
                <p className="text-xs text-muted-foreground">{t("autopilot.editor.catalogEmpty")}</p>
              )}
            </>
          )}
          {market &&
            Array.from(entries, ([tool, description]) => {
              const base = marketRule(market, tool);
              const configured = Object.hasOwn(rules, tool) ? rules[tool] : undefined;
              const restricted = base === "deny" || (base === "ask" && configured === "allow");
              return (
                <div
                  key={tool}
                  className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-b border-border-soft py-2"
                >
                  <div className="grid min-w-0 flex-1 basis-44 gap-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <code className="break-all text-xs font-medium">{tool}</code>
                      <Badge tone={base === "deny" ? "destructive" : base === "ask" ? "warning" : "default"}>
                        {t("autopilot.editor.marketPolicyLabel", { policy: base })}
                      </Badge>
                    </div>
                    {description && <span className="line-clamp-2 break-words text-xs text-muted-foreground">{description}</span>}
                    {configured && restricted && configured !== "deny" && (
                      <span className="text-xs text-warning">{t("autopilot.editor.constrained")}</span>
                    )}
                    {configured && restricted && (
                      <Button className="w-fit" variant="ghost" size="xs" type="button" onClick={() => edit(tool, "inherit")}>
                        {t("autopilot.editor.resetTool")}
                      </Button>
                    )}
                  </div>
                  {base === "deny" ? (
                    <Badge tone="destructive">
                      <Lock className="size-3" aria-hidden="true" />
                      {t("autopilot.editor.marketDenyLocked")}
                    </Badge>
                  ) : (
                    <SelectControl
                      ariaLabel={tool}
                      triggerClassName="w-52 max-w-full"
                      placeholder={t("autopilot.editor.policyDecision")}
                      value={restricted ? "inherit" : (configured ?? "inherit")}
                      options={[
                        { value: "inherit", label: t("autopilot.editor.policyInheritMarket", { policy: base }) },
                        ...(base === "allow" ? [{ value: "allow", label: t("autopilot.editor.policyAllow") }] : []),
                        { value: "ask", label: t("autopilot.editor.policyAsk") },
                        { value: "deny", label: t("autopilot.editor.policyDeny") },
                      ]}
                      onChange={(value) => edit(tool, value)}
                    />
                  )}
                </div>
              );
            })}
          {market?.enabled && (
            <div className="flex flex-wrap items-center gap-2">
              <Input
                aria-label={t("autopilot.editor.policyTool")}
                placeholder={t("autopilot.editor.policyTool")}
                className="max-w-xs"
                value={manual}
                onChange={(event) => setManual(event.target.value)}
              />
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={!canAdd}
                onClick={() => {
                  edit(name, "ask");
                  setManual("");
                }}
              >
                <Plus className="size-3.5" aria-hidden="true" />
                {t("autopilot.editor.policyAdd")}
              </Button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
