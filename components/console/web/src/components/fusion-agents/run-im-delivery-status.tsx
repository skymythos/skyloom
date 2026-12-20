import type { MessageKey } from "../../lib/i18n";
import {
  deliveryFailureCopy,
  IM_DELIVERY_DOT,
  IM_DELIVERY_TONE,
  truncateDeliveryError,
  type ImDeliveryDisplayStatus,
  type ImDeliveryView,
} from "../../lib/fusion-agents/run-im-delivery";
import { cn } from "../../lib/utils";
import { useI18n } from "../use-i18n";

const LABEL: Record<ImDeliveryDisplayStatus, MessageKey> = {
  pending: "agents.runs.delivery.pending",
  sent: "agents.runs.delivery.sent",
  failed: "agents.runs.delivery.failed",
  skipped: "agents.runs.delivery.skipped",
};

function RunImDeliveryStatusLabel({ view }: { view: ImDeliveryView }) {
  const { t } = useI18n();
  const tone = IM_DELIVERY_TONE[view.status];
  const dot = IM_DELIVERY_DOT[view.status];
  const label = t(LABEL[view.status]);
  return (
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap" role="status" aria-label={label}>
      <span className={cn("size-1.5 shrink-0 rounded-full", dot)} aria-hidden="true" />
      <span className={cn("font-semibold", tone)}>{label}</span>
    </span>
  );
}

function DeliveryStatusSubline({ view }: { view: ImDeliveryView }) {
  const { t } = useI18n();
  if (view.status === "failed") {
    const { headlineKey, technical } = deliveryFailureCopy(view.lastError);
    const headline = t(headlineKey);
    const raw = technical ? truncateDeliveryError(technical) : null;
    return (
      <div className="grid max-w-full gap-0.5 text-right">
        <span className="text-sm text-destructive">{headline}</span>
        {raw && (
          <span className="truncate text-xs text-muted-foreground" title={raw.title}>
            {raw.display}
          </span>
        )}
      </div>
    );
  }
  if (view.status === "pending" && view.lastError) {
    return <span className="text-xs text-muted-foreground">{t("agents.runs.delivery.retryScheduled", { error: view.lastError })}</span>;
  }
  if (view.status === "pending" && view.attempts != null && view.attempts > 0) {
    return <span className="text-xs text-muted-foreground">{t("agents.runs.delivery.attempts", { count: view.attempts })}</span>;
  }
  return null;
}

interface RunDeliverDestinationProps {
  groupName: string;
  view: ImDeliveryView;
}

function showDeliverySubline(view: ImDeliveryView): boolean {
  if (view.status === "failed") return true;
  if (view.status === "pending" && (view.lastError || (view.attempts ?? 0) > 0)) return true;
  return false;
}

/** Run 详情「去向」行：右侧「群 · 状态」，失败原因在下一行。 */
export function RunDeliverDestination({ groupName, view }: RunDeliverDestinationProps) {
  const { t } = useI18n();
  return (
    <div className="border-b border-border py-3 text-sm">
      <div className="flex items-baseline justify-between gap-x-4">
        <span className="shrink-0 text-xs font-medium text-muted-foreground">{t("agents.runs.detail.deliverDestination")}</span>
        <span className="inline-flex min-w-0 max-w-[min(100%,28rem)] items-center justify-end gap-x-1.5 text-sm">
          <span className="truncate font-medium text-foreground">{groupName}</span>
          <span className="shrink-0 text-muted-foreground" aria-hidden="true">·</span>
          <RunImDeliveryStatusLabel view={view} />
        </span>
      </div>
      {showDeliverySubline(view) && (
        <div className="mt-1 flex justify-end">
          <div className="min-w-0 max-w-[min(100%,28rem)]">
            <DeliveryStatusSubline view={view} />
          </div>
        </div>
      )}
    </div>
  );
}
