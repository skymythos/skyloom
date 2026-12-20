import { Link } from "react-router-dom";
import { PageField, PageSection } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { mcpAssetEnvironmentVariables, mcpAssetVariables, type MCPAssetContent, type MCPConnection } from "../lib/mcp-assets-api";

/** 接入信息只读发布定义；个人参数只显示所需键名，不读取已保存值。 */
export function MCPAccessGuide({ content, source, workspaceId }: { content: MCPAssetContent; source?: MCPConnection; workspaceId?: string }) {
  const { t } = useI18n();
  const local = source?.type === "local_mcp";
  const transport = local ? "stdio" : source?.type === "openapi" ? "HTTP" : source?.transport === "sse" ? "SSE" : source?.transport === "streamable-http" ? "Streamable HTTP" : t("mcp.gateway.transportAuto");
  const fields = [
    [t("mcp.marketplaceMcpAssetDetail.transport"), transport],
    [t(local ? "mcp.onboarding.command" : "mcp.marketplaceMcpAssetDetail.serviceUrl"), local ? source?.command : source?.url],
    ...(local ? [[t("mcp.onboarding.arguments"), source?.args?.join("\n")]] : []),
    [t("mcp.binding.requiredEnvironmentVariables"), mcpAssetEnvironmentVariables(content).join("、") || t("mcp.marketplaceMcpAssetDetail.noAdditionalParametersRequired")],
    [t("mcp.marketplaceMcpAssetDetail.requiredPersonalParameters"), mcpAssetVariables(content).join("、") || t("mcp.marketplaceMcpAssetDetail.noAdditionalParametersRequired")],
    ...Object.entries(local ? source?.env ?? {} : { ...source?.headers, ...source?.query }),
    ...Object.entries(local ? source?.parameterBindings?.env ?? {} : { ...source?.parameterBindings?.headers, ...source?.parameterBindings?.query }).map(([key, binding]) => [key, binding.kind === "literal" ? binding.value : `env.${binding.key}`]),
  ];
  return <PageSection title={t("mcp.marketplaceMcpAssetDetail.connectionAndAuthenticationRequirements")}><div className="max-w-4xl">{fields.map(([name, value]) => <PageField key={name} label={name}><p className="break-all whitespace-pre-wrap font-mono text-xs">{value || "—"}</p></PageField>)}<p className="mt-4 text-xs leading-6 text-muted-foreground">{t("mcp.binding.environmentScopeHelp")}</p>{workspaceId && <div className="mt-2 flex flex-wrap gap-x-4 gap-y-2 text-xs"><Link className="underline" to={`/w/${workspaceId}/personal-environment`}>{t("mcp.binding.configurePersonalEnvironment")}</Link><Link className="underline" to={`/w/${workspaceId}/agents/environments`}>{t("mcp.binding.configureWorkspaceEnvironment")}</Link></div>}<p className="mt-4 text-xs leading-6 text-muted-foreground">{t("mcp.binding.definitionVersionHelp")}</p></div></PageSection>;
}
