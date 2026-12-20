import { chatConversationPreparationGet } from "./generated/chat/chat";
import type { ChatConversationPreparation } from "./generated/models";

export type { ChatConversationPreparation } from "./generated/models";
export type { ChatConversationPreparationResource } from "./generated/models";

/** 固定会话与执行环境读取权威准备状态；读取失败由调用方保持关闭，不能复用旧环境的 ready。 */
export async function getChatConversationPreparation(
  workspaceId: string,
  conversationId: string,
  environmentKey: string,
  signal?: AbortSignal,
): Promise<ChatConversationPreparation> {
  const machineId = environmentKey.startsWith("machine:") ? environmentKey.slice("machine:".length) : "";
  const response = await chatConversationPreparationGet({ workspaceId, conversationId }, {
    signal,
    headers: { "X-Fusion-Machine-ID": machineId },
  });
  const data: unknown = response.data;
  if (!data || typeof data !== "object" || !("state" in data) || !("resources" in data)
    || !["preparing", "ready", "failed"].includes(String(data.state)) || !Array.isArray(data.resources)) {
    throw new Error("Invalid conversation preparation response");
  }
  const result = data as ChatConversationPreparation;
  const kinds = new Set(["environment", "workspace", "repository"]);
  const states = new Set(["pending", "running", "ready", "failed"]);
  const ids = new Set<string>();
  for (const resource of result.resources) {
    if (!resource || typeof resource !== "object" || typeof resource.id !== "string" || !resource.id
      || typeof resource.name !== "string" || !resource.name || !kinds.has(resource.kind)
      || !states.has(resource.state) || ids.has(resource.id)) throw new Error("Invalid conversation preparation resource");
    if (resource.progress !== undefined && !validProgress(resource.progress)) throw new Error("Invalid conversation preparation progress");
    ids.add(resource.id);
  }
  if (result.resources.filter(resource => resource.kind === "environment").length !== 1
    || result.resources.filter(resource => resource.kind === "workspace").length !== 1
    || result.state === "ready" && result.resources.some(resource => resource.state !== "ready")
    || result.state === "failed" && result.resources.every(resource => resource.state !== "failed")
    || result.state === "preparing" && result.resources.every(resource => resource.state !== "pending" && resource.state !== "running")) {
    throw new Error("Inconsistent conversation preparation response");
  }
  return result;
}

function validPercent(value: unknown): boolean {
  return value === undefined || typeof value === "number" && Number.isFinite(value) && value >= 0 && value <= 100;
}

function validLineText(value: unknown): boolean {
  if (typeof value !== "string" || value.length === 0 || value.length > 256 || !value.trim()) return false;
  for (let index = 0; index < value.length; index++) {
    const code = value.charCodeAt(index);
    if (code < 0x20 || code === 0x7f) return false;
  }
  return true;
}

function validProgressLine(value: unknown): boolean {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const line = value as Record<string, unknown>;
  const validStage = typeof line.stage === "string" && Boolean(line.stage.trim());
  const validUpdatedAt = typeof line.updatedAt === "string" && !Number.isNaN(Date.parse(line.updatedAt));
  const validDone = line.done === undefined || typeof line.done === "boolean";
  return validStage && validLineText(line.text) && validUpdatedAt && validPercent(line.percent) && validDone;
}

function validProgress(value: unknown): boolean {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const progress = value as Record<string, unknown>;
  const validFields = ["id", "path", "stage"].every(key => {
    const field = progress[key];
    return typeof field === "string" && Boolean(field.trim());
  });
  const validLines = progress.lines === undefined || Array.isArray(progress.lines) && progress.lines.length <= 16 && progress.lines.every(validProgressLine);
  return validFields && validPercent(progress.percent) && validLines;
}
