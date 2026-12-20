import { LLMGatewayManagementSettings } from "./llm-gateway-management-settings";

/** Embedding 服务在知识库管理中维护；此页保持语言模型连接摘要与模型目录同屏。 */
export function MaaSGatewaySettingsPage({ userId, workspaceId }: { userId: string; workspaceId: string; embedded?: true }) {
  return <LLMGatewayManagementSettings key={`${userId}:${workspaceId}`} />;
}
