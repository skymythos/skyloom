import { httpClient, INBOX_WINDOW_HEADER, InvalidConditionalResponse, readVersionedPage } from "./client";
import { ApiClientError, type ApiEnvelope } from "./errors";
import type { CoworkWait, SkybotScheduleTriageData, SkybotScheduleTriageItem, TaskUserQuestion } from "./generated/models";
import { getTaskQueueListUrl, taskQuestionList } from "./generated/task-runtime/task-runtime";
import { normalizeTaskQueuePage } from "../lib/task-queue-api";
import { sourceWorkHref } from "../lib/work-overview-links";
import { workModeDestinationVisible } from "../lib/work-mode";
import { listInteractionItems, type InteractionItem, type InteractionItemPage } from "./interaction";
import { getInteractionItemListUrl } from "./generated/interactions/interactions";
import { getCoworkWaitListUrl } from "./generated/cowork/cowork";
import { getChatInboxListUrl } from "./generated/chat/chat";
import { getSkybotScheduleTriageListUrl, skybotScheduleTriageList } from "./generated/skybot-schedules/skybot-schedules";
import { currentExecutionEnvironment, executionEnvironmentKey } from "../lib/execution-environment";
import {
  INBOX_PAGE_SIZE, INBOX_PAGES_PER_BATCH, MAX_CACHED_INBOX_PAGES,
  inboxPageETag, inboxWindowPageMatches, requestInboxWindow, shouldBatchInboxTail, verifyInboxWindow,
  type InboxPage, type InboxPageRequest, type InboxWindow, type InboxWindowProof, type InboxWindowRequest,
} from "./inbox-page-cache";

export type InboxSource = "skybot" | "task" | "automation";
export type InboxKind = "questions" | "authorization" | "acceptance" | "triage";
export type NativeInboxItem = import("./generated/models").ChatInboxItem;
export type NativeInboxPage = import("./generated/models").ChatInboxPage;
export type NativeInboxSourceReason = import("./generated/models").ChatInboxPageSourcesItemReason;
export type InboxPayload =
  | { type: "native"; value: NativeInboxItem }
  | { type: "triage"; value: SkybotScheduleTriageItem }
  | { type: "acceptance"; value: InteractionItem }
  | { type: "wait"; value: CoworkWait }
  | { type: "task"; taskId: string; questionId: string };
export type InboxItem = {
  id: string; source: InboxSource; kind: InboxKind; title: string; summary: string;
  createdAt: string; status: string; href: string; resourceId: string; payload: InboxPayload;
};
export const inboxFeeds = ["native", "triage", "acceptance", "questions", "authorization"] as const;
export type InboxFeed = typeof inboxFeeds[number];
export type InboxFeedResult = {
  window?: InboxWindow;
  feed: InboxFeed;
  items: InboxItem[];
  hasMore: boolean;
  partial: boolean;
  unavailable: boolean;
  unavailableReason?: NativeInboxSourceReason;
};
export type InboxFilters = { source: InboxSource | "all"; kind: InboxKind | "all" };

class UnavailableInboxFeedError extends Error {
  readonly reason?: NativeInboxSourceReason;
  constructor(reason?: NativeInboxSourceReason) {
    super("Unavailable inbox source");
    this.reason = reason;
  }
}

export function visibleInboxSources(): InboxSource[] {
  const result: InboxSource[] = ["skybot"];
  if (workModeDestinationVisible("workflow")) result.push("task");
  if (workModeDestinationVisible("serverless")) result.push("automation");
  return result;
}

export function visibleInboxKinds(): InboxKind[] {
  const result: InboxKind[] = ["questions", "authorization"];
  if (workModeDestinationVisible("workflow")) result.push("acceptance");
  if (executionEnvironmentKey(currentExecutionEnvironment()) === "cloud") result.push("triage");
  return result;
}

export async function loadInboxSummaryCount(workspaceId: string, signal?: AbortSignal): Promise<number> {
  const [nativePage, interactionPage, triagePage] = await Promise.all([
    listNativeInbox(workspaceId, { limit: 20, source: "skybot" }, signal).catch(() => null),
    workModeDestinationVisible("workflow") ? listInteractionItems(workspaceId, { limit: 20 }, signal).catch(() => null) : Promise.resolve(null),
    executionEnvironmentKey(currentExecutionEnvironment()) === "cloud"
      ? skybotScheduleTriageList(encodeURIComponent(workspaceId), { filter: "unread", limit: 1 }, { signal }).catch(() => null)
      : Promise.resolve(null),
  ]);
  const nativeCount = nativePage?.items.filter((item) => item.state === "pending" && item.kind !== "exception").length ?? 0;
  const interactionCount = interactionPage?.items.filter((item) => item.state === "pending" && (!item.expiresAt || Date.parse(item.expiresAt) > Date.now())).length ?? 0;
  const triageCount = triagePage?.data?.unreadCount ?? 0;
  return nativeCount + interactionCount + triageCount;
}

export async function listNativeInbox(workspaceId: string, options: { cursor?: string; limit?: number; itemIds?: string; source?: string; kind?: string } = {}, signal?: AbortSignal) {
  const search = new URLSearchParams({ workspaceId });
  for (const [key, value] of Object.entries(options)) if (value !== undefined && value !== "") search.set(key, String(value));
  return (await httpClient<ApiEnvelope<NativeInboxPage>>(`/api/v1/chat/inbox-list?${search}`, { method: "GET", signal })).data;
}

export async function listInboxTaskQuestions(workspaceId: string, taskId: string, userId: string, signal?: AbortSignal) {
  const result = await taskQuestionList({ workspaceId, taskId }, { signal });
  if (!Array.isArray(result.data)) throw new Error("Invalid Task question list");
  return result.data.filter(question => taskQuestionInScope(question, workspaceId, taskId, userId));
}

export function taskQuestionHref(workspaceId: string, taskId: string, workNodeId?: string): string {
  const href = sourceWorkHref(workspaceId, { source: "task", id: taskId });
  return workNodeId ? `${href}?stage=${encodeURIComponent(workNodeId)}` : href;
}

export function taskQuestionStatus(state: TaskUserQuestion["state"]): string {
  if (state === "answered" || state === "declined") return "resolved";
  return state === "timed_out" ? "expired" : state;
}

function taskQuestionInScope(question: TaskUserQuestion, workspaceId: string, taskId: string, userId: string): boolean {
  return Boolean(question.id) && question.workspaceId === workspaceId && question.userId === userId &&
    (!question.taskScope || question.taskScope.taskId === taskId);
}

export function nativeInboxItem(workspaceId: string, item: NativeInboxItem, environment = executionEnvironmentKey(currentExecutionEnvironment())): InboxItem {
  const source: InboxSource = "skybot";
  const search = new URLSearchParams({ mode: "agent", conversation: item.sourceRef.conversationId, turn: item.sourceRef.turnId });
  if (environment !== "cloud") search.set("environment", environment);
  return { id: `native:${item.id}`, source, kind: item.kind === "question" ? "questions" : "authorization", title: item.title, summary: item.summary, createdAt: item.createdAt,
    status: item.sourceStatus, resourceId: item.sourceRef.resourceId, href: `/w/${encodeURIComponent(workspaceId)}/chat?${search}`, payload: { type: "native", value: item } };
}

export function scheduleTriageInboxItem(workspaceId: string, entry: SkybotScheduleTriageItem): InboxItem {
  const { run, scheduleName } = entry;
  const failed = run.status === "failed" || run.outcome === "failed";
  const chatParams = new URLSearchParams({ mode: "agent" });
  if (run.conversationId) chatParams.set("conversation", run.conversationId);
  if (run.turnId) chatParams.set("turn", run.turnId);
  const href = run.conversationId
    ? `/w/${encodeURIComponent(workspaceId)}/chat?${chatParams}`
    : `/w/${encodeURIComponent(workspaceId)}/skybot/schedules?schedule=${encodeURIComponent(run.scheduleId)}`;
  return {
    id: `triage:${run.id}`,
    source: "skybot",
    kind: "triage",
    title: run.inboxTitle || scheduleName,
    summary: failed ? (run.errorMessage || run.errorCode || scheduleName) : (run.inboxSummary || scheduleName),
    createdAt: run.finishedAt || run.startedAt || run.scheduledFor,
    status: failed ? "failed" : "pending_review",
    resourceId: run.scheduleId,
    href,
    payload: { type: "triage", value: entry },
  };
}

function feedEnabled(feed: InboxFeed, { source, kind }: InboxFilters) {
  const from = (...values: InboxSource[]) => source === "all" || values.includes(source);
  const about = (...values: InboxKind[]) => kind === "all" || values.includes(kind);
  if (feed === "native") return from("skybot") && about("questions", "authorization");
  if (feed === "triage") return executionEnvironmentKey(currentExecutionEnvironment()) === "cloud" && from("skybot") && about("triage");
  if (feed === "acceptance") return workModeDestinationVisible("workflow") && from("task") && about("acceptance");
  if (feed === "questions") return workModeDestinationVisible("workflow") && from("task") && about("questions");
  return workModeDestinationVisible("serverless") && from("automation") && about("authorization");
}

/** 各来源保留自己的续页与覆盖边界；合并的已加载事项不冒充完整全集或全局分页。 */
export async function loadInbox(workspaceId: string, userId: string, filters: InboxFilters, pages: Partial<Record<InboxFeed, number>>, signal?: AbortSignal, previous?: InboxFeedResult[]): Promise<InboxFeedResult[]> {
  const feeds = inboxFeeds.filter(feed => feedEnabled(feed, filters));
  const environment = executionEnvironmentKey(currentExecutionEnvironment());
  return Promise.all(feeds.map(async feed => {
    const depth = pages[feed] ?? 1;
    const scope = JSON.stringify([workspaceId, userId, environment, filters.source, filters.kind, feed]);
    const cached = previous?.find(entry => entry.feed === feed && !entry.unavailable && entry.window?.scope === scope);
    const read = { workspaceId, userId, environment, feed, filters, scope, signal };
    try {
      signal?.throwIfAborted();
      if (feed === "authorization" && cached?.window?.depth === depth && (cached.window.retiredUntil ?? 0) > Date.now() && cached.items.length === 0) return cached;
      for (let attempt = 0; attempt < 2; attempt++) {
        const result = await readFeed(read, depth, attempt === 0 ? cached : undefined);
        verifyInboxReadScope(read);
        if (result) return result;
      }
    } catch (error) {
      if (signal?.aborted) throw error;
      if (error instanceof UnavailableInboxFeedError) {
        return { feed, items: [], hasMore: false, partial: true, unavailable: true, unavailableReason: error.reason };
      }
    }
    return { feed, items: [], hasMore: false, partial: true, unavailable: true };
  }));
}

function unexpired(result: InboxFeedResult) {
  if (result.feed !== "acceptance") return result;
  const now = Date.now();
  const items = result.items.filter(({ payload }) => payload.type === "acceptance" && (!payload.value.expiresAt || Date.parse(payload.value.expiresAt) > now));
  return items.length === result.items.length ? result : { ...result, items };
}

type InboxRead = { workspaceId: string; userId: string; environment: string; feed: InboxFeed; filters: InboxFilters; scope: string; signal?: AbortSignal };

function verifyInboxReadScope({ environment, signal }: InboxRead) {
  signal?.throwIfAborted();
  if (executionEnvironmentKey(currentExecutionEnvironment()) !== environment) throw new Error("Inbox execution environment changed");
}

function planInboxPage(feed: InboxFeed, depth: number, pageOffset: number, cursor?: string): InboxPageRequest {
  const canBatch = depth - pageOffset >= INBOX_PAGES_PER_BATCH && (feed !== "questions" || pageOffset % INBOX_PAGES_PER_BATCH === 0);
  const pageCount = canBatch ? INBOX_PAGES_PER_BATCH : 1;
  return { pageOffset, page: feed === "questions" ? pageOffset / pageCount + 1 : 1, size: INBOX_PAGE_SIZE * pageCount, cursor };
}

async function readFeed(read: InboxRead, depth: number, cached?: InboxFeedResult): Promise<InboxFeedResult | undefined> {
  const { feed, scope } = read;
  const window = cached?.window;
  const sameDepth = window?.depth === depth;
  const append = cached?.hasMore && window?.revision && window.depth < depth && (feed === "questions" || window.cursor) ? window : undefined;
  const priorPages = new Map(window?.pages?.map(page => [page.request.pageOffset, page]));
  const retainedPages = [...(append?.pages ?? [])];
  const result: InboxFeedResult = { feed, items: append && cached ? [...cached.items] : [], hasMore: false, partial: Boolean(append && cached?.partial), unavailable: false };
  let revision = append?.revision;
  let cursor = append?.cursor;
  let first: InboxReadPage | undefined;
  let proof: InboxWindowProof | undefined;
  let batchTail = false;
  const seenCursors = new Set(retainedPages.flatMap(page => page.cursor ? [page.cursor] : []));
  if (cursor) seenCursors.add(cursor);

  if (!append && depth > 0) {
    const head = planInboxPage(feed, depth, 0);
    const priorHead = priorPages.get(0);
    const probe = sameDepth && priorHead?.tag ? priorHead.request : head;
    const prior = matchingInboxPage(priorPages, probe);
    const requestWindow = feed === "acceptance" ? requestInboxWindow(window, depth) : undefined;
    first = await readInboxPage(read, probe, prior, requestWindow);
    if (!first) return;
    if (sameDepth && cached && first.page.revision && window?.revision === first.page.revision &&
        (!prior?.tag || !first.page.tag || prior.tag === first.page.tag)) return unexpired(cached);

    if (first.page.revision && window?.revision !== first.page.revision) {
      proof = verifyInboxWindow(first.windowProof, requestWindow, first.page.tag);
    }
    batchTail = first.page.hasMore && shouldBatchInboxTail(proof, depth, window?.pages);
    if (first.page.hasMore && probe.size !== head.size && (!proof || batchTail)) {
      const probeRevision = first.page.revision;
      first = await readInboxPage(read, head, probeRevision ? matchingInboxPage(priorPages, head) : undefined);
      if (!first || first.page.revision !== probeRevision) return;
    }
    revision = first.page.revision;
  }

  for (let pageOffset = append?.depth ?? 0; pageOffset < depth;) {
    const request = proof?.version === "v2" && !batchTail && pageOffset >= proof.large * INBOX_PAGES_PER_BATCH
      ? { pageOffset, page: 1, size: INBOX_PAGE_SIZE, cursor }
      : planInboxPage(feed, depth, pageOffset, cursor);
    let next = first?.page;
    if (pageOffset > 0) {
      const prior = revision ? matchingInboxPage(priorPages, request) : undefined;
      next = prior && inboxWindowPageMatches(proof, prior) ? { ...prior, revision } : (await readInboxPage(read, request, prior))?.page;
    }
    if (!next || next.revision !== revision || (next.cursor && seenCursors.has(next.cursor))) return;

    result.items.push(...next.items);
    result.hasMore = next.hasMore;
    result.partial ||= next.partial;
    cursor = next.cursor;
    if (cursor) seenCursors.add(cursor);
    if (retainedPages.length < MAX_CACHED_INBOX_PAGES) retainedPages.push(next);
    pageOffset += request.size / INBOX_PAGE_SIZE;
    if (!result.hasMore) break;
  }

  const retiredUntil = first?.retiredUntil;
  if (revision || retiredUntil) result.window = { scope, depth, cursor, revision, retiredUntil, pages: retainedPages };
  return unexpired(result);
}

function matchingInboxPage(pages: ReadonlyMap<number, InboxPage>, { pageOffset, page, size, cursor }: InboxPageRequest): InboxPage | undefined {
  const cached = pages.get(pageOffset);
  const request = cached?.request;
  if (request?.page === page && request.size === size && request.cursor === cursor) return cached;
}

type InboxReadPage = { page: InboxPage; windowProof?: string; retiredUntil?: number };

async function readInboxPage(read: InboxRead, request: InboxPageRequest, cached?: InboxPage, window?: InboxWindowRequest): Promise<InboxReadPage | undefined> {
  verifyInboxReadScope(read);
  const headers = new Headers();
  if (read.feed === "acceptance" || read.feed === "questions") headers.set("X-Fusion-Inbox-View", "summary-v1");
  if (cached?.tag) headers.set("If-None-Match", cached.tag);
  if (window) headers.set(INBOX_WINDOW_HEADER, window.header);
  let reply: FeedPage;
  try {
    reply = await readFeedPage(read, request, headers);
  } catch (error) {
    if (error instanceof InvalidConditionalResponse || (request.cursor && error instanceof ApiClientError && error.status === 400)) return;
    throw error;
  }
  verifyInboxReadScope(read);
  const { revision, windowProof } = reply;
  const tag = inboxPageETag(read.feed, request, revision, reply.tag);
  if (reply.unchanged) {
    if (!tag || !cached || tag !== cached.tag) return;
    return { page: { ...cached, revision }, windowProof };
  }
  if (reply.unavailable) throw new UnavailableInboxFeedError(reply.unavailableReason);
  const { items, hasMore, partial, cursor, retiredUntil } = reply;
  return { page: { request, items, hasMore, partial, cursor, revision, tag }, windowProof, retiredUntil };
}

type FeedPage = { revision: string; tag: string; windowProof?: string; unchanged: true } |
  (Pick<InboxPage, "items" | "hasMore" | "partial" | "cursor" | "revision" | "tag"> & { unavailable: boolean; unavailableReason?: NativeInboxSourceReason; retiredUntil?: number; windowProof?: string; unchanged?: false });

async function readFeedPage({ workspaceId, userId, environment, feed, filters, signal }: InboxRead, { page, size, cursor }: InboxPageRequest, headers: Headers): Promise<FeedPage> {
  const root = `/w/${encodeURIComponent(workspaceId)}`;
  const base = { unavailable: false, partial: false };
  if (feed === "native") {
    const url = getChatInboxListUrl({ workspaceId, cursor, limit: size, source: "skybot", kind: filters.kind === "questions" ? "question" : filters.kind === "authorization" ? "authorization" : undefined });
    const reply = await readVersionedPage<NativeInboxPage>(url, { signal, headers });
    if (reply.unchanged) return reply;
    const data = reply.body.data;
    const items = data.items.filter(item => item.source === "skybot" && item.kind !== "exception" && item.state === "pending").map(item => nativeInboxItem(workspaceId, item, environment));
    const unavailableSkybot = data.sources.find(source => source.source === "skybot" && source.status === "unavailable");
    return { revision: reply.revision, tag: reply.tag, items, hasMore: !!data.nextCursor, cursor: data.nextCursor,
      partial: true, unavailable: Boolean(unavailableSkybot), unavailableReason: unavailableSkybot?.reason };
  }
  if (feed === "triage") {
    const reply = await readVersionedPage<SkybotScheduleTriageData>(
      getSkybotScheduleTriageListUrl(encodeURIComponent(workspaceId), { filter: "unread", limit: Math.min(size, 100) }),
      { signal },
    );
    if (reply.unchanged) return reply;
    const data = reply.body.data ?? { items: [], unreadCount: 0 };
    const items = data.items
      .filter(entry => entry.run.triageState === "pending_review")
      .map(entry => scheduleTriageInboxItem(workspaceId, entry));
    return { ...base, items, hasMore: false, partial: data.unreadCount > data.items.length || data.items.length >= 100 };
  }
  if (feed === "acceptance") {
    const reply = await readVersionedPage<InteractionItemPage>(getInteractionItemListUrl({ workspaceId, cursor, limit: size }), { signal, headers });
    if (reply.unchanged) return reply;
    const data = reply.body.data;
    const items: InboxItem[] = data.items.filter(item => item.state === "pending").map(item => ({ id: `acceptance:${item.itemId}`, source: "task", kind: "acceptance", title: item.title, summary: item.evidence.name,
      createdAt: item.requestedAt, status: item.state, resourceId: item.sourceRef.resourceId, href: `${root}/tasks/${encodeURIComponent(item.sourceRef.resourceId)}`, payload: { type: "acceptance", value: item } }));
    return { ...base, revision: reply.revision, tag: reply.tag, windowProof: reply.windowProof, items, hasMore: !!data.nextCursor, cursor: data.nextCursor, partial: data.coverage !== "complete" };
  }
  if (feed === "authorization") {
    const reply = await readVersionedPage<CoworkWait[]>(getCoworkWaitListUrl({ workspaceId }), { signal });
    if (reply.unchanged) return reply;
    const data = reply.body;
    const retiredUntil = reply.retired && data.data.length === 0 ? Date.now() + 60_000 : undefined;
    const items: InboxItem[] = data.data.filter(item => item.status === "open").map(item => ({ id: `wait:${item.id}`, source: "automation", kind: "authorization", title: item.definitionName || item.definitionId,
      summary: item.stepName || item.nodeId, createdAt: item.createdAt, status: item.status, resourceId: item.runId, href: `${root}/agents/runs/${encodeURIComponent(item.runId)}`, payload: { type: "wait", value: item } }));
    return { ...base, items, retiredUntil, hasMore: false, partial: !!retiredUntil || data.data.length >= 200 };
  }
  const reply = await readVersionedPage<unknown>(getTaskQueueListUrl({ workspaceId, page, size, status: "paused" }), { signal, headers });
  if (reply.unchanged) return reply;
  const data = normalizeTaskQueuePage(reply.body.data, reply.body.total);
  const items: InboxItem[] = data.items.flatMap(item => (item.task.questions ?? [])
    .filter(question => question.state === "pending" && taskQuestionInScope(question, workspaceId, item.id, userId))
    .map(question => ({
      id: `questions:task:${encodeURIComponent(item.id)}:${encodeURIComponent(question.id)}`,
      source: "task", kind: "questions", title: item.title, summary: question.message, createdAt: question.createdAt || item.createdAt,
      status: question.state, resourceId: item.id, href: taskQuestionHref(workspaceId, item.id, question.taskScope?.workNodeId),
      payload: { type: "task", taskId: item.id, questionId: question.id },
    })));
  return { ...base, revision: reply.revision, tag: reply.tag, items, hasMore: page * size < data.total };
}
