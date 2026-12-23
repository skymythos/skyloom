import { ApiClientError } from "../api/errors";
import {
  browserPreviewControl, browserPreviewStatus,
} from "../api/generated/browser-preview/browser-preview";
import type { BrowserPreviewCommand } from "../api/generated/models";
import type { BrowserPreviewStatus } from "../api/generated/models";
import { LocalizedError } from "./i18n-errors";
import type { ConversationFileScope } from "./types";

export type { BrowserPreviewCommand, BrowserPreviewStatus };
export type BrowserPreviewEnvironment = { id: string; ownerId: string; generation: number };
export type BrowserPreviewFile = { environmentScope: string; workspaceId: string; conversationId: string; scope: ConversationFileScope; path: string; nonce: number };
export interface BrowserPreviewAPI {
  status(environmentId: string, signal?: AbortSignal): Promise<BrowserPreviewStatus>;
  control(environmentId: string, command: BrowserPreviewCommand, signal?: AbortSignal): Promise<BrowserPreviewStatus>;
}

const states = new Set(["stopped", "downloading", "starting", "running", "stopping", "failed"]);
export const browserPreviewScope = (environment: BrowserPreviewEnvironment) => JSON.stringify([environment.ownerId, environment.id, environment.generation]);
function checkedStatus(value: BrowserPreviewStatus): BrowserPreviewStatus {
  if (!value || !states.has(value.state) || !Number.isSafeInteger(value.revision) || value.revision < 1 || !Number.isSafeInteger(value.generation) || value.generation < 1 ||
      typeof value.installed !== "boolean" || !Number.isFinite(Date.parse(value.updatedAt)) ||
      !Number.isFinite(value.downloadedBytes) || value.downloadedBytes < 0 ||
      !Number.isFinite(value.totalBytes) || value.totalBytes < 0 ||
      (value.state === "running" && !value.sessionId) ||
      (value.agentSupported !== undefined && typeof value.agentSupported !== "boolean") ||
      (value.resizeSupported !== undefined && typeof value.resizeSupported !== "boolean") ||
      (value.agentControl !== undefined && typeof value.agentControl !== "boolean") ||
      (value.agentViewOnly !== undefined && typeof value.agentViewOnly !== "boolean") ||
      (value.agentWorkspaceId !== undefined && typeof value.agentWorkspaceId !== "string") ||
      (value.agentConversationId !== undefined && typeof value.agentConversationId !== "string")) throw new LocalizedError("browserPreview.invalidResponse");
  return value;
}

function previewError(error: unknown): never {
  if (!(error instanceof ApiClientError)) throw error;
  if ([401, 403].includes(error.status)) throw new LocalizedError("browserPreview.forbidden");
  if (error.status === 409) throw new LocalizedError("browserPreview.changed");
  if (error.code.includes("unsupported") || error.code === "runtime_upgrade_required") throw new LocalizedError("browserPreview.unsupported");
  throw new LocalizedError("browserPreview.unavailable");
}

function browserAPI(requestStatus: typeof browserPreviewStatus, requestControl: typeof browserPreviewControl): BrowserPreviewAPI {
  return {
    async status(environmentId, signal) {
      try { return checkedStatus((await requestStatus(encodeURIComponent(environmentId), { signal })).data); }
      catch (error) { return previewError(error); }
    },
    async control(environmentId, command, signal) {
      try { return checkedStatus((await requestControl(encodeURIComponent(environmentId), command, { signal })).data); }
      catch (error) { return previewError(error); }
    },
  };
}

export const browserPreviewAPI = browserAPI(browserPreviewStatus, browserPreviewControl);

/** 只显示当前环境代次及会话的固定 noVNC 客户端，拒绝外站和任意同源路径。 */
export function browserPreviewViewURL(status: BrowserPreviewStatus, environment: BrowserPreviewEnvironment, origin: string): string | undefined {
  if (status.state !== "running" || status.generation !== environment.generation || !status.sessionId || !status.viewUrl) return undefined;
  try {
    const url = new URL(status.viewUrl, origin);
    const prefix = `/api/v1/browser-preview/${encodeURIComponent(environment.id)}/view/${environment.generation}/${encodeURIComponent(status.sessionId)}/`;
    const socket = url.searchParams.get("path")?.replace(/^\//, "");
    if (url.origin !== origin || url.username || url.password || url.hash || url.pathname !== `${prefix}vnc.html` || socket !== `${prefix}websockify`.replace(/^\//, "")) return undefined;
    return url.pathname + url.search;
  } catch { return undefined; }
}
