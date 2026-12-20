import { useRef, useState, type KeyboardEvent } from "react";
import { ChevronDown, CornerDownRight, GitBranch, ListEnd, LoaderCircle, MoreHorizontal, PencilLine, Trash2 } from "lucide-react";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Textarea } from "./ui/textarea";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";

export interface QueuedComposerMessage {
  id: string;
  text: string;
  detail?: string;
  submitting?: boolean;
}

export interface ChatMessageQueueProps {
  items: QueuedComposerMessage[];
  editing?: { id: string; text: string; onChange: (value: string) => void };
  disabled?: boolean;
  saving?: boolean;
  onEdit: (id: string) => void;
  onSave: (id: string) => void;
  onCancelEdit: () => void;
  onRemove: (id: string) => void;
  onInsert?: (id: string) => void;
  onSidecar?: (id: string, trigger: HTMLButtonElement) => void;
}

// 数据与投递归入口持有；组件只管理披露、菜单和焦点，不另建发送队列。
export function ChatMessageQueue(props: ChatMessageQueueProps) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  if (!props.items.length) return null;
  const row = (item: QueuedComposerMessage, index: number) => <QueueRow key={item.id} {...props} item={item} index={index} open={open} />;
  return <TooltipProvider><DisclosureRoot asChild open={open} onOpenChange={setOpen}>
    <section data-slot="chat-message-queue" aria-label={t("chat.composer.queue")} className="relative z-0 mx-3 -mb-6 min-h-0 rounded-t-2xl border border-border bg-muted px-3 pt-2 pb-7">
      <span role="status" className="sr-only">{t("chat.composer.queued", { count: props.items.length })}</span>
      <ol aria-label={t("chat.composer.pendingMessages")} className="max-h-44 space-y-0.5 overflow-y-auto overscroll-contain">
        {row(props.items[0], 0)}
        <DisclosureContent asChild><li role="presentation"><ol aria-label={t("chat.composer.otherMessages")} className="space-y-0.5">{props.items.slice(1).map((item, index) => row(item, index + 1))}</ol></li></DisclosureContent>
      </ol>
    </section>
  </DisclosureRoot></TooltipProvider>;
}

type QueueRowProps = ChatMessageQueueProps & { item: QueuedComposerMessage; index: number; open: boolean };

function QueueRow(props: QueueRowProps) {
  const { t } = useI18n();
  const { item, index, editing, disabled, open } = props;
  const locked = Boolean(disabled || editing || item.submitting);
  const count = props.items.length;
  return <li className="min-w-0">
    {editing?.id === item.id ? <QueueEditor {...props} /> : <div className="flex min-w-0 items-center gap-2 px-1 py-1">
      {item.submitting ? <LoaderCircle aria-hidden className="size-3.5 shrink-0 motion-safe:animate-spin text-muted-foreground" /> : <ListEnd aria-hidden className="size-3.5 shrink-0 text-muted-foreground" />}
      <p className="min-w-0 flex-1 truncate text-sm leading-5" title={[item.text, item.detail].filter(Boolean).join("\n")}>{item.text || t("chat.composer.attachedMessage")}</p>
      <QueueRowCount index={index} count={count} open={open} disabled={Boolean(editing)} />
      <div className="flex shrink-0 items-center gap-0.5">
        {props.onInsert && <Button type="button" variant="ghost" size="xs" className="gap-1 px-1.5 font-normal text-muted-foreground" disabled={locked} aria-label={t("chat.composer.insertMessage", { index: index + 1 })} onClick={() => props.onInsert?.(item.id)}><CornerDownRight className="size-3.5" />{t("chat.composer.insert")}</Button>}
        <Tooltip><TooltipTrigger asChild><Button type="button" variant="ghost" size="icon" className="size-7 min-h-7 text-muted-foreground" disabled={Boolean(disabled || item.submitting)} aria-label={t("chat.composer.removeMessage", { index: index + 1 })} onClick={() => props.onRemove(item.id)}><Trash2 className="size-3.5" /></Button></TooltipTrigger><TooltipContent>{t("chat.composer.removeMessage", { index: index + 1 })}</TooltipContent></Tooltip>
        <QueueActions {...props} locked={locked} />
      </div>
    </div>}
    {editing?.id === item.id && <div className="flex justify-end px-1"><QueueRowCount index={index} count={count} open={open} disabled /></div>}
  </li>;
}

function QueueRowCount({ index, ...props }: { index: number; count: number; open: boolean; disabled: boolean }) {
  return index === 0 && props.count > 1 ? <QueueCount {...props} /> : null;
}

function QueueCount({ count, open, disabled }: { count: number; open: boolean; disabled: boolean }) {
  const { t } = useI18n();
  return <DisclosureTrigger asChild><Button type="button" variant="ghost" size="xs" className="group shrink-0 gap-1 px-1 font-normal text-muted-foreground" disabled={disabled} aria-label={t(open ? "chat.composer.collapseQueue" : "chat.composer.expandQueue")}>
    {t("chat.composer.moreQueued", { count: count - 1 })}<ChevronDown className="size-3 transition-transform group-data-[state=open]:rotate-180" />
  </Button></DisclosureTrigger>;
}

function QueueActions(props: QueueRowProps & { locked: boolean }) {
  const { t } = useI18n();
  const editing = useRef(false);
  const trigger = useRef<HTMLButtonElement>(null);
  return <DropdownMenu onOpenChange={open => { if (open) editing.current = false; }}>
    <DropdownMenuTrigger asChild><Button ref={trigger} type="button" variant="ghost" size="icon" className="size-7 min-h-7 text-muted-foreground" aria-label={t("chat.composer.messageActions", { index: props.index + 1 })} disabled={props.locked}><MoreHorizontal className="size-3.5" /></Button></DropdownMenuTrigger>
    <DropdownMenuContent align="end" onCloseAutoFocus={event => { if (editing.current) event.preventDefault(); }}>
      <DropdownMenuItem onSelect={() => { editing.current = true; props.onEdit(props.item.id); }}><PencilLine className="size-3.5" />{t("chat.composer.editMessage")}</DropdownMenuItem>
      {props.onSidecar && <DropdownMenuItem onSelect={() => { if (trigger.current) { editing.current = true; props.onSidecar?.(props.item.id, trigger.current); } }}><GitBranch className="size-3.5" />{t("chat.composer.sidecar")}</DropdownMenuItem>}
    </DropdownMenuContent>
  </DropdownMenu>;
}

function QueueEditor(props: QueueRowProps) {
  const { t } = useI18n();
  const editing = props.editing;
  if (!editing) return null;
  const submit = () => { if (editing.text.trim() && !props.saving && !props.disabled) props.onSave(props.item.id); };
  const keyboard = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "Escape" && !props.saving) { event.preventDefault(); props.onCancelEdit(); }
    if (event.key === "Enter" && !event.shiftKey) { event.preventDefault(); submit(); }
  };
  return <form aria-label={t("chat.composer.editQueue")} onSubmit={event => { event.preventDefault(); submit(); }} className="grid gap-2 px-1 py-1">
    <Textarea autoFocus rows={2} className="min-h-12 max-h-28 text-xs" aria-label={t("chat.composer.queueText")} value={editing.text} disabled={props.saving} onChange={event => editing.onChange(event.target.value)} onKeyDown={keyboard} />
    <div className="flex justify-end gap-2"><Button type="button" variant="ghost" size="xs" disabled={props.saving} onClick={props.onCancelEdit}>{t("chat.composer.cancelEdit")}</Button><Button type="submit" variant="outline" size="xs" disabled={props.saving || props.disabled || !editing.text.trim()}>{t("chat.composer.saveEdit")}</Button></div>
  </form>;
}
