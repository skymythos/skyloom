import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "./console-state-provider";
import { createContext, useContext, useState, type ReactNode } from "react";
import { cancelChatProjectDispatch, decideChatProjectDispatch, listChatProjectDispatches, type ThreadDispatchOperation } from "../api/chat-projects";
import { executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { formatTranslatedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import { Button } from "./ui/button";
import { ChevronRight } from "lucide-react";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";

const DispatchScope = createContext<{ data?: ThreadDispatchOperation[]; error: boolean; retry: () => void } | null>(null);
export function useProjectThreadDispatchStatus() {
  return useContext(DispatchScope);
}
/** 每个项目面板只轮询一次，卡片和详情共享同一读取结果。 */
export function ProjectThreadDispatchScope({ workspaceId, projectId, parentConversationId, environment, children }: { workspaceId: string; projectId: string; parentConversationId: string; environment: ExecutionEnvironment; children: ReactNode }) {
  const active = Boolean(parentConversationId);
  const query = useQuery({ queryKey: ["chat-project-dispatches", workspaceId, executionEnvironmentKey(environment), projectId, parentConversationId], queryFn: () => listChatProjectDispatches(workspaceId, projectId, parentConversationId, environment), enabled: active, retry: false, refetchOnMount: "always", refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => active }) });
  const data = active && query.isFetchedAfterMount && query.isSuccess ? query.data : undefined;
  return <DispatchScope.Provider value={{ data, error: query.isError, retry: () => { void query.refetch(); } }}>{children}</DispatchScope.Provider>;
}
export function ProjectThreadDispatches({ workspaceId, projectId, parentConversationId, environment, threadId, threadIds = [], presentation = "full", onDecided }: { threadId?: string; threadIds?: string[]; workspaceId: string; projectId: string; parentConversationId: string; environment: ExecutionEnvironment; presentation?: "compact" | "full"; onDecided?: () => void }) {
  const { t } = useI18n();
  const sharedScope = useContext(DispatchScope);
  const scope = executionEnvironmentKey(environment);
  const queryKey = ["chat-project-dispatches", workspaceId, scope, projectId, parentConversationId];
  const client = useQueryClient();
  const operations = useQuery({ queryKey, queryFn: () => listChatProjectDispatches(workspaceId, projectId, parentConversationId, environment), enabled: !sharedScope, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: () => !sharedScope }) });
  // 已受理执行由 Thread 行的状态与进展表达，完整派发记录仅在详情中展示。
  const attention = operations.data?.filter(operation => !["settled", "cancelled", "rejected"].includes(operation.phase) && ((Boolean(threadId) && presentation === "full") || operation.phase !== "accepted") && (threadId ? operation.threadId === threadId : !operation.threadId || !threadIds.includes(operation.threadId))) ?? [];
  const refresh = () => { void client.invalidateQueries({ queryKey }); void client.invalidateQueries({ queryKey: ["chat-project-threads", workspaceId, scope, projectId] }); void client.invalidateQueries({ queryKey: ["chat-project-workbench", workspaceId] }); onDecided?.(); };
  if (operations.isError) return presentation === "compact" && threadId ? null : <div role="alert" className="mb-3 space-y-2 text-xs"><p>{t("chat.threads.dispatch.loadFailed")}</p><Button variant="outline" size="xs" onClick={() => void operations.refetch()}>{t("common.retry")}</Button></div>;
  if ((sharedScope && !sharedScope.data) || !attention.length) return null;
  if (presentation === "compact") return <section className="min-w-0 space-y-2" aria-label={t("chat.threads.dispatch.title")}>{attention.map(operation => <DisclosureRoot key={operation.id} className="group min-w-0">
    <DisclosureTrigger asChild><Button variant="ghost" size="xs" className="h-auto max-w-full justify-start gap-1 px-0 text-xs text-muted-foreground"><ChevronRight className="size-3 shrink-0 group-data-[state=open]:rotate-90" /><span className="truncate">{!threadId && `${operation.title || operation.workItemId} · `}{t(`chat.threads.dispatch.phase.${operation.phase}`)}</span></Button></DisclosureTrigger>
    <DisclosureContent className="pt-2"><DispatchCard operation={operation} environment={environment} onChanged={refresh} /></DisclosureContent>
  </DisclosureRoot>)}</section>;
  return <section className="mb-4 min-w-0 space-y-3" aria-label={t("chat.threads.dispatch.title")}><h3 className="text-xs font-semibold">{t("chat.threads.dispatch.title")}</h3>{attention.map(operation => <DispatchCard key={operation.id} operation={operation} environment={environment} onChanged={refresh} />)}</section>;
}
export function DispatchCard({ operation, environment, onChanged }: { operation: ThreadDispatchOperation; environment: ExecutionEnvironment; onChanged: () => void }) {
  const { t } = useI18n();
  // 轮询可提示新版本，不能替换用户正在审阅的冻结内容。
  const [snapshot, setSnapshot] = useState(operation);
  const identity = useProjectCommandIdentity();
  const stale = snapshot.revision !== operation.revision || snapshot.requestSha256 !== operation.requestSha256;
  const decision = useMutation({ mutationFn: (action: "approve" | "reject" | "cancel") => {
    const payload = { workspaceId: snapshot.workspaceId, projectId: snapshot.projectId, parentConversationId: snapshot.parentConversationId, workItemId: snapshot.workItemId, operationRevision: snapshot.operationRevision, expectedRevision: snapshot.revision, requestSha256: snapshot.requestSha256 };
    const command = { ...payload, idempotencyKey: identity.key(`dispatch-${action}`, payload) };
    return action === "cancel" ? cancelChatProjectDispatch(command, environment) : decideChatProjectDispatch({ ...command, decision: action }, environment);
  }, onSuccess: onChanged });
  const awaiting = snapshot.phase === "awaiting_approval";
  return <article className="min-w-0 space-y-3 rounded-md border border-border p-3 text-xs leading-6" aria-label={snapshot.title || snapshot.workItemId}>
    <h4 className="break-words font-semibold">{snapshot.title || snapshot.workItemId}</h4>
    <p className="whitespace-pre-wrap break-words">{snapshot.objective}</p>
    {snapshot.context && <details><summary>{t("chat.threads.dispatch.context")}</summary><p className="whitespace-pre-wrap break-words">{snapshot.context}</p></details>}
    <dl className="space-y-2"><div><dt className="text-muted-foreground">{t("chat.threads.dispatch.phase")}</dt><dd>{t(`chat.threads.dispatch.phase.${snapshot.phase}`)}</dd></div><div><dt className="text-muted-foreground">{t("chat.threads.repositories")}</dt><dd className="break-all">{snapshot.repositories?.join(", ") || t("chat.threads.noRepositories")}</dd></div><div><dt className="text-muted-foreground">{t("chat.threads.execution")}</dt><dd>{snapshot.runtimeId} {snapshot.modelRef?.model}</dd></div><div><dt className="text-muted-foreground">{t("chat.threads.dispatch.revision")}</dt><dd>{snapshot.operationRevision} / {snapshot.revision}</dd></div><div><dt className="text-muted-foreground">{t("chat.threads.dispatch.digest")}</dt><dd className="break-all font-mono text-2xs">{snapshot.requestSha256}</dd></div></dl>
    {snapshot.acceptanceCriteria?.length ? <ul className="list-inside list-disc">{snapshot.acceptanceCriteria.map((criterion, index) => <li key={index}>{criterion}</li>)}</ul> : null}
    {snapshot.failureMessage && <p>{snapshot.failureMessage}</p>}
    {stale && <p role="status">{t("chat.threads.dispatch.changed")}</p>}
    {decision.isError && <p role="alert" className="text-destructive">{formatTranslatedError(t, decision.error)}</p>}
    <div className="flex flex-wrap gap-2">{stale ? <Button variant="outline" size="xs" disabled={decision.isPending} onClick={() => { setSnapshot(operation); decision.reset(); }}>{t("chat.threads.dispatch.recheck")}</Button> : <>{awaiting && <><Button size="xs" disabled={decision.isPending} onClick={() => decision.mutate("approve")}>{t("chat.threads.dispatch.approve")}</Button><Button variant="outline" size="xs" disabled={decision.isPending} onClick={() => decision.mutate("reject")}>{t("chat.threads.dispatch.reject")}</Button></>}<Button variant="ghost" size="xs" disabled={decision.isPending || snapshot.phase === "cancel_requested" || snapshot.phase === "planned"} onClick={() => decision.mutate("cancel")}>{t("chat.threads.dispatch.cancel")}</Button></>}</div>
  </article>;
}
