import { useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { Link } from "react-router-dom";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "../components/ui/tabs";
import { Textarea } from "../components/ui/textarea";
import { useI18n } from "../components/use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { saveMarketplaceAssetDraft } from "../lib/http-api";
import { mcpAssetEnvironmentVariables, mcpAssetVariables, readMCPAssetContent, type MCPAssetContent, type MCPConnection } from "../lib/mcp-assets-api";
import { useSettingsMutation } from "../lib/settings-mutation";
import type { MarketplaceAsset } from "../lib/types";
import { mcpEndpointIssue } from "./mcp-create-drawer";
import { definitionIssue, previewSource, submissionSource, type MCPKeyValueRow } from "./mcp-create-definition";
import { readMCPParameterRows } from "./mcp-source-bindings";
import { MCPSourceEditor } from "./mcp-source-editor";

function formatOpenAPIDocument(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed.startsWith("{") && !trimmed.startsWith("[")) return raw;
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2);
  } catch {
    return raw;
  }
}

function WorkbenchPreviewPanel({
  previewContent,
  openAPIDocument,
  workspaceId,
}: {
  previewContent: MCPAssetContent;
  openAPIDocument?: string;
  workspaceId: string;
}) {
  const { t } = useI18n();
  const hasInlineDoc = Boolean(openAPIDocument && openAPIDocument.trim().length > 0);
  const [previewMode, setPreviewMode] = useState<"json" | "openapi">("json");
  const effectiveMode = hasInlineDoc ? previewMode : "json";
  const envKeys = useMemo(
    () => [...new Set([...mcpAssetEnvironmentVariables(previewContent), ...mcpAssetVariables(previewContent)])].sort(),
    [previewContent],
  );

  return (
    <aside className="grid content-start gap-4 @2xl/workbench:border-l @2xl/workbench:border-border @2xl/workbench:pl-6">
      <section className="grid gap-2.5 rounded-xl border border-border bg-surface-raised p-4">
        <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
          <KeyRound size={14} className="text-muted-foreground" aria-hidden="true" />
          <span>{t("mcp.marketplaceMcpAssetDetail.envCredentialsTitle")}</span>
        </div>
        {envKeys.length > 0 ? (
          <div className="flex flex-wrap gap-1.5">
            {envKeys.map((key) => <Badge key={key} tone="muted" className="font-mono">{key}</Badge>)}
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">{t("mcp.marketplaceMcpAssetDetail.noEnvRequiredHint")}</p>
        )}
        <p className="text-2xs leading-5 text-muted-foreground">{t("mcp.marketplaceMcpAssetDetail.envHint")}</p>
        {workspaceId && (
          <div className="flex flex-wrap gap-x-4 gap-y-1.5 pt-1 text-xs">
            <Link className="text-console-action hover:underline" to={`/w/${encodeURIComponent(workspaceId)}/personal-environment`}>
              {t("mcp.binding.configurePersonalEnvironment")}
            </Link>
            <Link className="text-console-action hover:underline" to={`/w/${encodeURIComponent(workspaceId)}/agents/environments`}>
              {t("mcp.binding.configureWorkspaceEnvironment")}
            </Link>
          </div>
        )}
      </section>

      <section className="grid min-w-0 gap-2.5 rounded-xl border border-border bg-muted/20 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-semibold text-foreground">
            {effectiveMode === "openapi" ? t("mcp.marketplaceMcpAssetDetail.openApiDocumentPreview") : t("mcp.marketplaceMcpAssetDetail.liveDefinitionJson")}
          </span>
          {hasInlineDoc && (
            <Tabs value={effectiveMode} onValueChange={(value) => setPreviewMode(value as "json" | "openapi")}>
              <TabsList aria-label={t("mcp.marketplaceMcpAssetDetail.previewMode")}>
                <TabsTrigger value="json">{t("mcp.marketplaceMcpAssetDetail.liveDefinitionJson")}</TabsTrigger>
                <TabsTrigger value="openapi">{t("mcp.marketplaceMcpAssetDetail.openApiDocumentPreview")}</TabsTrigger>
              </TabsList>
            </Tabs>
          )}
        </div>
        <pre className="max-h-96 overflow-auto rounded-lg bg-muted/50 p-3 font-mono text-2xs leading-5 whitespace-pre-wrap break-words">
          {effectiveMode === "openapi" && openAPIDocument
            ? formatOpenAPIDocument(openAPIDocument)
            : JSON.stringify(previewContent, null, 2)}
        </pre>
      </section>
    </aside>
  );
}

/** 单页 7:5 MCP 服务连接与鉴权定义工作台：左栏编辑可见范围/用途/来源/鉴权，右栏实时展示环境变量入口与定义 JSON。 */
export function MCPDefinitionWorkbench({
  asset,
  workspaceId,
  onDiscard,
}: {
  asset: MarketplaceAsset;
  workspaceId: string;
  onDiscard?: () => void;
}) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const content = readMCPAssetContent(asset.draft?.content ?? asset.releases.find((item) => item.version === asset.latestVersion)?.content)!;
  const [serverName, server] = Object.entries(content.mcpServers)[0];
  const [source, setSource] = useState<MCPConnection>(server);
  const [reading, setReading] = useState(false);
  const [description, setDescription] = useState(content.description ?? "");
  const [scope, setScope] = useState<"workspace" | "public">(asset.scope === "public" ? "public" : "workspace");
  const [headers, setHeaders] = useState<MCPKeyValueRow[]>(() => readMCPParameterRows(server, "headers"));
  const [query, setQuery] = useState<MCPKeyValueRow[]>(() => readMCPParameterRows(server, "query"));
  const [environment, setEnvironment] = useState<MCPKeyValueRow[]>(() => readMCPParameterRows(server, "env"));
  const [error, setError] = useState<unknown>("");

  const resolvedSource = useMemo(() => previewSource(source, headers, environment, query), [source, headers, environment, query]);
  const previewContent = useMemo<MCPAssetContent>(() => ({
    ...(description.trim() ? { description: description.trim() } : {}),
    mcpServers: { [serverName]: submissionSource(resolvedSource) },
  }), [description, resolvedSource, serverName]);

  const save = useSettingsMutation({
    mutationFn: () => saveMarketplaceAssetDraft({
      assetId: asset.id,
      scope: asset.scope,
      targetScope: scope,
      workspaceId: asset.maintenanceWorkspaceId ?? asset.originWorkspaceId,
      expectedRevision: asset.revision,
      content: previewContent,
    }),
    meta: { feedback: { error: "inline", success: "mcp.binding.definitionSaved" } },
    onSuccess: (value) => {
      client.setQueryData(["marketplace-asset", asset.id], value);
      void client.invalidateQueries({ queryKey: ["marketplace-assets"] });
      void client.invalidateQueries({ queryKey: ["connector-mcp-catalog"] });
      void client.invalidateQueries({
        predicate: (item) =>
          (item.queryKey[0] === "mcp-oauth-status" && item.queryKey[2] === asset.id && item.queryKey[3] === "current") ||
          (item.queryKey[0] === "mcp-tool-catalog" && item.queryKey[4] === asset.id && item.queryKey[5] === "current"),
      });
      void client.invalidateQueries({ queryKey: ["marketplace-asset", asset.id] });
      void client.invalidateQueries({ predicate: (item) => item.queryKey[0] === "environment-config" && item.queryKey[1] !== "personal" });
      void client.invalidateQueries({ predicate: (item) => item.queryKey[0] === "fusion-agents" && ["capabilities", "environments"].includes(String(item.queryKey[2])) });
      onDiscard?.();
    },
  });

  const submit = () => {
    const oauth = source.auth?.oauth;
    const keptSecretClientChanged =
      server.auth?.oauth?.clientSecretConfigured &&
      source.auth?.type === "oauth" &&
      !oauth?.clientSecret &&
      oauth?.clientSecretAction !== "clear" &&
      oauth?.clientId !== server.auth.oauth.clientId;
    const issue = keptSecretClientChanged
      ? new LocalizedError("mcp.binding.oauthSecretClientChanged")
      : description.includes("{{")
        ? new LocalizedError("mcp.marketplaceMcpAssetDetail.theDescriptionMustNotContainTemplateVariables")
        : definitionIssue(source, headers, environment, "", query, serverName) || (source.documentUrl ? mcpEndpointIssue(source.documentUrl) : "");
    setError(issue);
    if (!issue) save.mutate();
  };

  const resetDraft = () => {
    setSource(server);
    setDescription(content.description ?? "");
    setScope(asset.scope === "public" ? "public" : "workspace");
    setHeaders(readMCPParameterRows(server, "headers"));
    setQuery(readMCPParameterRows(server, "query"));
    setEnvironment(readMCPParameterRows(server, "env"));
    setError("");
    onDiscard?.();
  };

  return (
    <div className="min-w-0 @container/workbench">
      <div className="grid min-w-0 gap-6 py-4 @2xl/workbench:grid-cols-[minmax(0,7fr)_minmax(18rem,5fr)]">
        <form className="grid min-w-0 content-start gap-5" onSubmit={(event) => { event.preventDefault(); submit(); }}>
          <p className="text-xs text-muted-foreground">{t("mcp.binding.definitionVersionHelp")}</p>
          <fieldset disabled={save.isPending || reading} className="grid min-w-0 gap-4">
            <label className="grid gap-2 text-xs">
              {t("resourceLifecycle.visibility")}
              <SelectControl
                ariaLabel={t("resourceLifecycle.visibility")}
                value={scope}
                placeholder={t("resourceLifecycle.visibility")}
                options={[
                  { value: "workspace", label: t("catalog.marketplacePage.workspace") },
                  { value: "public", label: t("catalog.marketplacePage.public") },
                ]}
                onChange={(value) => setScope(value as "workspace" | "public")}
              />
            </label>
            <label className="grid gap-2 text-xs">
              {t("mcp.marketplaceMcpAssetDetail.purpose")}
              <Textarea value={description} onChange={(event) => setDescription(event.target.value)} rows={3} />
            </label>
            <MCPSourceEditor
              sourceName={serverName}
              onPendingChange={setReading}
              value={source}
              disabled={save.isPending || reading}
              onChange={setSource}
              headerRows={headers}
              onHeadersChange={setHeaders}
              queryRows={query}
              onQueryChange={setQuery}
              environmentRows={environment}
              onEnvironmentChange={setEnvironment}
            />
          </fieldset>
          {(Boolean(error) || save.isError) && (
            <p role="alert" className="text-xs text-destructive">
              {formatError(error || save.error, "mcp.marketplaceMcpAssetDetail.savingFailedTheDraftIsPreservedCheckPermissionsOr")}
            </p>
          )}
          <footer className="flex justify-end gap-3 border-t border-border pt-4">
            <Button variant="ghost" type="button" disabled={save.isPending || reading} onClick={resetDraft}>
              {t("mcp.marketplaceMcpAssetDetail.discardChanges")}
            </Button>
            <SaveButton pending={save.isPending} disabled={reading}>{t("resourceLifecycle.save")}</SaveButton>
          </footer>
        </form>
        <WorkbenchPreviewPanel previewContent={previewContent} openAPIDocument={source.type === "openapi" ? source.document : undefined} workspaceId={workspaceId} />
      </div>
    </div>
  );
}
