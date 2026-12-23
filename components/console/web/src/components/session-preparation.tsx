import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleCheck, CircleX, Clock3, LoaderCircle } from "lucide-react";
import { useEffect, useRef } from "react";
import { getChatConversationPreparation, type ChatConversationPreparationResource } from "../api/chat-conversation-preparation";
import { startProjectRepositoryClone } from "../api/chat-project-repositories";
import { chatSessionRepositoryCloneStart } from "../api/generated/chat/chat";
import { createRequestId } from "../lib/request-id";
import { adaptivePollInterval } from "../lib/query-feedback";
import { cloneErrorMessage } from "./session-repository-clone-errors";
import { preparationRepositoryName, preparationStageLabel, RepositoryPreparationDetails } from "./session-preparation-repository";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Progress } from "./ui/progress";

export const conversationPreparationKey = (userId: string, workspaceId: string, environmentKey: string, conversationId: string) => ["chat-conversation-preparation", userId, workspaceId, environmentKey, conversationId] as const;

/** 只接受当前 scope 本次挂载后取得的权威状态；旧缓存和读取错误均不能开放会话。 */
export function useConversationPreparation(input: { userId: string; workspaceId: string; conversationId: string; environmentKey: string; enabled?: boolean }) {
  const { userId, workspaceId, conversationId, environmentKey, enabled = true } = input;
  const query = useQuery({
    queryKey: conversationPreparationKey(userId, workspaceId, environmentKey, conversationId),
    queryFn: ({ signal }) => getChatConversationPreparation(workspaceId, conversationId, environmentKey, signal),
    enabled: enabled && Boolean(userId && workspaceId && conversationId),
    retry: false,
    staleTime: 0,
    gcTime: 0,
    refetchOnMount: "always",
    refetchInterval: adaptivePollInterval({
      baseMs: 1_500,
      maxMs: 15_000,
      when: query => query.state.status === "success" && query.state.data?.state === "preparing",
    }),
  });
  const scope = JSON.stringify([userId, workspaceId, environmentKey, conversationId]);
  const confirmedScope = useRef("");
  const ready = enabled && query.isFetchedAfterMount && !query.isError && query.data?.state === "ready" && query.data.resources.every(resource => resource.state === "ready");
  const verifiedReady = ready && !query.isFetching;
  const rechecking = enabled && query.isFetchedAfterMount && !query.isError && query.data?.state === "preparing"
    && query.data.resources.every(resource => resource.state !== "failed") && confirmedScope.current === scope;
  // 重新准备只延续同一已核实会话的草稿；失败、停用和作用域切换仍撤销许可。
  useEffect(() => {
    if (verifiedReady) confirmedScope.current = scope;
    else if ((!ready && !rechecking) || confirmedScope.current !== scope) confirmedScope.current = "";
  }, [ready, rechecking, scope, verifiedReady]);
  const readyForDisplay = verifiedReady || (ready && query.isFetching && confirmedScope.current === scope);
  return { ...query, readyForDisplay, verifiedReady, rechecking };
}

type Props = {
  userId: string;
  workspaceId: string;
  conversationId: string;
  environmentKey: string;
  projectId?: string;
  onReady?: () => void;
};

/** 准备面只呈现服务端资源事实；仓库失败沿 job.retryInput 在相同目标重启一次 clone。 */
export function SessionPreparation({ userId, workspaceId, conversationId, environmentKey, projectId, onReady }: Props) {
  const { t } = useI18n();
  const client = useQueryClient();
  const preparation = useConversationPreparation({ userId, workspaceId, conversationId, environmentKey });
  const retryIds = useRef(new Map<string, string>());
  const notifiedReadyScope = useRef("");
  const retry = useMutation({
    mutationFn: async (resource: ChatConversationPreparationResource) => {
      const details = resource.job?.retryInput;
      if (!details?.url) throw new Error("Missing repository retry input");
      const key = `${resource.id}:${resource.job!.id}`;
      let requestId = retryIds.current.get(key);
      if (!requestId) { requestId = createRequestId(); retryIds.current.set(key, requestId); }
      const input = { ...details, workspaceId, requestId };
      const job = projectId
        ? await startProjectRepositoryClone({ ...input, projectId }, environmentKey)
        : (await chatSessionRepositoryCloneStart({ ...input, conversationId }, { headers: { "X-Fusion-Machine-ID": environmentKey.startsWith("machine:") ? environmentKey.slice("machine:".length) : "" } })).data;
      retryIds.current.delete(key);
      return job;
    },
    onSuccess: () => void client.invalidateQueries({ queryKey: conversationPreparationKey(userId, workspaceId, environmentKey, conversationId) }),
  });
  const current = preparation.isFetchedAfterMount && !preparation.isError ? preparation.data : undefined;
  const resources = current?.resources ?? [];
  const ready = resources.filter(resource => resource.state === "ready").length;
  const scope = `${userId}\u0000${workspaceId}\u0000${environmentKey}\u0000${conversationId}`;
  useEffect(() => {
    if (!preparation.verifiedReady || !onReady || notifiedReadyScope.current === scope) return;
    notifiedReadyScope.current = scope;
    onReady();
  }, [onReady, preparation.verifiedReady, scope]);
  return <section className="m-auto flex w-full max-w-xl shrink-0 flex-col gap-5 px-6 py-8" aria-label={t("chat.preparation.title")}>
    <div className="space-y-2">
      <h2 className="text-base font-semibold text-foreground">{t("chat.preparation.title")}</h2>
      {!preparation.isError && <p className="text-sm leading-relaxed text-muted-foreground">{t(current?.state === "failed" ? "chat.preparation.blocked" : "chat.preparation.waiting")}</p>}
    </div>
    {current && <div className="flex items-center gap-3"><p role="status" aria-atomic="true" className="text-xs tabular-nums text-muted-foreground">{t("chat.preparation.count", { ready, total: resources.length })}{current.state === "failed" && <span className="sr-only"> · {t("chat.preparation.blocked")}</span>}</p><Progress className="h-1 w-24 shrink-0" aria-label={t("chat.preparation.title")} max={resources.length || 1} value={ready} /></div>}
    {(!preparation.isFetchedAfterMount || preparation.isPending) && <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground"><LoaderCircle aria-hidden="true" size={16} className="shrink-0 animate-spin motion-reduce:animate-none" />{t("chat.preparation.running")}</p>}
    {preparation.isError && <div role="alert" className="space-y-3"><p className="text-sm leading-relaxed text-foreground">{t("chat.preparation.readFailed")}</p><Button variant="outline" size="sm" onClick={() => void preparation.refetch()}>{t("chat.preparation.retryStatus")}</Button></div>}
    {current && <ol className="-mx-3 space-y-1">{resources.map(resource => <PreparationResource key={resource.id} resource={resource} retryPending={retry.isPending} onRetry={() => retry.mutate(resource)} />)}</ol>}
    {current?.state === "failed" && <Button variant="outline" size="sm" className="self-start" disabled={preparation.isFetching} onClick={() => void preparation.refetch()}>{t("chat.preparation.retryStatus")}</Button>}
    {retry.isError && <p role="alert" className="text-xs text-foreground">{t("chat.preparation.retryFailed")}</p>}
  </section>;
}

function PreparationResource({ resource, retryPending, onRetry }: { resource: ChatConversationPreparationResource; retryPending: boolean; onRetry: () => void }) {
  const { t } = useI18n();
  const failed = resource.state === "failed";
  const running = resource.state === "running";
  const repository = resource.kind === "repository";
  const cloning = repository && Boolean(resource.job || resource.progress);
  const Icon = resource.state === "ready" ? CircleCheck : failed ? CircleX : running ? LoaderCircle : Clock3;
  const iconClass = resource.state === "ready" ? "text-success" : failed ? "text-destructive" : running ? "animate-spin text-console-action motion-reduce:animate-none" : "text-muted-foreground";
  return <li aria-current={running ? "step" : undefined} className={`flex min-w-0 items-start gap-3 rounded-xl px-3 py-3 text-sm ${running || failed ? "bg-muted/50" : ""}`}>
    <Icon aria-hidden="true" size={16} className={`mt-0.5 shrink-0 ${iconClass}`} />
    <div className="min-w-0 flex-1 space-y-1.5">
      <div className="flex items-baseline justify-between gap-4">
        <p className="min-w-0 font-medium text-foreground">{resource.kind === "environment" ? t("chat.preparation.environment") : resource.kind === "workspace" ? t("chat.preparation.workspace") : t(cloning ? "chat.preparation.clone" : "chat.preparation.repository")}</p>
        <p className={`shrink-0 text-xs ${failed ? "text-foreground" : running ? "text-console-action" : "text-muted-foreground"}`}>{t(cloning ? `chat.preparation.cloneState.${resource.state}` : `chat.preparation.${resource.state}`)}</p>
      </div>
      {repository && <p className="truncate text-xs text-muted-foreground" title={resource.name}>{preparationRepositoryName(resource.name)}</p>}
      {running && resource.progress && <p className="text-xs tabular-nums text-muted-foreground">{preparationStageLabel(resource.progress.stage, t)}{typeof resource.progress.percent === "number" ? ` ${resource.progress.percent}%` : ""}</p>}
      {running && <Progress className="h-1 max-w-48" aria-label={resource.name || t("chat.preparation.repository")} max={100} value={resource.progress?.percent} />}
      {failed && <p className="text-xs leading-relaxed text-foreground">{resource.errorCode?.startsWith("thread_") ? t("chat.preparation.restoreWorkspace") : resource.kind === "repository" ? cloneErrorMessage(resource.errorCode, t("chat.preparation.failed"), t) : t("chat.preparation.failed")}</p>}
      {repository && <RepositoryPreparationDetails key={resource.job?.id || resource.progress?.id || resource.id} resource={resource} />}
      {failed && resource.kind === "repository" && !resource.errorCode?.startsWith("thread_") && <Button variant="outline" size="sm" disabled={retryPending || !resource.job?.retryInput} onClick={onRetry}>{resource.job?.retryInput ? t("chat.preparation.retryResource") : t("chat.preparation.retryUnavailable")}</Button>}
    </div>
  </li>;
}
