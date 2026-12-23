export interface TaskRequestState {
  taskRequest?: { workspaceId: string; text: string };
  taskFlow?: { workspaceId: string; flowId: string };
}

export function taskRequestState(workspaceId: string, text: string): TaskRequestState {
  return { taskRequest: { workspaceId, text } };
}

export function taskFlowSelectionState(workspaceId: string, flowId: string): TaskRequestState {
  return { taskFlow: { workspaceId, flowId } };
}

/** 任务正文只经导航状态传递，不能将其他工作区的历史入口作为当前草稿。 */
export function readTaskRequest(state: unknown, workspaceId: string): string {
  if (!state || typeof state !== "object" || !("taskRequest" in state)) return "";
  const request = state.taskRequest;
  if (!request || typeof request !== "object" || !("workspaceId" in request) || !("text" in request)) return "";
  return request.workspaceId === workspaceId && typeof request.text === "string" ? request.text.trim() : "";
}

/** 从导航状态读取预选的 Flow ID，限制为当前工作区来源。 */
export function readTaskFlowSelection(state: unknown, workspaceId: string): string {
  if (!state || typeof state !== "object" || !("taskFlow" in state)) return "";
  const selection = state.taskFlow;
  if (!selection || typeof selection !== "object" || !("workspaceId" in selection) || !("flowId" in selection)) return "";
  return selection.workspaceId === workspaceId && typeof selection.flowId === "string" ? selection.flowId.trim() : "";
}
