import type { MessageKey } from "../i18n";

export const MANAGED_SESSION_TERMINAL_STATUSES = new Set(["completed", "succeeded", "failed", "canceled"]);

export const MANAGED_SESSION_STATUS_BADGE: Readonly<
  Record<string, { label: MessageKey; tone: "info" | "success" | "warning" | "approval" | "destructive" | "muted" }>
> = {
  queued: { label: "autopilot.sessions.statusQueued", tone: "warning" },
  running: { label: "autopilot.sessions.statusRunning", tone: "info" },
  idle_warm: { label: "autopilot.sessions.statusIdleWarm", tone: "info" },
  idle_cold: { label: "autopilot.sessions.statusIdleCold", tone: "muted" },
  waiting_approval: { label: "autopilot.sessions.statusWaitingApproval", tone: "approval" },
  waiting: { label: "autopilot.sessions.statusWaiting", tone: "warning" },
  completed: { label: "autopilot.sessions.statusSucceeded", tone: "success" },
  succeeded: { label: "autopilot.sessions.statusSucceeded", tone: "success" },
  failed: { label: "autopilot.sessions.statusFailed", tone: "destructive" },
  canceled: { label: "autopilot.sessions.statusCanceled", tone: "muted" },
};
