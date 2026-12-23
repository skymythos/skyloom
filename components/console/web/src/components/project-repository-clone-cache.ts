import type { QueryClient } from "@tanstack/react-query";
import type { listProjectRepositoryClones } from "../api/chat-project-repositories";
import type { RepositoryCloneJob } from "../lib/http-api";

/** 请求受理即呈现服务端回执，避免旧列表在草稿移除后留下空白或覆盖新任务。 */
export async function acceptProjectRepositoryClone(client: QueryClient, workspaceId: string, environmentKey: string, projectId: string, job: RepositoryCloneJob, isCurrent: () => boolean = () => true) {
  if (!isCurrent()) return false;
  const queryKey = ["project-repository-clones", workspaceId, environmentKey, projectId];
  await client.cancelQueries({ queryKey });
  if (!isCurrent()) return false;
  client.setQueryData<Awaited<ReturnType<typeof listProjectRepositoryClones>>>(queryKey, current => ({
    ...current,
    jobs: [...(current?.jobs ?? []).filter(previous => previous.id !== job.id), job],
  }));
  // 项目仓库由多个会话共享，受理克隆后立即失效同一环境中相关会话的准备状态和项目仓库列表。
  void client.invalidateQueries({ queryKey: ["project-repositories", workspaceId, environmentKey, projectId] });
  void client.invalidateQueries({
    predicate: query =>
      query.queryKey[0] === "chat-conversation-preparation" &&
      query.queryKey[2] === workspaceId &&
      query.queryKey[3] === environmentKey,
  });
  return true;
}
