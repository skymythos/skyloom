import { hashKey, MutationCache, QueryCache, QueryClient, type Mutation, type Query } from "@tanstack/react-query";
import { copyTextToClipboard } from "./clipboard";
import { isLocaleReady, translate, type MessageKey, type Translator } from "./i18n";
import { formatTranslatedError } from "./i18n-errors";

/**
 * 接口提示与操作 toast 的统一入口。页面不再各写一份错误归类、重试和 toast：
 * - describeError 把任何错误归类并翻译；
 * - shouldRetry 是全局查询重试策略；
 * - createQueryClient 按 meta.feedback 统一处理 mutation 与后台刷新的提示。
 */

export type ErrorKind = "offline" | "unauthorized" | "forbidden" | "notFound" | "conflict" | "invalid" | "rateLimited" | "unavailable" | "server" | "unknown";

export interface ErrorDescription {
  kind: ErrorKind;
  /** 该类错误的默认文案键；具体错误码有专用译文时，message 以专用译文为准。 */
  messageKey: MessageKey;
  message: string;
  retryable: boolean;
  /** 请求被调用方取消（AbortError），不应作为失败提示。 */
  canceled: boolean;
  traceId?: string;
}

const kindMessageKeys: Readonly<Record<ErrorKind, MessageKey>> = {
  offline: "feedback.offline",
  unauthorized: "errors.unauthenticated",
  forbidden: "errors.forbidden",
  notFound: "errors.notFound",
  conflict: "errors.conflict",
  invalid: "errors.invalidInput",
  rateLimited: "errors.rateLimited",
  unavailable: "errors.unavailable",
  server: "errors.unavailable",
  unknown: "errors.requestFailed",
};

const statusKinds: Readonly<Record<number, ErrorKind>> = {
  400: "invalid", 401: "unauthorized", 403: "forbidden", 404: "notFound", 408: "unavailable",
  409: "conflict", 412: "conflict", 413: "invalid", 415: "invalid", 422: "invalid",
  429: "rateLimited", 502: "unavailable", 503: "unavailable", 504: "unavailable",
};

const retryableKinds: ReadonlySet<ErrorKind> = new Set(["offline", "unavailable", "server", "rateLimited"]);

/** 最多重试两次；加上首次请求共三次。 */
const MAX_QUERY_RETRIES = 2;

function httpStatus(error: unknown): number | undefined {
  if (typeof error !== "object" || error === null || !("status" in error)) return undefined;
  return typeof error.status === "number" && error.status > 0 ? error.status : undefined;
}

function kindOfStatus(status: number): ErrorKind {
  if (status >= 500 && !(status in statusKinds)) return "server";
  return statusKinds[status] ?? "unknown";
}

/**
 * 浏览器 fetch 网络失败的已知文案：Chrome、Firefox、Safari 和通用写法。
 * 只按完整文案匹配；其他 TypeError 多为代码缺陷，不能判为断网。
 */
const networkFailureMessages: ReadonlySet<string> = new Set([
  "failed to fetch",
  "networkerror when attempting to fetch resource.",
  "networkerror when attempting to fetch resource",
  "load failed",
  "network error",
]);

function isNetworkFailure(error: unknown): boolean {
  return error instanceof Error && networkFailureMessages.has(error.message.trim().toLowerCase());
}

function isBrowserOffline(): boolean {
  return typeof navigator !== "undefined" && navigator.onLine === false;
}

/** 本地包装错误（如 LocalizedError）把原始错误放在 cause 里；最多向下看 8 层，防止循环引用。 */
const MAX_CAUSE_DEPTH = 8;

function causeChain(error: unknown): unknown[] {
  const chain: unknown[] = [];
  for (let current = error; current !== undefined && current !== null && chain.length < MAX_CAUSE_DEPTH; ) {
    if (chain.includes(current)) break;
    chain.push(current);
    current = typeof current === "object" && "cause" in current ? current.cause : undefined;
  }
  return chain;
}

function errorName(error: unknown): string | undefined {
  return error instanceof Error ? error.name : undefined;
}

function isCanceled(error: unknown): boolean {
  return causeChain(error).some((item) => errorName(item) === "AbortError");
}

function classifyOne(error: unknown): ErrorKind | undefined {
  if (errorName(error) === "TimeoutError") return "unavailable";
  const status = httpStatus(error);
  if (status !== undefined) return kindOfStatus(status);
  return isNetworkFailure(error) ? "offline" : undefined;
}

/** 只做归类，不翻译；shouldRetry 和 describeError 共用。沿 error.cause 链取第一个能归类的错误。 */
export function classifyError(error: unknown): ErrorKind {
  if (isCanceled(error)) return "unknown";
  for (const item of causeChain(error)) {
    const kind = classifyOne(item);
    if (kind) return kind;
  }
  // 浏览器已离线时，没有 HTTP 状态的本地错误按断网处理。
  return isBrowserOffline() && error instanceof Error && !(error instanceof TypeError) ? "offline" : "unknown";
}

function ownTraceId(error: unknown): string | undefined {
  if (typeof error !== "object" || error === null) return undefined;
  const data = "data" in error ? error.data : undefined;
  if (typeof data === "object" && data !== null && "traceId" in data && typeof data.traceId === "string" && data.traceId) return data.traceId;
  return "traceId" in error && typeof error.traceId === "string" && error.traceId ? error.traceId : undefined;
}

/** 追踪编号：优先取错误信封 data.traceId，其次取响应头带来的 traceId；本层没有时沿 cause 链查找。 */
export function traceIdOf(error: unknown): string | undefined {
  for (const item of causeChain(error)) {
    const traceId = ownTraceId(item);
    if (traceId) return traceId;
  }
  return undefined;
}

function languageOf(): "zh-CN" | "en" {
  try {
    if (isLocaleReady("en") && typeof document !== "undefined" && document.documentElement.lang === "en") return "en";
    if (isLocaleReady("en") && typeof window !== "undefined" && window.localStorage.getItem("fusion-language") === "en") return "en";
  } catch {
    // 存储不可用时使用默认语言。
  }
  return "zh-CN";
}

/** React 之外（查询缓存回调）使用当前界面语言的翻译函数。 */
export function currentTranslator(): Translator {
  const language = languageOf();
  return (key, values) => translate(language, key, values);
}

export interface DescribeErrorOptions {
  t?: Translator;
  /** 没有专用译文时的兜底文案键。 */
  fallbackKey?: MessageKey;
}

export function describeError(error: unknown, options: DescribeErrorOptions = {}): ErrorDescription {
  const t = options.t ?? currentTranslator();
  const kind = classifyError(error);
  const canceled = isCanceled(error);
  const messageKey = kindMessageKeys[kind];
  const message = kind === "offline" ? t("feedback.offline") : formatTranslatedError(t, error, options.fallbackKey ?? "errors.requestFailed");
  return { kind, messageKey, message, retryable: !canceled && retryableKinds.has(kind), canceled, traceId: traceIdOf(error) };
}

/** 全局查询重试策略：只重试断网、服务不可用、服务端错误和限流；4xx 立即失败。 */
export function shouldRetry(failureCount: number, error: unknown): boolean {
  return failureCount < MAX_QUERY_RETRIES && !isCanceled(error) && retryableKinds.has(classifyError(error));
}

// ---------------------------------------------------------------------------
// meta.feedback
// ---------------------------------------------------------------------------

export interface MutationFeedback {
  /** 成功提示：文案键，或由返回数据生成文案。 */
  success?: MessageKey | false | ((data: never) => string | undefined);
  /**
   * 失败提示：'toast' 统一弹出；文案键同样弹出，并作为没有专用译文时的兜底；
   * 'inline' 表示调用方在原位置自行显示，不弹 toast。不设置时不提示。
   */
  error?: "toast" | "inline" | MessageKey;
  /** toast 标题；设置后错误原因显示在描述里。 */
  errorTitle?: MessageKey;
}

interface QueryFeedback {
  /**
   * 已有缓存数据时，后台刷新失败是否弹 toast；默认 silent。首次加载失败交给页面状态组件。
   * 页面用 QueryState 渲染这个查询时，QueryState 已经用 refreshFailed 在内容上方显示警告条；
   * 这时不要同时设置 background:'toast'，否则同一次失败会提示两次。
   * 'toast' 只用于没有页面状态组件的查询（例如侧栏计数、后台轮询）。
   */
  background?: "toast" | "silent";
}

declare module "@tanstack/react-query" {
  interface Register {
    queryMeta: { feedback?: QueryFeedback };
    mutationMeta: { feedback?: MutationFeedback };
  }
}

interface ToastAction { label: string; onClick: () => void }
export interface ErrorToast { title: string; description?: string; id?: string; action?: ToastAction }

/** toast 出口，测试时可替换。 */
export interface Notifier {
  success(message: string): void;
  error(input: ErrorToast): void;
  warning(input: ErrorToast): void;
}

function toastOptions(input: ErrorToast) {
  return { id: input.id, description: input.description, duration: 8000, action: input.action };
}

let toastModulePromise: Promise<typeof import("../components/ui/sonner")> | undefined;
function loadToast() {
  return (toastModulePromise ??= import("../components/ui/sonner")).then((module) => module.toast);
}

export const sonnerNotifier: Notifier = {
  success: (message) => { void loadToast().then((toast) => { toast.success(message); }); },
  error: (input) => { void loadToast().then((toast) => { toast.error(input.title, toastOptions(input)); }); },
  warning: (input) => { void loadToast().then((toast) => { toast.warning(input.title, toastOptions(input)); }); },
};

export interface FeedbackOptions {
  notify?: Notifier;
  translate?: () => Translator;
}

interface FeedbackContext { notify: Notifier; translate: () => Translator }

function copyText(text: string): Promise<boolean> {
  return copyTextToClipboard(text);
}

function copyAction(traceId: string, context: FeedbackContext): ToastAction {
  const t = context.translate();
  return {
    label: t("feedback.copyTraceId"),
    onClick: () => { void copyText(traceId).then((copied) => { if (copied) context.notify.success(t("feedback.traceIdCopied")); }); },
  };
}

interface ErrorToastInput {
  title?: MessageKey;
  fallbackKey?: MessageKey;
  /** toast 编号；同一编号的 toast 只保留一个，新内容替换旧内容。函数形式按标题和原因生成。 */
  id?: string | ((title: string, message: string) => string);
}

function errorToast(error: unknown, context: FeedbackContext, input: ErrorToastInput): ErrorToast {
  const t = context.translate();
  const described = describeError(error, { t, fallbackKey: input.fallbackKey });
  const trace = described.traceId ? t("feedback.traceId", { id: described.traceId }) : undefined;
  const lines = [input.title ? described.message : undefined, trace].filter((line): line is string => Boolean(line));
  const title = input.title ? t(input.title) : described.message;
  return {
    title,
    description: lines.length > 0 ? lines.join("\n") : undefined,
    id: typeof input.id === "function" ? input.id(title, described.message) : input.id,
    action: described.traceId ? copyAction(described.traceId, context) : undefined,
  };
}

/**
 * 错误 toast 的去重编号。useMutation 每次 mutate 都新建 Mutation，mutationId 每次不同，
 * 不能合并同一操作的连续失败；因此有 mutationKey 时按 mutationKey 合并，
 * 没有时按标题与原因合并（错误编号不参与，新编号替换旧编号）。
 */
function mutationToastId(mutation: Mutation<unknown, unknown, unknown, unknown>): ErrorToastInput["id"] {
  const key = mutation.options.mutationKey;
  if (key) return `mutation:${hashKey(key)}`;
  return (title, message) => `mutation:${title}\n${message}`;
}

type UnauthorizedFeedbackGate = (deliver: () => void) => boolean;
const unauthorizedFeedbackGates = new Set<UnauthorizedFeedbackGate>();

/** 注册受保护路由的 401 提示门控：返回 true 表示交由会话过期复验决定是否补发提示。 */
export function registerUnauthorizedFeedbackGate(gate: UnauthorizedFeedbackGate): () => void {
  unauthorizedFeedbackGates.add(gate);
  return () => { unauthorizedFeedbackGates.delete(gate); };
}

function shouldDeferUnauthorizedFeedback(deliver: () => void): boolean {
  for (const gate of [...unauthorizedFeedbackGates]) {
    if (gate(deliver)) return true;
  }
  return false;
}

function handleMutationError(error: unknown, mutation: Mutation<unknown, unknown, unknown, unknown>, context: FeedbackContext) {
  const feedback = mutation.meta?.feedback;
  const mode = feedback?.error;
  if (!mode || mode === "inline" || isCanceled(error)) return;
  const toastInput = errorToast(error, context, {
    title: feedback.errorTitle ?? "feedback.actionFailed",
    fallbackKey: mode === "toast" ? undefined : mode,
    id: mutationToastId(mutation),
  });
  const deliver = () => { context.notify.error(toastInput); };
  if (classifyError(error) === "unauthorized" && shouldDeferUnauthorizedFeedback(deliver)) return;
  deliver();
}

function successMessage(data: unknown, mutation: Mutation<unknown, unknown, unknown, unknown>, context: FeedbackContext): string | undefined {
  const success = mutation.meta?.feedback?.success;
  if (!success) return undefined;
  return typeof success === "function" ? (success as (value: unknown) => string | undefined)(data) : context.translate()(success);
}

/** 成功提示只是附加反馈：生成文案或弹出 toast 出错时吞掉异常，不能把已成功的 mutation 变成失败。 */
function handleMutationSuccess(data: unknown, mutation: Mutation<unknown, unknown, unknown, unknown>, context: FeedbackContext) {
  try {
    const message = successMessage(data, mutation, context);
    if (message) context.notify.success(message);
  } catch {
    // 提示失败只影响提示本身；mutation 的结果与回调照常进行。
  }
}

function handleBackgroundError(error: unknown, query: Query<unknown, unknown, unknown>, context: FeedbackContext, notified: Set<string>) {
  if (query.meta?.feedback?.background !== "toast" || query.state.data === undefined || isCanceled(error)) return;
  if (notified.has(query.queryHash)) return;
  const toastInput = errorToast(error, context, { title: "feedback.backgroundFailed", id: `query:${query.queryHash}` });
  const deliver = () => {
    if (notified.has(query.queryHash)) return;
    notified.add(query.queryHash);
    context.notify.warning(toastInput);
  };
  if (classifyError(error) === "unauthorized" && shouldDeferUnauthorizedFeedback(deliver)) return;
  deliver();
}

const DEFAULT_QUERY_GC_TIME_MS = 120_000;
const MAX_CACHED_QUERIES = 150;

export interface AdaptivePollQuery<TData = unknown> {
  state: {
    status: string;
    error?: any;
    data?: TData;
    fetchFailureCount?: number;
  };
}

export interface AdaptivePollOptions<TData = unknown> {
  baseMs: number;
  maxMs?: number;
  idleMs?: number;
  when?: (query: AdaptivePollQuery<TData>) => boolean;
}

/**
 * 统一的自适应轮询间隔计算器：
 * - 页面不可见时暂停轮询（与 QueryClient refetchIntervalInBackground: false 双重兜底）；
 * - 连续失败时按指数退避（最多 capped 到 maxMs）以减轻后端压力；
 * - 条件不满足时回退到 idleMs 或暂停（false）。
 */
export function adaptivePollInterval<TData = any>(
  options: AdaptivePollOptions<TData>,
): (query: AdaptivePollQuery<any>) => number | false {
  const maxMs = options.maxMs ?? Math.max(options.baseMs * 6, 60_000);
  return (query) => {
    if (typeof document !== "undefined" && document.visibilityState === "hidden") return false;
    const errCount = query.state.status === "error" ? Math.max(1, query.state.fetchFailureCount || 1) : 0;
    const active = options.when ? options.when(query) : true;
    if (!active) {
      if (options.idleMs === undefined) return false;
      return errCount > 0 ? Math.min(options.idleMs * 2 ** Math.min(errCount, 3), maxMs) : options.idleMs;
    }
    return errCount > 0 ? Math.min(options.baseMs * 2 ** Math.min(errCount, 4), maxMs) : options.baseMs;
  };
}

/**
 * 应用统一的 QueryClient：全局重试策略 + 按 meta.feedback 统一处理提示。
 * 没有设置 meta 的查询和操作保持原样，不会多出任何提示。
 */
export function createQueryClient(options: FeedbackOptions = {}): QueryClient {
  const context: FeedbackContext = { notify: options.notify ?? sonnerNotifier, translate: options.translate ?? currentTranslator };
  const notified = new Set<string>();
  const queryCache = new QueryCache({
    onError: (error, query) => { handleBackgroundError(error, query, context, notified); },
    onSuccess: (_data, query) => { notified.delete(query.queryHash); },
  });
  let evicting = false;
  queryCache.subscribe((event) => {
    if (evicting || event.type === "removed") return;
    const all = queryCache.getAll();
    if (all.length <= MAX_CACHED_QUERIES) return;
    evicting = true;
    try {
      const candidates = all
        .filter((query) => query !== event.query && query.getObserversCount() === 0 && query.state.fetchStatus !== "fetching")
        .sort((left, right) => (left.state.dataUpdatedAt - right.state.dataUpdatedAt) || (left.state.errorUpdatedAt - right.state.errorUpdatedAt));
      let remaining = all.length;
      for (const candidate of candidates) {
        if (remaining <= MAX_CACHED_QUERIES) break;
        queryCache.remove(candidate);
        remaining -= 1;
      }
    } finally {
      evicting = false;
    }
  });
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: shouldRetry,
        staleTime: 20_000,
        gcTime: DEFAULT_QUERY_GC_TIME_MS,
        refetchOnWindowFocus: false,
        refetchIntervalInBackground: false,
      },
    },
    queryCache,
    mutationCache: new MutationCache({
      onError: (error, _variables, _result, mutation) => { handleMutationError(error, mutation, context); },
      onSuccess: (data, _variables, _result, mutation) => { handleMutationSuccess(data, mutation, context); },
    }),
  });
}

// ---------------------------------------------------------------------------
// 页面状态
// ---------------------------------------------------------------------------

type QueryStatus = "pending" | "error" | "success";
export type QueryFetchStatus = "fetching" | "paused" | "idle";
type QueryView = "idle" | "loading" | "offline" | "error" | "empty" | "filteredEmpty" | "content";

export interface QueryStateInput {
  status: QueryStatus;
  data: unknown;
  isEmpty: boolean;
  /** 当前有生效的筛选条件；为空结果时显示“清除筛选”而不是整页空状态。 */
  filtered?: boolean;
  /**
   * useQuery 的 fetchStatus。status 为 pending 且 fetchStatus 为 idle 表示查询没有启用
   * （enabled:false），没有请求在进行，不显示加载占位。paused 表示浏览器离线，请求等待网络恢复。
   * 不传时按正在请求处理。
   */
  fetchStatus?: QueryFetchStatus;
  /** 当前错误。被取消（AbortError）的请求不算失败，不显示错误页或刷新失败警告。 */
  error?: unknown;
}

export interface ResolvedQueryState {
  view: QueryView;
  /** 内容照常显示，但后台刷新失败：在内容上方提示并给重试。 */
  refreshFailed: boolean;
}

/**
 * 还没有数据时的页面状态：未启用或请求被取消且没有新请求 → idle；正在请求 → loading；
 * 离线而请求在等待网络（paused）→ offline，不一直显示骨架屏；失败 → error。
 */
function firstLoadView(input: QueryStateInput): QueryView {
  const requesting = input.fetchStatus !== "idle";
  if (input.status === "error" && !isCanceled(input.error)) return "error";
  if (input.fetchStatus === "paused") return "offline";
  if (input.status === "success") return "loading";
  return requesting ? "loading" : "idle";
}

/** 把查询结果归为一个页面状态。首次失败与后台刷新失败分开处理。 */
export function resolveQueryState(input: QueryStateInput): ResolvedQueryState {
  const hasData = input.data !== undefined;
  if (!hasData) return { view: firstLoadView(input), refreshFailed: false };
  const refreshFailed = input.status === "error" && !isCanceled(input.error);
  if (!input.isEmpty) return { view: "content", refreshFailed };
  return { view: input.filtered ? "filteredEmpty" : "empty", refreshFailed };
}
