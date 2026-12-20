import {
  AlertTriangle,
  CircleHelp,
  CirclePause,
  ClipboardCheck,
  Clock3,
  GitBranch,
  LoaderCircle,
  MessageCircle,
  MessageCircleQuestion,
  ShieldAlert,
  type LucideIcon,
} from "lucide-react";
import type { SidebarStatusCounts, SidebarThreadStatus } from "../lib/sidebar-thread-status";

export const SIDEBAR_STATUS_ICONS: Record<SidebarThreadStatus, LucideIcon> = {
  waiting_input: MessageCircleQuestion,
  awaiting_approval: ShieldAlert,
  review: ClipboardCheck,
  stopped: CirclePause,
  unknown: CircleHelp,
  running: LoaderCircle,
  preparing: LoaderCircle,
  queued: Clock3,
  blocked: AlertTriangle,
  failed: AlertTriangle,
  user: MessageCircle,
  agent: GitBranch,
};

export const SIDEBAR_STATUS_ICON_TONES: Partial<Record<SidebarThreadStatus, string>> = {
  running: "animate-spin motion-reduce:animate-none text-info",
  preparing: "animate-spin motion-reduce:animate-none text-info",
  queued: "text-info",
  waiting_input: "text-warning",
  awaiting_approval: "text-approval",
  review: "text-review",
  blocked: "text-destructive",
  failed: "text-destructive",
};

export type SidebarStatusTagKey =
  | "chat.sidebar.tag.failed"
  | "chat.sidebar.tag.blocked"
  | "chat.sidebar.tag.waiting_input"
  | "chat.sidebar.tag.awaiting_approval"
  | "chat.sidebar.tag.review";

export const SIDEBAR_STATUS_TAGS: Partial<Record<SidebarThreadStatus, { key: SidebarStatusTagKey; tone: string }>> = {
  failed: { key: "chat.sidebar.tag.failed", tone: "bg-destructive-soft text-destructive" },
  blocked: { key: "chat.sidebar.tag.blocked", tone: "bg-destructive-soft text-destructive" },
  waiting_input: { key: "chat.sidebar.tag.waiting_input", tone: "bg-warning-soft text-warning" },
  awaiting_approval: { key: "chat.sidebar.tag.awaiting_approval", tone: "bg-approval-soft text-approval" },
  review: { key: "chat.sidebar.tag.review", tone: "bg-review-soft text-review" },
};

export type SidebarBadgeLabels = {
  failed: (count: number) => string;
  approval: (count: number) => string;
  waiting: (count: number) => string;
  review?: (count: number) => string;
  running: (count: number) => string;
};

export function SidebarStatusBadges({
  counts,
  labels,
}: {
  counts: SidebarStatusCounts;
  labels: SidebarBadgeLabels;
}) {
  const { failedCount, approvalCount, waitingCount, reviewCount, runningCount } = counts;
  const hasBadges = failedCount > 0 || approvalCount > 0 || waitingCount > 0 || (reviewCount > 0 && Boolean(labels.review)) || runningCount > 0;
  if (!hasBadges) return null;
  return (
    <span className="flex shrink-0 items-center gap-0.5">
      {failedCount > 0 && (
        <span
          className="shrink-0 rounded-full bg-destructive-soft px-1 py-0.5 text-3xs font-semibold leading-none tabular-nums text-destructive"
          aria-label={labels.failed(failedCount)}
        >
          {failedCount}
        </span>
      )}
      {approvalCount > 0 && (
        <span
          className="shrink-0 rounded-full bg-approval-soft px-1 py-0.5 text-3xs font-semibold leading-none tabular-nums text-approval"
          aria-label={labels.approval(approvalCount)}
        >
          {approvalCount}
        </span>
      )}
      {waitingCount > 0 && (
        <span
          className="shrink-0 rounded-full bg-warning-soft px-1 py-0.5 text-3xs font-semibold leading-none tabular-nums text-warning"
          aria-label={labels.waiting(waitingCount)}
        >
          {waitingCount}
        </span>
      )}
      {reviewCount > 0 && labels.review && (
        <span
          className="shrink-0 rounded-full bg-review-soft px-1 py-0.5 text-3xs font-semibold leading-none tabular-nums text-review"
          aria-label={labels.review(reviewCount)}
        >
          {reviewCount}
        </span>
      )}
      {runningCount > 0 && (
        <span
          className="shrink-0 rounded-full bg-info-soft px-1 py-0.5 text-3xs font-semibold leading-none tabular-nums text-info"
          aria-label={labels.running(runningCount)}
        >
          {runningCount}
        </span>
      )}
    </span>
  );
}
