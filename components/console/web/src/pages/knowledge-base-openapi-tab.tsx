import { AlertCircle } from "lucide-react";
import { OpenApiEndpointCatalog, type OpenApiEndpointSpec } from "../components/product/openapi-endpoint-catalog";
import { ResourceOpenApiKeysSummary } from "../components/product/resource-openapi-keys-summary";
import { useI18n } from "../components/use-i18n";

function knowledgeEndpoints(workspaceId: string, knowledgeBaseId: string, t: ReturnType<typeof useI18n>["t"]): OpenApiEndpointSpec[] {
  const ws = encodeURIComponent(workspaceId);
  const kb = encodeURIComponent(knowledgeBaseId);
  const searchBody = JSON.stringify({ knowledgeBaseId, query: "deployment architecture", page: 1, size: 20 });
  return [
    {
      method: "POST",
      path: "/api/v1/knowledge-base/search",
      scope: "knowledge:bases:search",
      title: t("openApiKeys.endpoint.kbSearchTitle"),
      description: t("openApiKeys.endpoint.kbSearchDesc"),
      curlExample: [
        `curl -X POST "$SKYMYTHOS_URL/api/v1/knowledge-base/search" \\`,
        `  -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  -H "Content-Type: application/json" \\`,
        `  -d '${searchBody}'`,
      ].join("\n"),
    },
    {
      method: "GET",
      path: "/api/v1/knowledge-base/list-workspace",
      scope: "knowledge:bases:search",
      title: t("openApiKeys.endpoint.kbListTitle"),
      description: t("openApiKeys.endpoint.kbListDesc"),
      curlExample: [
        `curl -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  "$SKYMYTHOS_URL/api/v1/knowledge-base/list-workspace?workspaceId=${ws}&page=1&size=20"`,
      ].join("\n"),
    },
    {
      method: "GET",
      path: "/api/v1/knowledge-document/list",
      scope: "knowledge:documents:read",
      title: t("openApiKeys.endpoint.docListTitle"),
      description: t("openApiKeys.endpoint.docListDesc"),
      curlExample: [
        `curl -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  "$SKYMYTHOS_URL/api/v1/knowledge-document/list?knowledgeBaseId=${kb}&page=1&size=20"`,
      ].join("\n"),
    },
    {
      method: "GET",
      path: "/api/v1/knowledge-document/get",
      scope: "knowledge:documents:read",
      title: t("openApiKeys.endpoint.docGetTitle"),
      description: t("openApiKeys.endpoint.docGetDesc"),
      curlExample: [
        `curl -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  "$SKYMYTHOS_URL/api/v1/knowledge-document/get?knowledgeBaseId=${kb}&documentId=<DOCUMENT_ID>"`,
      ].join("\n"),
    },
    {
      method: "GET",
      path: "/api/v1/knowledge-document/content",
      scope: "knowledge:documents:read",
      title: t("openApiKeys.endpoint.docContentTitle"),
      description: t("openApiKeys.endpoint.docContentDesc"),
      curlExample: [
        `curl -H "Authorization: Bearer $SKYMYTHOS_OPENAPI_KEY" \\`,
        `  "$SKYMYTHOS_URL/api/v1/knowledge-document/content?knowledgeBaseId=${kb}&documentId=<DOCUMENT_ID>"`,
      ].join("\n"),
    },
  ];
}

export function KnowledgeBaseOpenApiTab({
  workspaceId,
  knowledgeBaseId,
}: {
  workspaceId: string;
  knowledgeBaseId: string;
}) {
  const { t } = useI18n();
  const endpoints = knowledgeEndpoints(workspaceId, knowledgeBaseId, t);

  return (
    <div className="space-y-6">
      <div role="status" className="flex gap-2.5 rounded-lg border border-info/40 bg-info-soft p-3.5 text-xs leading-5 text-foreground">
        <AlertCircle className="mt-0.5 size-4 shrink-0 text-info" aria-hidden="true" />
        <div className="space-y-0.5">
          <p className="font-semibold">{t("openApiKeys.knowledge.publishedOnlyTitle")}</p>
          <p className="text-muted-foreground">{t("openApiKeys.knowledge.publishedOnlyDesc")}</p>
        </div>
      </div>

      <OpenApiEndpointCatalog endpoints={endpoints} />

      <ResourceOpenApiKeysSummary
        workspaceId={workspaceId}
        resourceId={knowledgeBaseId}
        resourceType="knowledge_base"
        primaryScope="knowledge:bases:search"
        scopes={["knowledge:bases:search", "knowledge:documents:read"]}
      />
    </div>
  );
}
