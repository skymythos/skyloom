import { PlugZap } from "lucide-react";
import type { ReactNode } from "react";
import { useI18n } from "../use-i18n";
import { Badge } from "../ui/badge";
import { McpToolPolicyEditor } from "../mcp-governance/mcp-tool-policy-editor";
import { CapabilityPicker } from "../capabilities/capability-picker";
import { PageSection } from "../product/page";
import { Link, useLocation } from "react-router-dom";
import { Button } from "../ui/button";
import { capabilityReferenceKey } from "../../pages/agent-create-capabilities";
import { useAgentCapabilityCatalog } from "../../pages/agent-capability-data";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";

/** 创建与详情共用：从真实 Marketplace 目录选择 MCP；不按可见范围再分栏。 */
export function EmployeeMcpEditor({
  capabilities,
  onChange,
  workspaceId,
  readOnly = false,
  showConnectionsLink = false,
  footer,
}: {
  capabilities: FusionManagedCapabilityRef[];
  onChange: (next: FusionManagedCapabilityRef[]) => void;
  workspaceId: string;
  readOnly?: boolean;
  showConnectionsLink?: boolean;
  footer?: ReactNode;
}) {
  const { t } = useI18n();
  const location = useLocation();
  const catalog = useAgentCapabilityCatalog(workspaceId);
  const selected = capabilities.filter(ref => ref.kind === "mcp");
  const currentPath = `${location.pathname}${location.search}`;
  const connectionsHref = `/w/${encodeURIComponent(workspaceId)}/connectors?${new URLSearchParams({ type: "mcp", returnTo: currentPath }).toString()}`;
  if (readOnly) {
    return <PageSection variant="plain" title={t("employee.platform.editor.mcpSelected")}>
      {selected.length ? <div className="flex flex-wrap gap-2">{selected.map(ref => <Badge key={capabilityReferenceKey(ref)} tone="muted" className="gap-1"><PlugZap aria-hidden="true" className="size-3" />{ref.name}</Badge>)}</div> : <p className="text-sm text-muted-foreground">{t("employee.platform.editor.mcpEmpty")}</p>}
      {showConnectionsLink && <Button asChild variant="ghost" size="sm" className="mt-4 w-fit"><Link to={connectionsHref}>{t("employee.platform.abilities.mcpConnections")}</Link></Button>}
    </PageSection>;
  }
  return <div className="@container grid min-w-0 gap-5" data-slot="employee-mcp-editor">
    <CapabilityPicker
      value={capabilities}
      onChange={onChange}
      options={catalog.data ?? []}
      loading={catalog.isPending}
      failed={catalog.isError}
      onRetry={() => void catalog.refetch()}
      kinds={["mcp"]}
      initialKind="mcp"
      renderMcpTools={(ref, update) => (
        <McpToolPolicyEditor
          automatic
          workspaceId={workspaceId}
          environmentId="default"
          reference={ref}
          onChange={toolPolicies => update({ ...ref, toolPolicies })}
        />
      )}
    />
    {showConnectionsLink && <Button asChild variant="ghost" size="sm" className="w-fit"><Link to={connectionsHref}>{t("employee.platform.abilities.mcpConnections")}</Link></Button>}
    {footer}
  </div>;
}
