import { useId, useState, type RefObject } from "react";
import { useQueryClient as useRawQueryClient } from "@tanstack/react-query";
import type { SidebarThread } from "../lib/sidebar-thread-status";
import { renameChatConversation } from "../lib/http-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useCloudSandboxWakeActive } from "../lib/seamless-sandbox-send";
import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";

export function ChatThreadRenameDialog({ thread, onClose, trigger }: { thread: SidebarThread; onClose: () => void; trigger: RefObject<HTMLButtonElement | null> }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const rawQueryClient = useRawQueryClient();
  const waking = useCloudSandboxWakeActive(rawQueryClient);
  const inputId = useId();
  const [draft, setDraft] = useState(thread.title || thread.name);
  const valid = Boolean(draft.trim()) && Array.from(draft.trim()).length <= 120;
  const mutation = useMutation({
    mutationFn: () => renameChatConversation(thread.workspaceId, thread.id, draft.trim(), { kind: "cloud" }),
    onSuccess: () => {
      for (const prefix of ["chat-project-threads", "chat-project-thread", "chat-project-workbench", "chat-conversations", "chat"]) {
        void client.invalidateQueries({ queryKey: [prefix, thread.workspaceId] });
      }
      onClose();
    },
  });
  const submit = () => { if (valid && !mutation.isPending) mutation.mutate(); };
  return <Dialog open title={t("chat.chatConversationRow.renameSession")} onClose={onClose} fallbackFocusRef={trigger} busy={mutation.isPending} closeDisabled={mutation.isPending} initialFocusSelector="input"
    footer={<><Button variant="outline" disabled={mutation.isPending} onClick={onClose}>{t("chat.chatConversationRow.cancel")}</Button><Button disabled={!valid || mutation.isPending} onClick={submit}>{t(mutation.isPending ? "chat.chatConversationRow.submitting" : "chat.chatConversationRow.save")}</Button></>}>
    <form className="grid gap-3" onSubmit={event => { event.preventDefault(); submit(); }}>
      <label className="text-sm font-medium" htmlFor={inputId}>{t("chat.chatConversationRow.sessionName")}</label>
      <Input id={inputId} value={draft} disabled={mutation.isPending} onChange={event => setDraft(event.target.value)} autoComplete="off" />
      <p className="text-xs text-muted-foreground">{t("chat.chatConversationRow.pleaseEnter1120Characters")}</p>
      {mutation.isPending && waking && <p role="status" className="text-xs text-muted-foreground">{t("skybot.localConnector.envWakingHint")}</p>}
      {mutation.error && <p role="alert" className="text-xs text-destructive">{formatTranslatedError(t, mutation.error)}</p>}
    </form>
  </Dialog>;
}
