// Tracker（Linear/Jira）需求来源的只读请求与错误归类。
// 使用生成的 tracker client（api/generated/tracker-connectors/），不改共享 http-api 的签名。
import { ApiClientError } from "../api/errors";
import { trackerConnectorCredentialStatus, trackerConnectorGetIssue, trackerConnectorListAvailable, trackerConnectorOAuthStatus } from "../api/generated/tracker-connectors/tracker-connectors";
import type { TrackerConnector } from "../api/generated/models";
import type { TrackerCredentialStatus } from "../api/generated/models";
import type { TrackerIssue } from "../api/generated/models";

export type { TrackerConnector, TrackerCredentialStatus, TrackerIssue };

/** 当前可用的启用 tracker connector；不含个人凭据。 */
export async function listAvailableTrackerConnectors(): Promise<TrackerConnector[]> {
  return (await trackerConnectorListAvailable()).data;
}

/**
 * 当前用户在 enabled connector 上的可读状态，统一成 configured/revision：
 * Linear 用个人 API Key，Jira 用按 (user, connector, workspace) 归属的 OAuth 授权。
 * Jira 授权查询失败时按未授权处理，不阻塞 Linear 条目。
 */
export async function listTrackerCredentialStatuses(workspaceId?: string): Promise<TrackerCredentialStatus[]> {
  const [connectorList, credentialList] = await Promise.all([trackerConnectorListAvailable(), trackerConnectorCredentialStatus()]);
  const jiraConnectors = connectorList.data.filter((connector) => connector.enabled && connector.provider === "jira");
  if (!workspaceId || jiraConnectors.length === 0) return credentialList.data;
  const jiraStatuses = await Promise.all(jiraConnectors.map(async (connector): Promise<TrackerCredentialStatus> => {
    try {
      const grant = (await trackerConnectorOAuthStatus({ connectorId: connector.id, workspaceId })).data;
      return { connectorId: connector.id, configured: grant.authorized, revision: grant.revision };
    } catch {
      return { connectorId: connector.id, configured: false, revision: 0, needsReauthorization: true };
    }
  }));
  const jiraIDs = new Set(jiraConnectors.map((connector) => connector.id));
  return [...credentialList.data.filter((status) => !jiraIDs.has(status.connectorId)), ...jiraStatuses];
}

/** 用当前用户凭据/授权读取 Issue 元数据；Jira 的授权按工作区归属，必须传 workspaceId。 */
export async function readTrackerIssue(connectorId: string, uri: string, workspaceId?: string): Promise<TrackerIssue> {
  return (await trackerConnectorGetIssue({ connectorId, uri, ...(workspaceId ? { workspaceId } : {}) })).data;
}

/**
 * 可读取 Issue 的 connector：Linear 需要个人 API Key 且无需重新授权；
 * Jira 需要当前工作区的 OAuth 授权（listTrackerCredentialStatuses 已归一为 configured）。
 */
export function readyTrackerConnectors(connectors: TrackerConnector[], statuses: TrackerCredentialStatus[]): TrackerConnector[] {
  const statusByConnector = new Map(statuses.map((status) => [status.connectorId, status]));
  return connectors.filter((connector) => {
    const status = statusByConnector.get(connector.id);
    if (!connector.enabled || !status?.configured) return false;
    return connector.provider === "jira" ? true : !status.needsReauthorization;
  });
}

/**
 * URL 是否属于这个 connector 的站点：https、同 host，且 baseUrl 带路径时 URL 在它下面。
 * 与后端校验一致：issue 的路径细节由服务端判断，前端只用站点归属选择 connector。
 */
export function trackerConnectorForIssue(uri: string, connectors: TrackerConnector[]): TrackerConnector | undefined {
  let issueURL: URL;
  try {
    issueURL = new URL(uri);
  } catch {
    return undefined;
  }
  if (issueURL.protocol !== "https:") return undefined;
  return connectors.find((connector) => sameSite(issueURL, connector.baseUrl));
}

function sameSite(issueURL: URL, baseUrl: string) {
  try {
    const base = new URL(baseUrl);
    if (issueURL.host !== base.host) return false;
    const basePath = base.pathname.replace(/\/$/, "");
    return !basePath || issueURL.pathname === basePath || issueURL.pathname.startsWith(`${basePath}/`);
  } catch {
    return false;
  }
}

/**
 * 读取 Issue 失败的原因。状态码与后端映射一致：
 * 400 非法 URL、401 provider 拒绝凭据、403 无权限、404 connector/Issue 不存在、
 * 409 定义或凭据被修改、412 凭据缺失或需重新授权、502 provider 故障。
 */
export type TrackerIssueFailure = "invalid-url" | "unauthorized" | "forbidden" | "not-found" | "conflict" | "credential-missing" | "provider-unavailable" | "unknown";

export function classifyTrackerIssueError(error: unknown): TrackerIssueFailure {
  if (!(error instanceof ApiClientError)) return "unknown";
  switch (error.status) {
    case 400:
    case 422: return "invalid-url";
    case 401: return "unauthorized";
    case 403: return "forbidden";
    case 404: return "not-found";
    case 409: return "conflict";
    case 412: return "credential-missing";
    case 502:
    case 503:
    case 504: return "provider-unavailable";
    default: return "unknown";
  }
}

/** 需要用户去 Connectors 配置或重新授权个人凭据的失败。 */
export function trackerFailureNeedsCredential(failure: TrackerIssueFailure) {
  return failure === "credential-missing" || failure === "unauthorized";
}
