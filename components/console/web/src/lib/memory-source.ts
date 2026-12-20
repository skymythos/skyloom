/** 来源 URI 是业务引用，只为支持的协议生成站内链接。 */
export function memorySourceHref(workspaceId: string, uri?: string) {
  if (!workspaceId || !uri) return undefined;
  const base = `/w/${encodeURIComponent(workspaceId)}`;
  const conversation = /^conversation:([^/]+)\/turn:([^/]+)$/.exec(uri);
  if (conversation) return `${base}/chat?conversation=${encodeURIComponent(conversation[1])}&turn=${encodeURIComponent(conversation[2])}`;
  const task = /^task:([^/]+)(?:\/.*)?$/.exec(uri);
  if (task) return `${base}/tasks/${encodeURIComponent(task[1])}`;
  return undefined;
}
