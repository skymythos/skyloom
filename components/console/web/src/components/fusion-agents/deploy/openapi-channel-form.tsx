import { Code2 } from "lucide-react";
import { useState } from "react";
import type { AutopilotChannelConfig, AutopilotManagedAgent } from "../../../api/generated/models";
import { ResourceOpenApiKeysSummary } from "../../product/resource-openapi-keys-summary";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { Switch } from "../../ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../ui/tabs";
import { useI18n } from "../../use-i18n";
import { EndpointCopyRow } from "./endpoint-copy-row";
import { compatOrigin } from "./im-platform-helpers";

export function OpenApiChannelForm({ workspaceId, draft, onPatchChannels, nested = false }: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  onPatchChannels: (patch: Partial<AutopilotChannelConfig>) => void;
  nested?: boolean;
}) {
  const { t } = useI18n();
  const [codeDialogOpen, setCodeDialogOpen] = useState(false);
  const origin = compatOrigin();
  const openAiUrl = `${origin}/api/autopilot/compat/openai/v1/agents/sessions`;
  const claudeUrl = `${origin}/api/autopilot/compat/anthropic/v1/sessions`;
  const agentIdRef = draft.id || "<agent_id>";
  const openAiSnippet = [
    `# ${t("autopilot.editor.codeStep1")}`,
    `curl -X POST "${openAiUrl}" \\`,
    `  -H "Authorization: Bearer $OPENAPI_KEY" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d '{"agent_id":"${agentIdRef}","input":"Hello"}'`,
    "",
    `# ${t("autopilot.editor.codeStep2")}`,
    `curl -X POST "${origin}/api/autopilot/compat/openai/v1/agents/sessions/<session_id>" \\`,
    `  -H "Authorization: Bearer $OPENAPI_KEY" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d '{"input":"Continue troubleshooting","stream":true}'`,
  ].join("\n");
  const claudeSnippet = [
    `# ${t("autopilot.editor.codeStep1")}`,
    `curl -X POST "${claudeUrl}" \\`,
    `  -H "x-api-key: $OPENAPI_KEY" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d '{"agent":"${agentIdRef}"}'`,
    "",
    `# ${t("autopilot.editor.codeStep2")}`,
    `curl -X POST "${origin}/api/autopilot/compat/anthropic/v1/sessions/<session_id>/events" \\`,
    `  -H "x-api-key: $OPENAPI_KEY" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d '{"events":[{"type":"user.message","content":[{"type":"text","text":"Check staging alerts"}]}]}'`,
  ].join("\n");

  return (
    <div className="grid content-start gap-4">
      <div className="flex items-center justify-between gap-4">
        <div className="grid gap-0.5">
          <span className="text-sm font-medium text-foreground">{t("autopilot.editor.openApiEnabled")}</span>
          <span className="text-xs text-muted-foreground">{t("autopilot.editor.openApiDesc")}</span>
        </div>
        <Switch checked={Boolean(draft.channels.openApiEnabled)} aria-label={t("autopilot.editor.openApiEnabled")}
          onCheckedChange={(v) => onPatchChannels({ openApiEnabled: v })} />
      </div>
      <div className="grid gap-1 rounded-md border border-border bg-background px-3 py-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-medium text-muted-foreground">{t("autopilot.editor.agentIdLabel")}</span>
          <code className="font-mono text-xs text-foreground">{draft.id || t("autopilot.editor.agentIdPending")}</code>
        </div>
        <p className="text-xs text-muted-foreground">{t("autopilot.editor.agentIdImmutable")}</p>
      </div>
      <div className="grid gap-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-medium text-foreground">{t("autopilot.editor.endpointUrls")}</span>
          <Button type="button" variant="outline" size="sm" onClick={() => setCodeDialogOpen(true)}>
            <Code2 className="size-3.5" aria-hidden="true" />{t("autopilot.editor.viewCodeExamples")}
          </Button>
        </div>
        <EndpointCopyRow label={t("autopilot.editor.openAiCompatTitle")} url={openAiUrl} />
        <EndpointCopyRow label={t("autopilot.editor.claudeCompatTitle")} url={claudeUrl} />
      </div>
      {draft.id ? (
        <ResourceOpenApiKeysSummary workspaceId={workspaceId} resourceId={draft.id} resourceType="managed_agent"
          primaryScope="autopilot:sessions:invoke" scopes={["autopilot:sessions:invoke", "autopilot:sessions:read"]} />
      ) : <p className="text-xs text-muted-foreground">{t("autopilot.editor.saveFirstForKeys")}</p>}
      <Dialog open={codeDialogOpen} title={t("autopilot.editor.codeDialogTitle")} onClose={() => setCodeDialogOpen(false)}
        layer={nested ? "nested" : "default"} className="w-[min(48rem,92vw)]">
        <p className="mb-3 text-xs text-muted-foreground">{t("autopilot.editor.codeDialogDesc")}</p>
        <Tabs defaultValue="openai">
          <TabsList variant="underline">
            <TabsTrigger value="openai" variant="underline">{t("autopilot.editor.openAiCompatTitle")}</TabsTrigger>
            <TabsTrigger value="claude" variant="underline">{t("autopilot.editor.claudeCompatTitle")}</TabsTrigger>
          </TabsList>
          <TabsContent value="openai" className="pt-3">
            <pre className="overflow-x-auto rounded-lg border border-border bg-muted/40 p-3 font-mono text-xs text-foreground">{openAiSnippet}</pre>
          </TabsContent>
          <TabsContent value="claude" className="grid gap-3 pt-3">
            <p className="text-xs text-muted-foreground">{t("autopilot.editor.claudeEnvNote")}</p>
            <pre className="overflow-x-auto rounded-lg border border-border bg-muted/40 p-3 font-mono text-xs text-foreground">{claudeSnippet}</pre>
          </TabsContent>
        </Tabs>
      </Dialog>
    </div>
  );
}
