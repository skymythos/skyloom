import { Link } from "react-router-dom";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import { useDeleteManagedAgent, useManagedAgentUsage } from "../../lib/autopilot/queries";
import { describeError } from "../../lib/query-feedback";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { useI18n } from "../use-i18n";
import { useAgentsHref } from "./primitives";

/** Managed Agent 删除确认弹窗：校验引用关系并阻断删除仍在使用的智能体。 */
export function ManagedAgentDeleteDialog({
  workspaceId,
  agent,
  onClose,
  onDeleted,
}: {
  workspaceId: string;
  agent: AutopilotManagedAgent | null;
  onClose: () => void;
  onDeleted?: (agent: AutopilotManagedAgent) => void;
}) {
  const { t } = useI18n();
  const href = useAgentsHref();
  const deleteMutation = useDeleteManagedAgent(workspaceId);
  const usage = useManagedAgentUsage(workspaceId, agent?.id);
  const inUse = Boolean(usage.data?.total);

  return (
    <Dialog
      open={agent !== null}
      tone="danger"
      title={t("autopilot.agents.deleteTitle")}
      busy={deleteMutation.isPending}
      closeDisabled={deleteMutation.isPending}
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" disabled={deleteMutation.isPending} onClick={onClose}>
            {t("autopilot.agents.deleteCancel")}
          </Button>
          <Button
            variant="destructive"
            disabled={deleteMutation.isPending || !usage.isSuccess || inUse}
            onClick={() => {
              if (!agent) return;
              const target = agent;
              deleteMutation.mutate(
                { agentId: target.id },
                {
                  onSuccess: () => {
                    onDeleted?.(target);
                  },
                },
              );
            }}
          >
            {t("autopilot.agents.deleteConfirm")}
          </Button>
        </>
      }
    >
      <p className="text-sm text-foreground">
        {agent ? t("autopilot.agents.deleteDescription", { name: agent.name }) : ""}
      </p>
      {agent && usage.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
      {usage.isError && (
        <p role="alert" className="flex items-center gap-2 text-xs text-destructive">
          {describeError(usage.error, { t }).message}
          <Button type="button" variant="outline" size="sm" onClick={() => void usage.refetch()}>
            {t("common.retry")}
          </Button>
        </p>
      )}
      {inUse && agent && (
        <div role="status" className="flex flex-wrap items-center gap-2 text-xs text-warning">
          {t("autopilot.publish.deleteInUse", { count: usage.data?.total ?? 0 })}
          <Button asChild variant="link" size="inline">
            <Link to={href(`managed/${agent.id}?tab=versions&usage=open`)} onClick={onClose}>{t("autopilot.publish.usage")}</Link>
          </Button>
        </div>
      )}
    </Dialog>
  );
}
