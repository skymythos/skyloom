import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight } from "lucide-react";
import { discoverMCPTools, MCPAssetError, mcpAssetErrorMessage } from "../../lib/mcp-assets-api";
import { createRequestId } from "../../lib/request-id";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Input } from "../ui/input";
import { useI18n } from "../use-i18n";
import type { ArtifactConfiguration } from "../../lib/http-api";

export interface MCPAllowedToolsItem {
  key: string;
  label: string;
  assetId?: string;
  version?: string;
}

const VALID_TOOL_NAME = /^[A-Za-z0-9_.:-]{1,128}$/;

export function MCPAllowedToolsEditor({
  workspaceId,
  environmentId = "default",
  items,
  value,
  onChange,
  disabled = false,
  inline = false,
}: {
  workspaceId: string;
  environmentId?: string;
  items: MCPAllowedToolsItem[];
  value: Record<string, string[] | undefined>;
  onChange: (next: Record<string, string[]>) => void;
  disabled?: boolean;
  inline?: boolean;
}) {
  const { t } = useI18n();
  if (items.length === 0) return null;

  const setEntry = (key: string, nextTools: string[] | undefined) => {
    const next: Record<string, string[]> = {};
    for (const [k, v] of Object.entries(value)) {
      if (k !== key && v !== undefined) next[k] = v;
    }
    if (nextTools !== undefined) {
      next[key] = [...new Set(nextTools)];
    }
    onChange(next);
  };

  return (
    <div className={inline ? "grid gap-2" : "grid gap-2.5 rounded-lg border border-border-soft bg-surface-subtle p-3"} data-slot="mcp-allowed-tools-editor">
      {!inline && <div className="grid gap-0.5">
        <span className="text-xs font-medium text-foreground">{t("mcp.allowedTools.title")}</span>
        <p className="text-3xs leading-4 text-muted-foreground">{t("mcp.allowedTools.hint")}</p>
      </div>}
      <div className="grid gap-2">
        {items.map((item) => (
          <MCPAllowedToolsRow
            key={item.key}
            workspaceId={workspaceId}
            environmentId={environmentId}
            item={item}
            selected={value[item.key]}
            disabled={disabled}
            inline={inline}
            onUpdate={(nextTools) => setEntry(item.key, nextTools)}
          />
        ))}
      </div>
    </div>
  );
}

export function mergeTaskArtifactAllowedTools(
  artifacts: ArtifactConfiguration["artifacts"],
  mcpAllowedTools: Record<string, string[]>,
): ArtifactConfiguration["artifacts"] {
  return artifacts.map((artifact) =>
    artifact.kind === "mcp" && Object.prototype.hasOwnProperty.call(mcpAllowedTools, artifact.id)
      ? { ...artifact, allowedTools: mcpAllowedTools[artifact.id] }
      : artifact,
  );
}

export function TaskMCPAllowedToolsField({
  workspaceId,
  artifacts,
  value,
  onChange,
  disabled,
}: {
  workspaceId: string;
  artifacts: ArtifactConfiguration["artifacts"];
  value: Record<string, string[]>;
  onChange: (next: Record<string, string[]>) => void;
  disabled?: boolean;
}) {
  const mcpItems: MCPAllowedToolsItem[] = artifacts
    .filter((item) => item.kind === "mcp")
    .map((item) => ({ key: item.id, label: item.id, assetId: item.id, version: item.version }));
  if (mcpItems.length === 0) return null;
  return (
    <div className="border-b border-border-soft py-4">
      <MCPAllowedToolsEditor workspaceId={workspaceId} items={mcpItems} value={value} onChange={onChange} disabled={disabled} />
    </div>
  );
}

function MCPAllowedToolsRow({
  workspaceId,
  environmentId,
  item,
  selected,
  disabled,
  inline,
  onUpdate,
}: {
  workspaceId: string;
  environmentId: string;
  item: MCPAllowedToolsItem;
  selected: string[] | undefined;
  disabled: boolean;
  inline: boolean;
  onUpdate: (nextTools: string[] | undefined) => void;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const [manualName, setManualName] = useState("");
  const [manualError, setManualError] = useState("");

  const canDiscover = Boolean(item.assetId && workspaceId);
  const discoveryQuery = useQuery({
    queryKey: ["mcp-allowed-tools", "discover", workspaceId, item.assetId ?? "", item.version ?? "current", environmentId],
    queryFn: () => discoverMCPTools(t, { assetId: item.assetId!, version: item.version || "current", workspaceId, environmentId }, createRequestId()),
    enabled: expanded && canDiscover,
    retry: false,
  });

  const discoveredTools = discoveryQuery.data?.tools ?? [];
  const discoveryErrorReason = discoveryQuery.error instanceof MCPAssetError
    ? mcpAssetErrorMessage(t, discoveryQuery.error.code, discoveryQuery.error.details)
    : undefined;
  const discoveredNames = discoveredTools.map((tool) => tool.name);
  const customNames = (selected ?? []).filter((name) => !discoveredNames.includes(name));
  const allKnownNames = [...discoveredNames, ...customNames];

  const badge = selected === undefined
    ? <Badge tone="default">{t("mcp.allowedTools.badgeAll")}</Badge>
    : selected.length === 0
      ? <Badge tone="destructive">{t("mcp.allowedTools.badgeNone")}</Badge>
      : <Badge tone="info">{t("mcp.allowedTools.badgeCount", { count: selected.length })}</Badge>;

  const toggleTool = (toolName: string, checked: boolean) => {
    if (disabled) return;
    if (selected === undefined) {
      if (checked) return;
      onUpdate(allKnownNames.filter((name) => name !== toolName));
      return;
    }
    if (checked) {
      onUpdate([...selected, toolName]);
    } else {
      onUpdate(selected.filter((name) => name !== toolName));
    }
  };

  const handleAddManual = () => {
    if (disabled) return;
    const trimmed = manualName.trim();
    if (!VALID_TOOL_NAME.test(trimmed)) {
      setManualError(t("mcp.allowedTools.invalidToolName"));
      return;
    }
    setManualError("");
    setManualName("");
    if (selected === undefined) {
      onUpdate([trimmed]);
    } else if (!selected.includes(trimmed)) {
      onUpdate([...selected, trimmed]);
    }
  };

  return (
    <div className={inline ? "min-w-0" : "rounded-md border border-border bg-background"} data-mcp-key={item.key}>
      <div className={inline ? "flex flex-wrap items-center gap-2" : "flex flex-wrap items-center justify-between gap-2 px-3 py-2"}>
        <div className="flex min-w-0 items-center gap-2">
          {!inline && <span className="truncate text-xs font-medium text-foreground">{item.label}</span>}
          {badge}
        </div>
        <Button
          type="button"
          size="xs"
          variant={inline ? "outline" : "ghost"}
          aria-expanded={expanded}
          aria-label={`${expanded ? t("mcp.allowedTools.collapse") : t(inline ? "autopilot.editor.catalogConfigure" : "mcp.allowedTools.configure")} ${item.label}`}
          onClick={() => setExpanded((prev) => !prev)}
        >
          {expanded ? <ChevronDown className="size-3.5" aria-hidden="true" /> : <ChevronRight className="size-3.5" aria-hidden="true" />}
          {t(expanded ? "mcp.allowedTools.collapse" : inline ? "autopilot.editor.catalogConfigure" : "mcp.allowedTools.configure")}
        </Button>
      </div>
      {expanded && (
        <div className={inline ? "mt-2 grid gap-3 rounded-lg border border-border-soft p-3" : "grid gap-3 border-t border-border-soft px-3 py-2.5"}>
          {!disabled && (
            <div className="flex flex-wrap items-center gap-2">
              <Button type="button" size="xs" variant="outline" disabled={selected === undefined} onClick={() => onUpdate(undefined)}>
                {t("mcp.allowedTools.allowAll")}
              </Button>
              <Button type="button" size="xs" variant="outline" disabled={selected !== undefined && selected.length === 0} onClick={() => onUpdate([])}>
                {t("mcp.allowedTools.denyAll")}
              </Button>
            </div>
          )}

          {canDiscover && discoveryQuery.isPending && (
            <p className="text-xs text-muted-foreground">{t("mcp.allowedTools.loading")}</p>
          )}
          {canDiscover && discoveryQuery.isError && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded bg-destructive-soft px-2.5 py-1.5 text-xs text-destructive">
              <span>
                {t("mcp.allowedTools.loadFailed")}
                {discoveryErrorReason ? ` (${discoveryErrorReason})` : ""}
              </span>
              <Button type="button" size="xs" variant="outline" onClick={() => void discoveryQuery.refetch()}>
                {t("mcp.allowedTools.retry")}
              </Button>
            </div>
          )}
          {!canDiscover && (
            <p className="text-3xs text-muted-foreground">{t("mcp.allowedTools.manualHint")}</p>
          )}
          {canDiscover && !discoveryQuery.isPending && !discoveryQuery.isError && discoveredTools.length === 0 && (
            <p className="text-3xs text-muted-foreground">{t("mcp.allowedTools.emptyDiscovery")}</p>
          )}

          {(discoveredTools.length > 0 || customNames.length > 0) && (
            <ul className="grid gap-1.5 pr-1">
              {discoveredTools.map((tool) => {
                const checked = selected === undefined || selected.includes(tool.name);
                return (
                  <li key={tool.name} className="flex items-start gap-2 rounded px-1.5 py-1 hover:bg-surface-hover">
                    <Checkbox
                      checked={checked}
                      disabled={disabled}
                      aria-label={tool.name}
                      onCheckedChange={(value) => toggleTool(tool.name, value === true)}
                    />
                    <div className="grid min-w-0 gap-0.5">
                      <code className="break-all text-xs text-foreground">{tool.name}</code>
                      {tool.description && <span className="line-clamp-1 text-3xs text-muted-foreground">{tool.description}</span>}
                    </div>
                  </li>
                );
              })}
              {customNames.map((name) => (
                <li key={name} className="flex items-center justify-between gap-2 rounded px-1.5 py-1 hover:bg-surface-hover">
                  <div className="flex min-w-0 items-center gap-2">
                    <Checkbox
                      checked
                      disabled={disabled}
                      aria-label={name}
                      onCheckedChange={(value) => toggleTool(name, value === true)}
                    />
                    <code className="break-all text-xs text-foreground">{name}</code>
                    <Badge tone="muted">{t("mcp.allowedTools.customBadge")}</Badge>
                  </div>
                </li>
              ))}
            </ul>
          )}

          {!disabled && (
            <div className="grid gap-1">
              <div className="flex items-center gap-2">
                <Input
                  value={manualName}
                  placeholder={t("mcp.allowedTools.manualPlaceholder")}
                  aria-label={t("mcp.allowedTools.manualPlaceholder")}
                  onChange={(event) => {
                    setManualName(event.target.value);
                    if (manualError) setManualError("");
                  }}
                  onKeyDown={(event) => {
                    if (event.key === "Enter") {
                      event.preventDefault();
                      handleAddManual();
                    }
                  }}
                />
                <Button type="button" size="sm" variant="outline" onClick={handleAddManual}>
                  {t("mcp.allowedTools.add")}
                </Button>
              </div>
              {manualError && <p className="text-3xs text-destructive">{manualError}</p>}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
