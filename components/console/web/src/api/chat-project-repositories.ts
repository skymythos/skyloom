import { chatProjectRepositoriesList, chatProjectRepositoryCloneList, chatProjectRepositoryCloneStart } from "./generated/chat/chat";
import type { ChatProjectRepositoryCloneStartRequest } from "./generated/models";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import { runWithCloudSandboxWake } from "../lib/seamless-sandbox-send";

// 批量提交固定打开弹窗时的执行环境，避免导航变化把后续请求发送到另一台机器。
const executionOptions = (environmentKey?: string) => environmentKey === undefined ? undefined : {
  headers: { "X-Fusion-Machine-ID": environmentKey.startsWith("machine:") ? environmentKey.slice("machine:".length) : "" },
};

const resolvedEnvironment = (environmentKey?: string): ExecutionEnvironment | undefined => {
  if (environmentKey === undefined) return undefined;
  return environmentKey.startsWith("machine:")
    ? { kind: "machine", machineId: environmentKey.slice("machine:".length) }
    : { kind: "cloud" };
};

export async function listProjectRepositories(workspaceId: string, projectId: string, environmentKey?: string) {
  return (await chatProjectRepositoriesList({ workspaceId, projectId }, executionOptions(environmentKey))).data;
}
export async function listProjectRepositoryClones(workspaceId: string, projectId: string, environmentKey?: string) {
  return (await chatProjectRepositoryCloneList({ workspaceId, projectId }, executionOptions(environmentKey))).data;
}
export async function startProjectRepositoryClone(input: ChatProjectRepositoryCloneStartRequest, environmentKey?: string) {
  return runWithCloudSandboxWake(
    async () => (await chatProjectRepositoryCloneStart(input, executionOptions(environmentKey))).data,
    { environment: resolvedEnvironment(environmentKey), workspaceId: input.workspaceId },
  );
}
