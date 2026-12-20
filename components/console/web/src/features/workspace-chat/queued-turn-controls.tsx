import { ChatMessageQueue, type QueuedComposerMessage } from "../../components/chat-message-queue";
import type { ChatConversationMessage, ChatConversationTurn } from "../../lib/types";

export function queuedTurnText(turn: ChatConversationTurn, messages: ChatConversationMessage[]): string {
  return turn.text?.trim() ? turn.text : messages.find((message) => message.id === turn.messageId)?.text ?? "";
}

export type QueuedTurnControlsProps = {
  turns: ChatConversationTurn[];
  messages: ChatConversationMessage[];
  pendingText: string;
  visibleText?: (value: string) => string;
  editingId: string;
  text: string;
  onEdit: (turn: ChatConversationTurn) => void;
  onTextChange: (value: string) => void;
  saving: boolean;
  onSave: (turn: ChatConversationTurn) => void;
  onInsert: (turn: ChatConversationTurn) => void;
  disabled?: boolean;
  onCancel: (turn: ChatConversationTurn) => void;
  onCancelEdit: () => void;
  onSidecar: (turn: ChatConversationTurn, trigger: HTMLButtonElement) => void;
};

export function QueuedTurnControls(props: QueuedTurnControlsProps) {
  const visible = props.visibleText ?? ((value: string) => value);
  const delivered = new Set(props.messages.filter(message => message.deliveredAt).map(message => message.id));
  const queued = props.turns
    .filter(turn => turn.status === "queued" && !delivered.has(turn.messageId))
    .sort((a, b) => (b.queuePriority ?? 0) - (a.queuePriority ?? 0));
  const items: QueuedComposerMessage[] = queued.map(turn => ({
    id: turn.id,
    text: visible(queuedTurnText(turn, props.messages)),
  }));
  if (props.pendingText) items.push({ id: "pending:request", text: props.pendingText, submitting: true });
  return (
    <ChatMessageQueue
      items={items}
      saving={props.saving}
      disabled={props.disabled}
      editing={props.editingId ? { id: props.editingId, text: props.text, onChange: props.onTextChange } : undefined}
      onInsert={id => { const turn = queued.find(item => item.id === id); if (turn) props.onInsert(turn); }}
      onEdit={id => { const turn = queued.find(item => item.id === id); if (turn) props.onEdit(turn); }}
      onSave={id => { const turn = queued.find(item => item.id === id); if (turn) props.onSave(turn); }}
      onRemove={id => { const turn = queued.find(item => item.id === id); if (turn) props.onCancel(turn); }}
      onCancelEdit={props.onCancelEdit}
      onSidecar={(id, trigger) => { const turn = queued.find(item => item.id === id); if (turn) props.onSidecar(turn, trigger); }}
    />
  );
}
