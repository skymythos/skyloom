import { LocalizedError } from "./i18n-errors";
export type ProjectIDEContext = {
  workspaceId: string;
  conversationId: string;
};

type ProjectIDEStatus = {
  running: boolean;
  rootPath?: string;
  generation: number;
  previewAvailable: boolean;
  previewUnavailableReason?: string;
};

type ProjectIDEPreviewPathMode = "preserve-base" | "strip-base";

export type ProjectIDEClient = {
  clientId: string;
  rootPath: string;
  generation: number;
  launchPath: string;
};

type ProjectIDEEvent = {
  id: number;
  type: "selection";
  scope?: "project" | "repositories";
  path: string;
  startLine: number;
  endLine: number;
  content: string;
  unsaved: boolean;
};

type ProjectIDEEvents = {
  events: ProjectIDEEvent[];
  dirty: boolean;
  connected: boolean;
};

export type ProjectIDEPreview = {
  id: string;
  port: number;
  url: string;
  expiresAt: string;
  basePath?: string;
  pathMode?: ProjectIDEPreviewPathMode;
};

export class ProjectIDERequestError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code?: string,
  ) {
    super(message);
    this.name = "ProjectIDERequestError";
  }
}

type ProjectIDECommand = {
  clientId: string;
  type: "openFile" | "captureSelection";
  scope?: "project" | "repositories";
  path?: string;
  line?: number;
  endLine?: number;
};

export interface ProjectIDEAPI {
  status(context: ProjectIDEContext): Promise<ProjectIDEStatus>;
  open(context: ProjectIDEContext): Promise<ProjectIDEClient>;
  command(
    context: ProjectIDEContext,
    command: ProjectIDECommand,
  ): Promise<void>;
  events(
    context: ProjectIDEContext,
    clientId: string,
    after: number,
  ): Promise<ProjectIDEEvents>;
  listPreviews(context: ProjectIDEContext): Promise<ProjectIDEPreview[]>;
  registerPreview(
    context: ProjectIDEContext,
    port: number,
    pathMode?: ProjectIDEPreviewPathMode,
  ): Promise<ProjectIDEPreview>;
  revokePreview(context: ProjectIDEContext, previewId: string): Promise<void>;
}

function basePath({ workspaceId, conversationId }: ProjectIDEContext) {
  return `/api/v1/chat/project-ide/workspaces/${encodeURIComponent(workspaceId)}/conversations/${encodeURIComponent(conversationId)}`;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, {
    ...init,
    credentials: "same-origin",
    headers: {
      Accept: "application/json",
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...init?.headers,
    },
  });
  const payload = (await response.json().catch(() => undefined)) as
    T | { code?: string; info?: string; data?: T } | undefined;
  if (!response.ok) {
    const message =
      payload && typeof payload === "object" && "info" in payload
        ? payload.info
        : "Project IDE request failed";
    const code = payload && typeof payload === "object" && "code" in payload
      ? payload.code : undefined;
    throw new ProjectIDERequestError(
      typeof message === "string" ? message : "Project IDE request failed",
      response.status,
      typeof code === "string" ? code : undefined,
    );
  }
  if (payload === undefined) throw new LocalizedError("catalog.projectIdeApi.projectIdeReturnedAnEmptyResponse");
  return payload && typeof payload === "object" && "data" in payload
    ? (payload.data as T)
    : (payload as T);
}

/**
 * 项目编辑器的窄适配层。status 只读取当前授权和运行状态，绝不启动编辑服务；
 * open 是唯一创建编辑会话的操作。输入 workspace/conversation 决定服务端授权边界，
 * 输出为当前会话 client 或可展示状态，所有副作用由服务端审计。
 */
export const projectIDEApi: ProjectIDEAPI = {
  status: (context) => request(`${basePath(context)}/status`),
  open: async (context) => {
    return request(`${basePath(context)}/open`, { method: "POST", body: "{}" });
  },
  command: async (context, command) => {
    await request(`${basePath(context)}/commands`, {
      method: "POST",
      body: JSON.stringify(command),
    });
  },
  events: (context, clientId, after) =>
    request(
      `${basePath(context)}/events?${new URLSearchParams({ clientId, after: String(after) })}`,
    ),
  listPreviews: async (context) =>
    (
      await request<{ previews: ProjectIDEPreview[] }>(
        `${basePath(context)}/previews`,
      )
    ).previews,
  registerPreview: (context, port, pathMode) =>
    request(`${basePath(context)}/previews`, {
      method: "POST",
      body: JSON.stringify({ port, pathMode }),
    }),
  revokePreview: async (context, previewId) => {
    await request(
      `${basePath(context)}/previews/${encodeURIComponent(previewId)}/revoke`,
      { method: "POST", body: "{}" },
    );
  },
};
