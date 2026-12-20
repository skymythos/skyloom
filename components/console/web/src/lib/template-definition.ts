/** 资源编辑使用最新保存内容；旧导入定义的发布标记不进入新的用户配置。 */
export function currentTemplateDefinition<T>(content: T): T {
  const value = structuredClone(content);
  if (!value || typeof value !== "object") return value;
  const resource = value as Record<string, unknown>;
  if (resource.metadata && typeof resource.metadata === "object") delete (resource.metadata as Record<string, unknown>).version;
  return value;
}
