import type { ChatConversationEvent, ChatConversationMessage } from "./types";

export interface ProjectPullRequest {
  url: string;
  title: string;
  repository: string;
  number: string;
  provider: "github" | "gitlab";
  status: "unknown" | "open" | "merged" | "closed";
  sourceThreadIds: string[];
  checks?: "passed" | "pending" | "failed";
  review?: "approved" | "pending" | "changes_requested";
  additions?: number;
  deletions?: number;
  sourceBranch?: string;
  targetBranch?: string;
  files?: Array<{ path: string; additions: number; deletions: number }>;
}

/** 只识别 HTTPS PR/MR 资源地址；移除页面片段、查询及 files 等子页面以便跨会话去重。 */
export function parsePullRequestURL(raw: string): Omit<ProjectPullRequest, "sourceThreadIds"> | null {
  let url: URL;
  try { url = new URL(raw); } catch { return null; }
  if (url.protocol !== "https:" || url.username || url.password || url.port) return null;
  const github = url.pathname.match(/^\/([^/]+\/[^/]+)\/pull\/([1-9]\d*)(?:\/(?:files|commits|checks))?\/?$/);
  const gitlab = url.pathname.match(/^\/(.+)\/-\/merge_requests\/([1-9]\d*)(?:\/(?:diffs|commits|pipelines))?\/?$/);
  const match = github ?? gitlab;
  if (!match || /[%\s<>]/.test(match[1])) return null;
  const provider = github ? "github" : "gitlab";
  const repository = provider === "github" ? match[1].toLowerCase() : match[1];
  const marker = provider === "github" ? "pull" : "-/merge_requests";
  return {
    url: `${url.origin}/${repository}/${marker}/${match[2]}`,
    title: `${repository} #${match[2]}`, repository, number: match[2], provider, status: "unknown",
  };
}

/** 会话中的链接只是关联证据，不代表远端已合并、检查通过或 Thread 已验收。 */
export function collectThreadPullRequests(threadId: string, messages: ChatConversationMessage[]): ProjectPullRequest[] {
  const links = new Map<string, ProjectPullRequest>();
  for (const message of messages) {
    if (message.role === "system") continue;
    for (const match of message.text.matchAll(/https:\/\/[^\s<>"'`\]\[()，。；]+/g)) {
      const parsed = parsePullRequestURL(match[0].replace(/[.,;:!?]+$/, ""));
      if (!parsed || links.has(parsed.url)) continue;
      const prefix = message.text.slice(0, match.index);
      const label = prefix.match(/\[([^\]\n]+)\]\($/)?.[1];
      links.set(parsed.url, { ...parsed, title: label || parsed.title, sourceThreadIds: [threadId] });
    }
  }
  return [...links.values()];
}

/** 受管发布回执独立于模型最终正文，远端状态仍需另行同步。 */
export function collectPublishedThreadPullRequests(threadId: string, events: ChatConversationEvent[]): ProjectPullRequest[] {
  const links = new Map<string, ProjectPullRequest>();
  for (const event of events) {
    if (event.type !== "thread.publication" || !event.data || typeof event.data !== "object") continue;
    const data = event.data as Record<string, unknown>;
    if (data.threadId !== threadId || typeof data.url !== "string") continue;
    const parsed = parsePullRequestURL(data.url);
    if (!parsed || data.provider !== parsed.provider || String(data.number) !== parsed.number) continue;
    links.set(parsed.url, { ...parsed, title: typeof data.title === "string" && data.title ? data.title : parsed.title,
      sourceThreadIds: [threadId], sourceBranch: typeof data.branch === "string" ? data.branch : undefined,
      targetBranch: typeof data.baseBranch === "string" ? data.baseBranch : undefined });
  }
  return [...links.values()];
}

export function mergeProjectPullRequests(groups: ProjectPullRequest[][]): ProjectPullRequest[] {
  const links = new Map<string, ProjectPullRequest>();
  for (const item of groups.flat()) {
    const previous = links.get(item.url);
    if (previous) previous.sourceThreadIds = [...new Set([...previous.sourceThreadIds, ...item.sourceThreadIds])];
    else links.set(item.url, { ...item, sourceThreadIds: [...item.sourceThreadIds] });
  }
  return [...links.values()];
}
