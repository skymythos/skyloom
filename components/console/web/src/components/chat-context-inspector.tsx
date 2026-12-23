import { useQuery } from "@tanstack/react-query";
import { useI18n } from "./use-i18n";
import { ContextObservationView } from "./observability/context-observation-view";
import { resolveObservabilityRunByTask } from "../lib/http-api";

/** SkyBot 聊天 Inspector 的上下文 Tab：按当前 Turn 的 observability taskId 找 run。 */
export function ChatContextInspector({ workspaceId, taskId }: { workspaceId: string; taskId?: string }) {
  const { t } = useI18n();
  const runQuery = useQuery({
    queryKey: ["chat-context-run", workspaceId, taskId],
    queryFn: () => resolveObservabilityRunByTask(workspaceId, taskId!),
    enabled: Boolean(workspaceId && taskId),
    retry: false,
  });
  if (!taskId) {
    return <p className="p-3 text-xs text-muted-foreground">{t("contextObservation.chatUnavailable")}</p>;
  }
  if (runQuery.isPending) {
    return <p role="status" className="p-3 text-xs text-muted-foreground">{t("contextObservation.loading")}</p>;
  }
  if (runQuery.isError || !runQuery.data) {
    return <p className="p-3 text-xs text-muted-foreground">{t("contextObservation.chatUnavailable")}</p>;
  }
  return (
    <ContextObservationView
      compact
      workspaceId={workspaceId}
      runId={runQuery.data.runId}
      taskId={taskId}
    />
  );
}
