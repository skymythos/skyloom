// 本地生产构建夹具：预览 status/register/iframe 使用真实 Control Plane；文件列表与读取仅在此处固定。
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRoot } from "react-dom/client";
import { ProjectIDEWorkspace } from "../src/components/project-ide-workspace";
import { SessionFileCommands } from "../src/lib/session-file-commands";
import type { SessionFilesAccess } from "../src/components/session-files-panel";
import "../src/styles.css";

const fileSource = "<!doctype html><html><body>Preview fixture</body></html>";
const htmlFile = {
  path: "index.html", name: "index.html", kind: "file" as const,
  size: fileSource.length, modifiedAt: "2026-10-19T00:00:00Z", mediaType: "text/html", text: true,
};
const filesAccess: SessionFilesAccess = {
  // 此目录数据只驱动文件面板；iframe 永远请求真实 /__fusion_preview/.../files/project/index.html。
  list: async (_workspaceId, _conversationId, scope) => ({ files: scope === "project" ? [htmlFile] : [] }),
  read: async (_workspaceId, _conversationId, scope, path) => {
    if (scope !== "project" || path !== "index.html") throw new Error("fixture file not found");
    return { file: htmlFile, contentBase64: btoa(fileSource), nextOffset: fileSource.length, eof: true, revision: "fixture-v1" };
  },
  commands: new SessionFileCommands("w1", "c1"),
};
const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
createRoot(document.getElementById("root")!).render(
  <QueryClientProvider client={client}>
    <main className="flex h-screen min-h-0 flex-col p-4">
      <ProjectIDEWorkspace workspaceId="w1" conversationId="c1" projectId="fixture-project" initialScope="project" active readOnly filesAccess={filesAccess} />
    </main>
  </QueryClientProvider>,
);
