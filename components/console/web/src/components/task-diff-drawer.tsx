import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { useInfiniteQuery } from "@tanstack/react-query";
import { readTaskDiff } from "../lib/http-api";
import { Button } from "./ui/button";
import { TaskDiffView } from "./task-diff-view";

export function TaskDiffPanel({ workspaceId, taskId, workNodeId }: { workspaceId: string; taskId: string; workNodeId?: string }) {
  const { t } = useI18n();
  const query = useInfiniteQuery({
    queryKey: ["task-diff", workspaceId, taskId, workNodeId],
    queryFn: async ({ pageParam }) => {
      const page = await (pageParam === 0 ? readTaskDiff(workspaceId, taskId, workNodeId!) : readTaskDiff(workspaceId, taskId, workNodeId!, pageParam));
      if (!page || typeof page.data !== "string" || typeof page.baseRevision !== "string" || typeof page.revision !== "string"
        || !Number.isSafeInteger(page.offset) || page.offset !== pageParam || !Number.isSafeInteger(page.nextOffset) || page.nextOffset < page.offset
        || typeof page.done !== "boolean" || (!page.done && page.nextOffset <= page.offset)) throw new Error("Invalid frozen diff response");
      return { ...page, bytes: Uint8Array.from(atob(page.data), (character) => character.charCodeAt(0)) };
    },
    initialPageParam: 0,
    getNextPageParam: (last) => last.done || last.nextOffset <= last.offset ? undefined : last.nextOffset,
    enabled: Boolean(workNodeId), retry: false,
  });
  const first = query.data?.pages[0];
  const content = decodeDiffPages(query.data?.pages.map((page) => page.bytes) ?? [], !query.hasNextPage);
  return <div data-slot="task-diff-panel" className="flex size-full min-h-0 min-w-0 flex-col overflow-hidden bg-surface-raised text-foreground">
    <div className="flex min-h-10 shrink-0 items-center gap-2 border-b border-border px-4 py-2 font-mono text-xs text-muted-foreground">{first && <><code>{first.baseRevision.slice(0, 12)}</code><span>→</span><code>{first.revision.slice(0, 12)}</code></>}</div>
    {!workNodeId && <p className="p-4 text-sm text-muted-foreground">{t("task.taskDiffDrawer.selectAWorknodeWithACodeRevision")}</p>}
    {query.isLoading && <p role="status" className="p-4 text-sm text-muted-foreground">{t("task.taskDiffDrawer.loadingFrozenDiff")}</p>}
    {query.error && <div className="m-4 space-y-3 rounded-lg border border-destructive bg-destructive-soft p-3 text-sm text-destructive" role="alert"><p>{formatTranslatedError(t, query.error, "task.taskDiffDrawer.frozenDiffUnavailable")}</p>{!first && <Button variant="secondary" size="sm" disabled={query.isFetching} onClick={() => void query.refetch()}>{t("common.retry")}</Button>}</div>}
    {first && <div className="min-h-0 min-w-0 flex-1 overflow-y-auto" data-slot="task-diff-scroll">
      {query.hasNextPage && <p role="status" className="border-b border-border bg-warning-soft px-4 py-2 text-xs text-warning">{t("task.taskDiffDrawer.partialDiff")}</p>}
      {(content || !query.hasNextPage) && <TaskDiffView key={`${workspaceId}/${taskId}/${workNodeId}/${first.revision}`} content={content} />}
      {query.hasNextPage && <div className="flex justify-center border-t border-border p-3"><Button variant="secondary" size="sm" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>{t(query.isFetchingNextPage ? "task.taskDiffDrawer.loadingFrozenDiff" : "task.taskDiffDrawer.loadMore")}</Button></div>}
    </div>}
  </div>;
}

// 按字节拼接后统一解码，避免分页切断中文；未完成的最后一行等下一页后再显示。
function decodeDiffPages(chunks: Uint8Array[], complete: boolean) {
  const bytes = new Uint8Array(chunks.reduce((size, chunk) => size + chunk.length, 0));
  let offset = 0;
  for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.length; }
  const content = new TextDecoder().decode(bytes, { stream: !complete });
  return complete ? content : content.slice(0, content.lastIndexOf("\n") + 1);
}
