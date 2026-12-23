import { CornerUpLeft, X } from "lucide-react";
import type { ChatMessageReference } from "../lib/types";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

export function ChatMessageReferenceCard({ reference, onLocate, onCancel, unavailable = false, assistantLabel }: {
  reference: ChatMessageReference;
  onLocate: () => void;
  onCancel?: () => void;
  unavailable?: boolean;
  assistantLabel?: string;
}) {
  const { t, formatDateTime } = useI18n();
  const date = reference.createdAt && !Number.isNaN(Date.parse(reference.createdAt)) ? formatDateTime(reference.createdAt) : undefined;
  return <div data-slot={onCancel ? "pending-message-reference" : "sent-message-reference"} className="flex min-w-0 items-start gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs">
    <CornerUpLeft className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
    <div className="min-w-0 flex-1">
      <div className="flex flex-wrap items-center gap-x-2 text-muted-foreground"><span className="font-medium text-foreground">{reference.role === "user" ? t("chat.reference.user") : reference.role === "system" ? t("chat.reference.system") : (assistantLabel ?? t("chat.reference.assistant"))}</span>{date && <time dateTime={reference.createdAt}>{date}</time>}</div>
      <p className="m-0 mt-1 line-clamp-3 whitespace-pre-wrap break-words">{reference.text}</p>
      {reference.truncated && <p className="m-0 mt-1 text-muted-foreground">{t("chat.reference.truncated")}</p>}
      {unavailable && <p className="m-0 mt-1 text-muted-foreground">{t("chat.reference.snapshotUnavailable")}</p>}
      <Button type="button" variant="link" size="inline" className="mt-1" aria-label={t("chat.reference.locate")} disabled={unavailable} onClick={onLocate}>{t("chat.reference.locate")}</Button>
    </div>
    {onCancel && <Button type="button" variant="ghost" size="icon" className="size-7 min-h-7 shrink-0 p-0" aria-label={t("chat.reference.cancel")} onClick={onCancel}><X className="size-3.5" /></Button>}
  </div>;
}
