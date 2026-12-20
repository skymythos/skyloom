import { SearchX, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { describeError, resolveQueryState, type QueryFetchStatus } from "../lib/query-feedback";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "./ui/alert";
import { Button } from "./ui/button";
import { Empty, EmptyAvatar, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "./ui/empty";
import { Skeleton } from "./ui/skeleton";
import { TraceIdButton } from "./trace-id-button";
import { useFocusFallback } from "./use-focus-fallback";
import { useI18n } from "./use-i18n";

export { resolveQueryState } from "../lib/query-feedback";

/** useQuery 的返回值满足此形状；也可以手工传入同名字段。 */
export interface QueryStateSource {
  status: "pending" | "error" | "success";
  error: unknown;
  data: unknown;
  refetch: () => unknown;
  isFetching?: boolean;
  /** pending 且 idle 表示查询未启用（enabled:false）；不传时按正在请求处理。 */
  fetchStatus?: QueryFetchStatus;
}

interface QueryStateEmpty {
  title: string;
  description?: string;
  /** 例如“创建流程”按钮。 */
  action?: ReactNode;
  /** 页头已有唯一主按钮时，省略空态内的装饰头像。 */
  hideAvatar?: boolean;
}

interface QueryStateFilteredEmpty {
  title?: string;
  description?: string;
  onClear: () => void;
}

export interface QueryStateProps {
  query: QueryStateSource;
  /** 数据已就绪且没有任何条目。 */
  isEmpty: boolean;
  empty: QueryStateEmpty;
  /** 仅在有筛选条件生效时传入；空结果显示“清除筛选”。 */
  filteredEmpty?: QueryStateFilteredEmpty;
  /** 首次加载的占位；默认三行 Skeleton。 */
  skeleton?: ReactNode;
  /** 查询未启用（enabled:false），或首次请求被取消且没有新请求时的内容；默认不渲染任何内容。 */
  idle?: ReactNode;
  children: ReactNode;
}

function DefaultSkeleton() {
  return <div className="grid w-full gap-3" data-slot="query-state-skeleton">
    <Skeleton className="h-10" />
    <Skeleton className="h-10" />
    <Skeleton className="h-10" />
  </div>;
}

function LoadingView({ skeleton }: { skeleton?: ReactNode }) {
  const { t } = useI18n();
  return <div role="status" aria-busy="true" className="w-full min-w-0 p-4" data-slot="query-state" data-view="loading">
    <span className="sr-only">{t("feedback.loading")}</span>
    {skeleton ?? <DefaultSkeleton />}
  </div>;
}

function ErrorView({ query }: { query: QueryStateSource }) {
  const { t } = useI18n();
  const described = describeError(query.error, { t });
  const rememberFocus = useFocusFallback();
  return <Empty role="alert" data-view="error">
    <EmptyHeader>
      <EmptyAvatar state="error" />
      <EmptyTitle>{t("feedback.loadFailed.title")}</EmptyTitle>
      <EmptyDescription>{described.message}</EmptyDescription>
    </EmptyHeader>
    <EmptyContent>
      <Button size="sm" disabled={query.isFetching} onClick={(event) => { rememberFocus(event.currentTarget); void query.refetch(); }}>{t("common.retry")}</Button>
      <TraceIdButton error={query.error} />
    </EmptyContent>
  </Empty>;
}

/** 离线：请求在等待网络恢复（fetchStatus 为 paused）。网络恢复后自动重新请求；也可以手动重试。 */
function OfflineView({ query }: { query: QueryStateSource }) {
  const { t } = useI18n();
  const rememberFocus = useFocusFallback();
  return <Empty role="status" data-view="offline">
    <EmptyHeader>
      <EmptyAvatar state="error" />
      <EmptyTitle>{t("feedback.offlineTitle")}</EmptyTitle>
      <EmptyDescription>{t("feedback.offline")}</EmptyDescription>
    </EmptyHeader>
    <EmptyContent>
      <Button size="sm" onClick={(event) => { rememberFocus(event.currentTarget); void query.refetch(); }}>{t("common.retry")}</Button>
    </EmptyContent>
  </Empty>;
}

function EmptyView({ empty }: { empty: QueryStateEmpty }) {
  return <Empty data-view="empty">
    <EmptyHeader>
      {!empty.hideAvatar && <EmptyAvatar state="idle" />}
      <EmptyTitle>{empty.title}</EmptyTitle>
      {empty.description && <EmptyDescription>{empty.description}</EmptyDescription>}
    </EmptyHeader>
    {empty.action && <EmptyContent>{empty.action}</EmptyContent>}
  </Empty>;
}

function FilteredEmptyView({ filtered }: { filtered: QueryStateFilteredEmpty }) {
  const { t } = useI18n();
  const rememberFocus = useFocusFallback();
  return <Empty data-view="filteredEmpty">
    <EmptyHeader>
      <EmptyMedia variant="icon"><SearchX aria-hidden="true" /></EmptyMedia>
      <EmptyTitle>{filtered.title ?? t("feedback.filteredEmpty.title")}</EmptyTitle>
      <EmptyDescription>{filtered.description ?? t("feedback.filteredEmpty.description")}</EmptyDescription>
    </EmptyHeader>
    <EmptyContent><Button variant="outline" size="sm" onClick={(event) => { rememberFocus(event.currentTarget); filtered.onClear(); }}>{t("feedback.filteredEmpty.clear")}</Button></EmptyContent>
  </Empty>;
}

function RefreshFailedAlert({ query }: { query: QueryStateSource }) {
  const { t } = useI18n();
  const described = describeError(query.error, { t });
  const rememberFocus = useFocusFallback();
  return <Alert variant="warning" className="mb-3" data-view="refreshFailed">
    <TriangleAlert aria-hidden="true" />
    <AlertTitle>{t("feedback.refreshFailed.title")}</AlertTitle>
    <AlertDescription>{described.message}<TraceIdButton error={query.error} inline /></AlertDescription>
    <AlertAction><Button variant="outline" size="sm" disabled={query.isFetching} onClick={(event) => { rememberFocus(event.currentTarget); void query.refetch(); }}>{t("common.retry")}</Button></AlertAction>
  </Alert>;
}

/**
 * 查询的统一页面状态：首次加载 → Skeleton；离线而请求在等待网络 → 离线说明；未启用或首次请求被取消 → idle 内容；
 * 首次失败 → 重试与错误编号；空 → 引导操作；筛选后无结果 → 清除筛选；
 * 有数据但后台刷新失败 → 内容上方的警告条，内容照常显示。
 * 这个警告条已经提示后台刷新失败，查询不要再设置 meta.feedback.background:'toast'。
 */
export function QueryState({ query, isEmpty, empty, filteredEmpty, skeleton, idle, children }: QueryStateProps) {
  const { view, refreshFailed } = resolveQueryState({ status: query.status, data: query.data, error: query.error, fetchStatus: query.fetchStatus, isEmpty, filtered: Boolean(filteredEmpty) });
  const alert = refreshFailed ? <RefreshFailedAlert query={query} /> : null;
  if (view === "idle") return <>{idle}</>;
  if (view === "loading") return <LoadingView skeleton={skeleton} />;
  if (view === "offline") return <OfflineView query={query} />;
  if (view === "error") return <ErrorView query={query} />;
  if (view === "empty") return <>{alert}<EmptyView empty={empty} /></>;
  if (view === "filteredEmpty" && filteredEmpty) return <>{alert}<FilteredEmptyView filtered={filteredEmpty} /></>;
  return <>{alert}{children}</>;
}
