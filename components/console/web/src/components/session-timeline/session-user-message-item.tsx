import { useEffect, useState } from "react";
import { LoaderCircle, Zap } from "lucide-react";
import type { SessionMessageModel, TaskEvent } from "../../lib/types";
import type { Translator } from "../../lib/i18n";
import { cn, formatTime } from "../../lib/utils";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { Textarea } from "../ui/textarea";
import { ChatUserMessage } from "../chat-message-presentation";
import { ChatMessageReferenceActions, ChatReferencedMessageBody } from "../chat-message-reference-actions";

export function useSessionUserMessageEdit({
  assistantScope,
  canSend,
  fusionResume,
  sending,
  onSend,
  onResume,
  t,
}: {
  assistantScope: string;
  canSend: boolean;
  fusionResume: boolean;
  sending: boolean;
  onSend: (message: string, force: boolean, model?: SessionMessageModel) => Promise<void>;
  onResume?: (message: string) => Promise<void> | void;
  t: Translator;
}) {
  const [editingEventKey, setEditingEventKey] = useState<string | null>(null);
  const [editingText, setEditingText] = useState("");
  const [editError, setEditError] = useState("");
  const [editPending, setEditPending] = useState(false);

  useEffect(() => {
    setEditingEventKey(null);
    setEditingText("");
    setEditError("");
  }, [assistantScope]);

  const canEditUserEvent = Boolean((canSend || fusionResume) && !sending && !editPending);

  const startEditing = (key: string, initialText: string) => {
    setEditingEventKey(key);
    setEditingText(initialText);
    setEditError("");
  };

  const changeEditingText = (value: string) => {
    setEditingText(value);
    setEditError("");
  };

  const cancelEditing = () => {
    setEditingEventKey(null);
    setEditError("");
  };

  const submitEditing = async () => {
    const trimmed = editingText.trim();
    if (!trimmed || sending || editPending) return;
    setEditPending(true);
    setEditError("");
    try {
      if (canSend) {
        await onSend(trimmed, false);
      } else if (fusionResume && onResume) {
        await onResume(trimmed);
      }
      setEditingEventKey(null);
      setEditingText("");
    } catch {
      setEditError(t("chat.reference.editFailed"));
    } finally {
      setEditPending(false);
    }
  };

  return {
    editingEventKey,
    editingText,
    editError,
    editPending,
    canEditUserEvent,
    startEditing,
    changeEditingText,
    cancelEditing,
    submitEditing,
  };
}

export function SessionUserMessageItem({
  event,
  showMessageUi = true,
  onEditMessage,
  isEditing = false,
  editingText = "",
  editError = "",
  editPending = false,
  onChangeEditingText,
  onCancelEditing,
  onSubmitEditing,
}: {
  event: TaskEvent;
  showMessageUi?: boolean;
  onEditMessage?: () => void;
  isEditing?: boolean;
  editingText?: string;
  editError?: string;
  editPending?: boolean;
  onChangeEditingText?: (value: string) => void;
  onCancelEditing?: () => void;
  onSubmitEditing?: () => void;
}) {
  const { language, t } = useI18n();
  const isPending = event.type === "session.message.pending";
  const isDropped = event.type === "session.message.dropped";
  const dataAttrs = isPending || isDropped
    ? { "data-slot": "pending-event", "data-message-state": isDropped ? "dropped" : "pending" }
    : {};
  const bubble = (
    <div className="rounded-xl bg-info/10 px-3.5 py-2.5 text-sm leading-6 text-foreground">
      <p className="whitespace-pre-wrap break-words">{event.message}</p>
      {(isPending || isDropped) && (
        <span className={cn("mt-1 flex items-center gap-1 text-xs text-muted-foreground", isDropped && "text-destructive")}>
          {isDropped ? <Zap className="shrink-0" size={14} /> : <LoaderCircle className="animate-spin shrink-0" size={14} />}
          {isDropped ? t("chat.interface.notDelivered") : t("chat.interface.pending")}
        </span>
      )}
    </div>
  );
  if (!showMessageUi) {
    return <ChatUserMessage {...dataAttrs} time={formatTime(event.at, language)}>{bubble}</ChatUserMessage>;
  }
  return (
    <ChatUserMessage
      {...dataAttrs}
      className="group/message rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-ring"
      tabIndex={0}
      time={formatTime(event.at, language)}
    >
      {isEditing ? (
        <SessionUserMessageEditor
          editingText={editingText}
          editError={editError}
          editPending={editPending}
          onChangeEditingText={onChangeEditingText}
          onCancelEditing={onCancelEditing}
          onSubmitEditing={onSubmitEditing}
        />
      ) : (
        <ChatReferencedMessageBody role="user" actions={<ChatMessageReferenceActions text={event.message ?? ""} messageRole="user" editLabel={t("chat.reference.editAppendMessage")} onEdit={isPending ? undefined : onEditMessage} />}>
          {bubble}
        </ChatReferencedMessageBody>
      )}
    </ChatUserMessage>
  );
}

function SessionUserMessageEditor({
  editingText,
  editError,
  editPending,
  onChangeEditingText,
  onCancelEditing,
  onSubmitEditing,
}: {
  editingText: string;
  editError: string;
  editPending: boolean;
  onChangeEditingText?: (value: string) => void;
  onCancelEditing?: () => void;
  onSubmitEditing?: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="grid w-full min-w-64 gap-2" data-slot="session-user-message-editor">
      <Textarea
        aria-label={t("chat.reference.editAppendMessage")}
        placeholder={t("chat.reference.editAppendPlaceholder")}
        value={editingText}
        disabled={editPending}
        rows={3}
        onChange={(e) => onChangeEditingText?.(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") { e.preventDefault(); if (!editPending) onCancelEditing?.(); return; }
          if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
            e.preventDefault();
            if (!editPending && editingText.trim()) onSubmitEditing?.();
          }
        }}
      />
      {editError && <p role="alert" className="text-xs text-destructive">{editError}</p>}
      <div className="flex flex-wrap items-center justify-end gap-2">
        <Button type="button" variant="ghost" size="sm" disabled={editPending} onClick={onCancelEditing}>
          {t("chat.reference.editCancel")}
        </Button>
        <Button type="button" size="sm" disabled={editPending || !editingText.trim()} onClick={onSubmitEditing}>
          {editPending && <LoaderCircle className="size-3.5 motion-safe:animate-spin" aria-hidden="true" />}
          {t("chat.reference.editSaveAppend")}
        </Button>
      </div>
    </div>
  );
}
