import { Check, LocateFixed, ShieldAlert, X } from "lucide-react";
import type { ChatConversationTurn } from "../../lib/types";
import type { ACPProjection } from "../../components/agent-acp-frames";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";

export type PendingApprovalItem = {
  turnId: string;
  permission: ACPProjection["permissions"][number];
};

type PendingTurnState = Pick<ChatConversationTurn, "id" | "status" | "failureCode">;

function turnCanHoldPendingPermission(turn: PendingTurnState | undefined): boolean {
  if (!turn) return true;
  if (turn.status === "running" || turn.status === "queued") return true;
  return turn.status === "failed" && turn.failureCode === "permission_interrupted";
}

/** 汇总当前会话中仍未决议且归属于活跃/待恢复轮次的权限请求，供输入框上方粘性提示条使用。 */
export function collectPendingApprovals(
  projectionByTurn: ReadonlyMap<string, ACPProjection> | undefined,
  turns: readonly PendingTurnState[] | undefined,
  resolvedPermissionIds: ReadonlySet<string>,
  supersededTurnIds?: ReadonlySet<string>,
): PendingApprovalItem[] {
  if (!projectionByTurn?.size) return [];
  const turnById = new Map((turns ?? []).map((turn) => [turn.id, turn]));
  const items: PendingApprovalItem[] = [];
  for (const [turnId, projection] of projectionByTurn.entries()) {
    if (!projection.permissions.length || supersededTurnIds?.has(turnId)) continue;
    if (turns?.length && !turnCanHoldPendingPermission(turnById.get(turnId))) continue;
    for (const permission of projection.permissions) {
      if (!resolvedPermissionIds.has(permission.id)) {
        items.push({ turnId, permission });
      }
    }
  }
  return items;
}

export function ChatPendingApprovalBanner({
  approvals,
  pendingPermissionId,
  disabled = false,
  onPermission,
  onLocate,
}: {
  approvals: readonly PendingApprovalItem[];
  pendingPermissionId?: string;
  disabled?: boolean;
  onPermission: (input: { turnId: string; requestId: string; optionId: string }) => void;
  onLocate?: (turnId: string, requestId: string) => void;
}) {
  const { t } = useI18n();
  const current = approvals[0];
  if (!current) return null;
  const { turnId, permission } = current;
  const primaryAllow = permission.options.find((option) => option.kind.startsWith("allow"));
  const primaryReject = permission.options.find((option) => !option.kind.startsWith("allow"));
  const busy = disabled || pendingPermissionId === permission.id;
  const remaining = approvals.length - 1;
  const showReason = Boolean(permission.reason && permission.reason !== permission.title && !permission.title.includes(permission.reason));

  return (
    <div
      role="region"
      data-slot="pending-approval-banner"
      aria-label={t("chat.pendingApprovalBanner.regionLabel")}
      className="mb-2 flex min-w-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-warning bg-warning-soft px-3 py-2 text-xs"
    >
      <div className="flex min-w-0 flex-1 items-start gap-2">
        <ShieldAlert size={15} aria-hidden="true" className="mt-0.5 shrink-0 text-warning" />
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <Badge tone="warning">{t("chat.pendingApprovalBanner.title")}</Badge>
            <span className="min-w-0 truncate font-medium text-foreground" title={permission.title}>
              {t("chat.pendingApprovalBanner.summary", { value1: permission.title })}
            </span>
            {remaining > 0 && (
              <span className="shrink-0 text-muted-foreground">
                {t("chat.pendingApprovalBanner.moreCount", { count: remaining })}
              </span>
            )}
          </div>
          {showReason && (
            <p className="mt-0.5 truncate text-muted-foreground" title={permission.reason}>
              {permission.reason}
            </p>
          )}
        </div>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-1.5">
        {primaryAllow && (
          <Button
            type="button"
            variant="default"
            size="xs"
            disabled={busy}
            onClick={() => onPermission({ turnId, requestId: permission.id, optionId: primaryAllow.id })}
          >
            <Check size={13} aria-hidden="true" />
            {t("chat.pendingApprovalBanner.quickAllow")}
          </Button>
        )}
        {primaryReject && (
          <Button
            type="button"
            variant="outline"
            size="xs"
            disabled={busy}
            onClick={() => onPermission({ turnId, requestId: permission.id, optionId: primaryReject.id })}
          >
            <X size={13} aria-hidden="true" />
            {t("chat.pendingApprovalBanner.quickReject")}
          </Button>
        )}
        {onLocate && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => onLocate(turnId, permission.id)}
          >
            <LocateFixed size={13} aria-hidden="true" />
            {t("chat.pendingApprovalBanner.locate")}
          </Button>
        )}
      </div>
    </div>
  );
}
