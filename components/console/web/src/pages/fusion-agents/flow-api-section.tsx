import { CodeBlock } from "../../components/fusion-agents/primitives";
import { OpenApiEndpointCatalog, type OpenApiEndpointSpec } from "../../components/product/openapi-endpoint-catalog";
import { PageFormField, PageFormGrid, PageSection } from "../../components/product/page";
import { ResourceOpenApiKeysSummary } from "../../components/product/resource-openapi-keys-summary";
import { useI18n } from "../../components/use-i18n";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { apiRunCommand, flowInputs } from "../../lib/fusion-agents/flow-rules";

function automationEndpoints(flow: FlowDefinition, t: ReturnType<typeof useI18n>["t"]): OpenApiEndpointSpec[] {
  const ws = encodeURIComponent(flow.workspaceId);
  const body = JSON.stringify({ workspaceId: flow.workspaceId, definitionId: flow.id, inputs: {} });
  return [
    {
      method: "POST",
      path: "/api/v1/agent-flows/run-create",
      scope: "automation:runs:create",
      title: t("openApiKeys.endpoint.runCreateTitle"),
      description: t("openApiKeys.endpoint.runCreateDesc"),
      curlExample: [
        `curl -X POST "$SKYMYTHOS_URL/api/v1/agent-flows/run-create" \\`,
        `  -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  -H "Idempotency-Key: $(uuidgen)" \\`,
        `  -H "Content-Type: application/json" \\`,
        `  -d '${body}'`,
      ].join("\n"),
    },
    {
      method: "GET",
      path: "/api/v1/agent-flows/run-receipt",
      scope: "automation:runs:create",
      title: t("openApiKeys.endpoint.runReceiptTitle"),
      description: t("openApiKeys.endpoint.runReceiptDesc"),
      curlExample: [
        `curl -G "$SKYMYTHOS_URL/api/v1/agent-flows/run-receipt" \\`,
        `  -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  --data-urlencode "workspaceId=${flow.workspaceId}" \\`,
        `  --data-urlencode "requestId=<REQUEST_ID>"`,
      ].join("\n"),
    },
    {
      method: "GET",
      path: "/api/v1/cowork/run-get",
      scope: "automation:runs:read",
      title: t("openApiKeys.endpoint.runGetTitle"),
      description: t("openApiKeys.endpoint.runGetDesc"),
      curlExample: [
        `curl -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  "$SKYMYTHOS_URL/api/v1/cowork/run-get?workspaceId=${ws}&runId=<RUN_ID>"`,
      ].join("\n"),
    },
    {
      method: "GET",
      path: "/api/v1/cowork/run-list",
      scope: "automation:runs:read",
      title: t("openApiKeys.endpoint.runListTitle"),
      description: t("openApiKeys.endpoint.runListDesc"),
      curlExample: [
        `curl -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  "$SKYMYTHOS_URL/api/v1/cowork/run-list?workspaceId=${ws}&definitionId=${encodeURIComponent(flow.id)}&page=1&size=20"`,
      ].join("\n"),
    },
  ];
}

/**
 * API 调用：展示可对接的 Automation OpenAPI 接口目录、触发示例与已授权密钥汇总。
 */
export function ApiSection({ flow, embedded = false }: { flow: FlowDefinition; embedded?: boolean }) {
  const { t } = useI18n();
  const inputs = Object.fromEntries(flowInputs(flow).map((f) => [f.name, ""]));
  const endpoints = automationEndpoints(flow, t);
  const content = (
    <div className="space-y-6">
      <PageFormGrid>
        {embedded && <p className="max-w-prose text-xs text-muted-foreground">{t("agents.flows.apiIntro")}</p>}
        <PageFormField label={t("agents.flows.example")} hint={flow.publishedRevision === null ? t("template.lifecycle.apiHint") : undefined}>
          <CodeBlock label={t("agents.flows.apiExample")} code={apiRunCommand(flow, inputs)} />
        </PageFormField>
      </PageFormGrid>
      <OpenApiEndpointCatalog endpoints={endpoints} />
      <ResourceOpenApiKeysSummary
        workspaceId={flow.workspaceId}
        resourceId={flow.id}
        resourceType="automation_flow"
        primaryScope="automation:runs:create"
        scopes={["automation:runs:create", "automation:runs:read"]}
      />
    </div>
  );
  return embedded ? content : <PageSection title={t("agents.flows.apiTitle")} description={t("agents.flows.apiIntro")}>{content}</PageSection>;
}
