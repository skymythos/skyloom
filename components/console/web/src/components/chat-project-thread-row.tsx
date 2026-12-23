import { useI18n } from "./use-i18n";
import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Archive, MessageSquare, MoreHorizontal, Pencil } from "lucide-react";
import { Link, useLocation } from "react-router-dom";
import { useCloudSandboxWakeActive } from "../lib/seamless-sandbox-send";
import { cn } from "../lib/utils";
import { sidebarThreadStatus, sidebarThreadURL, type SidebarThread } from "../lib/sidebar-thread-status";
import { sidebarNavigationLabels } from "../lib/sidebar-navigation-labels";
import { SIDEBAR_STATUS_ICON_TONES, SIDEBAR_STATUS_ICONS, SIDEBAR_STATUS_TAGS } from "./sidebar-status-presentation";
import { Button } from "./ui/button";
import { sidebarItemVariants } from "./ui/sidebar-item";

import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { ChatThreadRenameDialog } from "./chat-thread-rename-dialog";

type Props = { thread: SidebarThread; mainConversationId: string; en: boolean; pendingApproval?: boolean; onArchive: (thread: SidebarThread) => Promise<void> };
export function ChatProjectThreadRow({ thread, mainConversationId, pendingApproval, onArchive }: Props) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const waking = useCloudSandboxWakeActive(queryClient);
  const labels = sidebarNavigationLabels(t);
  const location = useLocation();
  const trigger = useRef<HTMLButtonElement>(null);
  const [renaming, setRenaming] = useState(false);
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState(false);
  const approvalSet = pendingApproval ? new Set([thread.id]) : undefined;
  const status = sidebarThreadStatus(thread, approvalSet);
  const Icon = SIDEBAR_STATUS_ICONS[status] ?? MessageSquare;
  const tag = SIDEBAR_STATUS_TAGS[status];
  const title = thread.title || thread.name;
  const source = thread.source === "user" ? labels.user : labels.agent;
  const description = [title, source, labels[status], thread.overview?.blocker?.reason, thread.overview?.blocker?.nextAction].filter(Boolean).join(" · ");
  const active = new URLSearchParams(location.search).get("thread") === thread.id;
  const close = async () => {
    setPending(true);
    setFailed(false);
    try { await onArchive(thread); } catch { setFailed(true); } finally { setPending(false); }
  };
  return <div className="group/thread min-w-0">
    <div className="flex min-w-0 items-center gap-1">
      <Link to={sidebarThreadURL(thread.workspaceId, thread.projectId, mainConversationId, thread.id)} className={cn(sidebarItemVariants(), "min-w-0 flex-1 font-normal")} data-active={active || undefined} aria-current={active ? "page" : undefined} title={description} aria-label={title}>
        <Icon className={cn("size-4 shrink-0 text-muted-foreground", SIDEBAR_STATUS_ICON_TONES[status])} aria-label={`${source} · ${labels[status]}`} />
        <span className="min-w-0 flex-1 truncate">{title}</span>
        {tag && <span aria-hidden="true" className={cn("shrink-0 rounded px-1.5 py-0.5 text-3xs font-semibold leading-none group-hover/thread:opacity-0 group-focus-within/thread:opacity-0", tag.tone)}>{t(tag.key)}</span>}
      </Link>
      <DropdownMenu><DropdownMenuTrigger asChild><Button ref={trigger} type="button" variant="ghost" size="icon" className="size-7 shrink-0 opacity-0 group-hover/thread:opacity-100 group-focus-within/thread:opacity-100 data-[state=open]:opacity-100" disabled={pending} aria-label={`${labels.more}: ${title}`}><MoreHorizontal className="size-3.5" /></Button></DropdownMenuTrigger>
        <DropdownMenuContent align="start" onCloseAutoFocus={event => { if (renaming) event.preventDefault(); }}>
          <DropdownMenuItem onSelect={() => setRenaming(true)}><Pencil className="size-3.5" />{t("chat.chatConversationRow.rename")}</DropdownMenuItem>
          <DropdownMenuItem onSelect={() => void close()}><Archive className="size-3.5" />{t("chat.sidebar.archiveThread")}</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
    {renaming && <ChatThreadRenameDialog thread={thread} trigger={trigger} onClose={() => setRenaming(false)} />}
    {pending && waking && <p role="status" className="px-2 text-2xs text-muted-foreground">{t("skybot.localConnector.wakingNow")}</p>}
    {failed && <p role="alert" className="px-2 text-xs text-destructive">{labels.closeFailed}<Button variant="ghost" size="sm" onClick={() => void close()} disabled={pending}>{labels.retry}</Button></p>}
  </div>;
}
