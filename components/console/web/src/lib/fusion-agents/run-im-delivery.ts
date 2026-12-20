import type { CoworkRunDeliveryStatus } from "../../api/generated/models";
import type { RunDetail, RunStatus } from "./contract";

/** 页面与 API 共用投递状态；试运行也提前显示已跳过。 */
export type ImDeliveryDisplayStatus = CoworkRunDeliveryStatus;

export interface ImDeliveryView {
  status: ImDeliveryDisplayStatus;
  attempts?: number;
  lastError?: string;
}

const TERMINAL: RunStatus[] = ["succeeded", "failed", "canceled"];

/** 有冻结去向时才展示投递行；试运行视为跳过投递。 */
export function resolveImDeliveryView(run: Pick<RunDetail, "trial" | "deliverTo" | "status" | "delivery">): ImDeliveryView | null {
  if (!run.deliverTo) return null;
  if (run.trial) return { status: "skipped" };
  if (!TERMINAL.includes(run.status)) return { status: "pending", attempts: 0 };
  if (!run.delivery) return { status: "pending" };
  return {
    status: run.delivery.status,
    attempts: run.delivery.attempts,
    lastError: run.delivery.lastError,
  };
}

export const IM_DELIVERY_TONE: Record<ImDeliveryDisplayStatus, string> = {
  pending: "text-warning",
  sent: "text-success",
  failed: "text-destructive",
  skipped: "text-muted-foreground",
};

export const IM_DELIVERY_DOT: Record<ImDeliveryDisplayStatus, string> = {
  pending: "bg-warning",
  sent: "bg-success",
  failed: "bg-destructive",
  skipped: "bg-muted-foreground",
};

const DELIVERY_ERROR_PREVIEW_MAX = 96;

export type DeliveryFailureCopyKey =
  | "agents.runs.delivery.errorTargetUnavailable"
  | "agents.runs.delivery.errorUserUnavailable"
  | "agents.runs.delivery.errorRecipientScope"
  | "agents.runs.delivery.errorRecipientBlocked"
  | "agents.runs.delivery.errorCrossTenant"
  | "agents.runs.delivery.errorGeneric";

const FAILURE_HEADLINES: { match: string; key: DeliveryFailureCopyKey }[] = [
  { match: "deliverTo is not an enabled group binding", key: "agents.runs.delivery.errorTargetUnavailable" },
  { match: "deliverTo is not a known user", key: "agents.runs.delivery.errorUserUnavailable" },
  { match: "230013", key: "agents.runs.delivery.errorRecipientScope" },
  { match: "230053", key: "agents.runs.delivery.errorRecipientBlocked" },
  { match: "230038", key: "agents.runs.delivery.errorCrossTenant" },
];

/** 失败投递的可读标题与原始错误（与 Run 详情失败原因区相同分层）。 */
export function deliveryFailureCopy(lastError: string | undefined): { headlineKey: DeliveryFailureCopyKey; technical?: string } {
  const raw = lastError?.trim();
  if (!raw) return { headlineKey: "agents.runs.delivery.errorGeneric" };
  const known = FAILURE_HEADLINES.find((item) => raw.includes(item.match));
  return { headlineKey: known?.key ?? "agents.runs.delivery.errorGeneric", technical: raw };
}

export function truncateDeliveryError(raw: string, max = DELIVERY_ERROR_PREVIEW_MAX): { display: string; title?: string } {
  if (raw.length <= max) return { display: raw };
  return { display: `${raw.slice(0, max - 1)}…`, title: raw };
}
