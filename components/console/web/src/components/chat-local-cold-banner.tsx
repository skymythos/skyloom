import type { StoredOutboxMutation } from "../lib/local-chat-store/protocol";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

const OUTBOX_LABEL_KEY: Record<StoredOutboxMutation["status"], Parameters<ReturnType<typeof useI18n>["t"]>[0]> = {
  local_pending: "chat.outbox.localPending",
  submitting: "chat.outbox.submitting",
  server_waking: "chat.outbox.submitting",
  retry_scheduled: "chat.outbox.retrying",
  failed: "chat.outbox.failed",
};

export interface ChatOutboxStatusProps {
  item: StoredOutboxMutation;
  disabled?: boolean;
  onRetry: () => void;
  onCancel: () => void;
}

export function ChatOutboxStatus({ item, disabled, onRetry, onCancel }: ChatOutboxStatusProps) {
  const { t } = useI18n();
  const canRecover = item.status === "failed" || item.status === "retry_scheduled";
  const label = t(OUTBOX_LABEL_KEY[item.status]);
  return (
    <div
      role={item.status === "failed" ? "alert" : "status"}
      className="mt-1.5 flex max-w-full flex-wrap items-center justify-end gap-2 text-xs text-muted-foreground"
    >
      <span className={item.status === "failed" ? "text-destructive" : undefined}>
        {item.status === "failed" && item.failureMessage ? `${label}：${item.failureMessage}` : label}
      </span>
      {canRecover && (
        <>
          <Button type="button" variant="ghost" size="sm" disabled={disabled} onClick={onRetry}>
            {t("chat.workspaceChatPage.retry")}
          </Button>
          <Button type="button" variant="ghost" size="sm" disabled={disabled} onClick={onCancel}>
            {t("chat.outbox.cancel")}
          </Button>
        </>
      )}
    </div>
  );
}
