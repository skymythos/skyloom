import { useEffect, useRef, useState, type ReactNode } from "react";
import { Check, CircleAlert, Copy, CornerUpLeft, CornerUpRight, Fingerprint, MoreHorizontal, Pencil } from "lucide-react";
import { copyTextOrThrow } from "../lib/clipboard";
import type { ChatConversationEvent } from "../lib/types";
import { cn } from "../lib/utils";
import { turnPresentation } from "./chat-message-presentation";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";

export function ChatReferencedMessageBody({ role, actions, children }: { role: "user" | "assistant"; actions?: ReactNode; children: ReactNode }) {
  const assistant = role === "assistant";
  return <div data-slot="message-body-with-actions" className={cn("flex min-w-0", assistant ? "w-full flex-col items-start gap-1.5" : "items-end justify-end gap-2")}>
    {!assistant && actions}
    <div data-slot="message-surface" className={cn("min-w-0", assistant && "w-full [&_[data-slot=chat-markdown]>:last-child]:mb-0")}>{children}</div>
    {assistant && actions}
  </div>;
}

/** 父消息必须具有 group/message 和键盘可聚焦的入口。 */
export function ChatMessageReferenceActions({ text, onQuote, onEdit, editLabel, messageRole, events, turnId }: {
  text: string;
  onQuote?: () => void;
  onEdit?: () => void;
  editLabel?: string;
  messageRole: "user" | "assistant";
  events?: ChatConversationEvent[];
  turnId?: string;
}) {
  const { t } = useI18n();
  const [menuOpen, setMenuOpen] = useState(false);
  const [copyState, setCopyState] = useState<{ status: "idle" | "copied" | "failed"; announcement: string }>({ status: "idle", announcement: "" });
  const lastAnnouncementRef = useRef("");
  const timerRef = useRef<number | undefined>(undefined);
  const traceIds = [...new Set(turnPresentation(events, turnId).traceIds ?? [])];
  useEffect(() => () => window.clearTimeout(timerRef.current), []);
  useEffect(() => {
    window.clearTimeout(timerRef.current);
    setCopyState({ status: "idle", announcement: "" });
  }, [text]);
  const resolvedEditLabel = editLabel ?? t("chat.reference.editMessage");
  const copyStatus = copyState.status;
  const feedback = copyStatus === "copied" ? t("chat.reference.copied") : copyStatus === "failed" ? t("chat.reference.copyFailed") : t("chat.reference.copyMarkdown");
  const buttonClass = "size-7 min-h-7 rounded-lg p-0 text-muted-foreground";
  async function copy(value: string) {
    window.clearTimeout(timerRef.current);
    let ok = false;
    try {
      await copyTextOrThrow(value);
      ok = true;
    } catch {
      ok = false;
    }
    const base = ok ? t("chat.reference.copied") : t("chat.reference.copyFailed");
    const announcement = base === lastAnnouncementRef.current ? `${base}\u00A0` : base;
    lastAnnouncementRef.current = announcement;
    setCopyState({ status: ok ? "copied" : "failed", announcement });
    timerRef.current = window.setTimeout(() => setCopyState({ status: "idle", announcement: "" }), 2000);
  }
  return <TooltipProvider><div data-slot="message-actions" data-menu-open={menuOpen || undefined} role="group" aria-label={t("chat.reference.actions")} className={cn("flex shrink-0 items-center gap-0.5 transition-opacity opacity-0 group-hover/message:opacity-100 group-focus-visible/message:opacity-100 group-has-[:focus-visible]/message:opacity-100 focus-within:opacity-100", (menuOpen || copyStatus !== "idle") && "opacity-100")}>
    {messageRole === "user" && <><MessageReferenceMoreMenu menuOpen={menuOpen} onMenuOpenChange={setMenuOpen} buttonClass={buttonClass} onEdit={onEdit} editLabel={resolvedEditLabel} onCopyMarkdown={() => { void copy(text); }} traceIds={traceIds} onCopyTrace={() => { void copy(traceIds.join("\n")); }} />{onEdit && <MessageReferenceEditButton buttonClass={buttonClass} editLabel={resolvedEditLabel} onEdit={onEdit} />}<MessageReferenceCopyButton buttonClass={buttonClass} copyStatus={copyStatus} feedback={feedback} onCopy={() => { void copy(text); }} /></>}
    {onQuote && <Tooltip><TooltipTrigger asChild><Button type="button" variant="ghost" size="icon" className={buttonClass} aria-label={t("chat.reference.quote")} onClick={onQuote}>{messageRole === "user" ? <CornerUpRight className="size-3.5" /> : <CornerUpLeft className="size-3.5" />}</Button></TooltipTrigger><TooltipContent>{t("chat.reference.quoteHint")}</TooltipContent></Tooltip>}
    {messageRole === "assistant" && <><MessageReferenceCopyButton buttonClass={buttonClass} copyStatus={copyStatus} feedback={feedback} onCopy={() => { void copy(text); }} /><MessageReferenceMoreMenu menuOpen={menuOpen} onMenuOpenChange={setMenuOpen} buttonClass={buttonClass} onCopyMarkdown={() => { void copy(text); }} traceIds={traceIds} onCopyTrace={() => { void copy(traceIds.join("\n")); }} /></>}
  </div><span role="status" className="sr-only">{copyState.announcement}</span></TooltipProvider>;
}

function MessageReferenceCopyButton({ buttonClass, copyStatus, feedback, onCopy }: {
  buttonClass: string; copyStatus: "idle" | "copied" | "failed"; feedback: string; onCopy: () => void;
}) {
  const { t } = useI18n();
  return <Tooltip><TooltipTrigger asChild>
    <Button type="button" variant="ghost" size="icon" className={buttonClass} data-copied={copyStatus === "copied" ? "" : undefined} data-failed={copyStatus === "failed" ? "" : undefined} aria-label={t("chat.reference.copyMarkdown")} onClick={onCopy}>
      {copyStatus === "copied" ? <Check aria-hidden="true" className="size-3.5 text-success" /> : copyStatus === "failed" ? <CircleAlert aria-hidden="true" className="size-3.5 text-destructive" /> : <Copy aria-hidden="true" className="size-3.5" />}
    </Button>
  </TooltipTrigger><TooltipContent>{feedback}</TooltipContent></Tooltip>;
}

function MessageReferenceEditButton({ buttonClass, editLabel, onEdit }: {
  buttonClass: string; editLabel: string; onEdit: () => void;
}) {
  return <Tooltip><TooltipTrigger asChild>
    <Button type="button" variant="ghost" size="icon" className={buttonClass} aria-label={editLabel} onClick={onEdit}>
      <Pencil aria-hidden="true" className="size-3.5" />
    </Button>
  </TooltipTrigger><TooltipContent>{editLabel}</TooltipContent></Tooltip>;
}

function MessageReferenceMoreMenu({ menuOpen, onMenuOpenChange, buttonClass, onEdit, editLabel, onCopyMarkdown, traceIds, onCopyTrace }: {
  menuOpen: boolean; onMenuOpenChange: (open: boolean) => void; buttonClass: string; onEdit?: () => void; editLabel?: string; onCopyMarkdown: () => void; traceIds: string[]; onCopyTrace: () => void;
}) {
  const { t } = useI18n();
  return <DropdownMenu open={menuOpen} onOpenChange={onMenuOpenChange} modal={false}>
    <Tooltip><TooltipTrigger asChild><DropdownMenuTrigger asChild>
      <Button type="button" variant="ghost" size="icon" className={buttonClass} aria-label={t("chat.reference.more")}>
        <MoreHorizontal aria-hidden="true" className="size-3.5" />
      </Button>
    </DropdownMenuTrigger></TooltipTrigger><TooltipContent>{t("chat.reference.more")}</TooltipContent></Tooltip>
    <DropdownMenuContent align="start">
      {onEdit && editLabel && <DropdownMenuItem onSelect={onEdit}><Pencil className="size-3.5" />{editLabel}</DropdownMenuItem>}
      <DropdownMenuItem onSelect={onCopyMarkdown}><Copy className="size-3.5" />{t("chat.reference.copyMarkdown")}</DropdownMenuItem>
      {traceIds.length > 0 && <DropdownMenuItem onSelect={onCopyTrace}><Fingerprint className="size-3.5" />{t("chat.reference.copyTrace")}</DropdownMenuItem>}
    </DropdownMenuContent>
  </DropdownMenu>;
}
