import { LoaderCircle } from "lucide-react";
import { cn } from "../lib/utils";
import { useI18n } from "./use-i18n";

export type AgentThinkingPhase = "thinking" | "queued" | "runningTools";

export function AgentThinkingStatus({
  phase = "thinking",
  label,
  className,
}: {
  phase?: AgentThinkingPhase;
  label?: string;
  className?: string;
}) {
  const { t } = useI18n();
  const text = label ?? t(
    phase === "queued"
      ? "chat.execution.status.queuedThinking"
      : phase === "runningTools"
        ? "chat.execution.status.runningTools"
        : "chat.execution.status.thinking",
  );
  return (
    <div
      data-slot="agent-thinking-status"
      data-phase={phase}
      role="status"
      aria-live="polite"
      className={cn("inline-flex items-center gap-2 py-1 text-xs text-muted-foreground", className)}
    >
      <LoaderCircle className="size-3.5 shrink-0 motion-safe:animate-spin" aria-hidden="true" />
      <span>{text}</span>
    </div>
  );
}
