import type { ProjectIDEContext, ProjectIDEPreview } from "./project-ide-api";
import type { ConversationFileScope } from "./types";

const fileScopes = new Set<ConversationFileScope>(["project", "repositories", "inputs", "artifacts"]);

function sessionPreviewPrefix({ workspaceId, conversationId }: ProjectIDEContext): string {
  return `/__fusion_preview/workspaces/${encodeURIComponent(workspaceId)}/conversations/${encodeURIComponent(conversationId)}`;
}

/** 文件路径必须是目录相对路径；逐段编码，避免浏览器把 .. 或绝对路径归一化后越界。 */
export function previewFilePath(context: ProjectIDEContext, scope: ConversationFileScope, path: string): string | undefined {
  if (!fileScopes.has(scope) || !path || path.startsWith("/") || /^[A-Za-z]:/.test(path) || path.includes("\\")) return;
  const segments = path.split("/");
  if (segments.some((segment) => {
    if (!segment || segment === "." || segment === ".." || segment.includes("\0")) return true;
    let decoded = segment;
    for (let i = 0; i < 3; i++) {
      try {
        const next = decodeURIComponent(decoded);
        if (next === "." || next === ".." || next.includes("/") || next.includes("\\") || next.includes("\0")) return true;
        if (next === decoded) break;
        decoded = next;
      } catch {
        break;
      }
    }
    return false;
  })) return;
  return `${sessionPreviewPrefix(context)}/files/${scope}/${segments.map(encodeURIComponent).join("/")}`;
}

/** 只嵌入当前会话、当前端口的同源入口，拒绝票据重定向到其他来源或路径。 */
export function validatedPortPreviewURL(preview: ProjectIDEPreview, context: ProjectIDEContext, origin: string): string | undefined {
  if (!Number.isInteger(preview.port) || preview.port < 1024 || preview.port > 65535) return;
  try {
    const url = new URL(preview.url, origin);
    const expected = `${sessionPreviewPrefix(context)}/ports/${preview.port}/`;
    if (url.origin !== origin || url.pathname !== expected || url.search || url.hash || url.username || url.password) return;
    if (preview.basePath && preview.basePath !== expected) return;
    return url.href;
  } catch {
    return;
  }
}
