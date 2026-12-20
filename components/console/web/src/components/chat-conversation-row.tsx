import { useQueryClient as useRawQueryClient } from "@tanstack/react-query";
import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { LocalizedError, formatTranslatedError } from "../lib/i18n-errors";
import { useCloudSandboxWakeActive } from "../lib/seamless-sandbox-send";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { useId, useRef, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { Archive, CalendarClock, MessageCircle, MessageSquare, MoreHorizontal, Pencil, Trash2 } from "lucide-react";
import { archiveQuickChatConversation, type ArchivedQuickChatsPage } from "../api/chat-conversation-archive";
import { deleteChatConversation, renameChatConversation } from "../lib/http-api";
import { chatQueryKey, executionEnvironmentKey, parseExecutionEnvironment, type ExecutionEnvironment } from "../lib/execution-environment";
import { sidebarNavigationLabels } from "../lib/sidebar-navigation-labels";
import { sidebarConversationStatus } from "../lib/sidebar-thread-status";
import type { ChatConversation, ChatConversationDetail } from "../lib/types";
import { cn } from "../lib/utils";
import { SIDEBAR_STATUS_ICON_TONES, SIDEBAR_STATUS_ICONS, SIDEBAR_STATUS_TAGS } from "./sidebar-status-presentation";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { sidebarItemVariants } from "./ui/sidebar-item";
import { toast } from "./ui/sonner";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";

function formatMutationError(t: Translator, error: unknown): string {
  const errorCode = (error as (Error & { code?: string }) | null)?.code;
  if (errorCode === "chat.conversation.active") {
    return t("chat.chatConversationRow.thereIsStillWorkBeingPerformedIn");
  }
  return error instanceof Error
    ? formatTranslatedError(t, error)
    : t("chat.chatConversationRow.theOperationFailedPleaseTryAgain");
}

function buildConversationHref(
  workspaceId: string,
  mode: "assistant" | "agent",
  id: string,
  projectId: string | undefined,
  environment: ExecutionEnvironment,
): string {
  const query = new URLSearchParams({ mode, conversation: id });
  if (projectId) query.set("project", projectId);
  if (environment.kind === "machine") query.set("environment", `machine:${environment.machineId}`);
  return `/w/${workspaceId}/chat?${query.toString()}`;
}

export function ChatConversationRow({
  conversation,
  en,
  mode,
  presentation = "default",
  onArchived,
}: {
  conversation: ChatConversation;
  en: boolean;
  mode: "assistant" | "agent";
  presentation?: "default" | "sidebar";
  onArchived?: (conversation: ChatConversation) => void;
}) {
  const { t } = useI18n();
  const { workspaceId, id, title } = conversation;
  const location = useLocation();
  const navigate = useNavigate();
  const client = useQueryClient();
  const rawQueryClient = useRawQueryClient();
  const waking = useCloudSandboxWakeActive(rawQueryClient);
  const inputId = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const [action, setAction] = useState<"rename" | "delete" | null>(null);
  const [draft, setDraft] = useState(title);
  const currentQuery = new URLSearchParams(location.search);
  const currentEnvironment = parseExecutionEnvironment(currentQuery.get("environment"));
  const environment: ExecutionEnvironment = mode === "assistant"
    ? { kind: "cloud" }
    : conversation.machineId
      ? { kind: "machine", machineId: conversation.machineId }
      : currentEnvironment;
  const environmentKey = executionEnvironmentKey(environment);
  const active = currentQuery.get("conversation") === id;
  const projectId = mode === "agent" ? conversation.projectId : undefined;
  const quickChat = mode === "agent" && !projectId && !conversation.threadId && environment.kind !== "machine";
  const crossesEnvironment = executionEnvironmentKey(currentEnvironment) !== environmentKey;
  const mutationEnvironment = mode === "assistant" || environment.kind === "machine" ? environment : undefined;

  const resetActiveRoute = () => {
    if (!active) return;
    const params = new URLSearchParams({
      mode,
      new: "1",
      ...(environment.kind === "machine" ? { environment: `machine:${environment.machineId}` } : {}),
    });
    navigate(`/w/${workspaceId}/chat?${params.toString()}`, { replace: true });
  };

  const mutation = useMutation({
    mutationFn: async (operation: "rename" | "delete") => {
      if (operation === "rename") {
        return mutationEnvironment
          ? renameChatConversation(workspaceId, id, draft.trim(), mutationEnvironment)
          : renameChatConversation(workspaceId, id, draft.trim());
      }
      const result = await (mutationEnvironment
        ? deleteChatConversation(workspaceId, id, mutationEnvironment)
        : deleteChatConversation(workspaceId, id));
      if (!result.deleted) throw new LocalizedError("chat.chatConversationRow.theSessionWasNotDeletedPleaseTry");
      return null;
    },
    onSuccess: async (updated, operation) => {
      await client.cancelQueries({ queryKey: ["chat-conversations", workspaceId, environmentKey] });
      await client.cancelQueries({ queryKey: chatQueryKey(workspaceId, id, environmentKey) });
      client.setQueriesData<ChatConversation[]>(
        { queryKey: ["chat-conversations", workspaceId, environmentKey] },
        (items) => items?.flatMap((item) => (item.id !== id ? [item] : updated ? [updated] : [])),
      );
      if (updated) {
        client.setQueryData<ChatConversationDetail>(
          chatQueryKey(workspaceId, id, environmentKey),
          (detail) => (detail ? { ...detail, conversation: updated } : detail),
        );
      } else {
        resetActiveRoute();
        client.removeQueries({ queryKey: chatQueryKey(workspaceId, id, environmentKey), exact: true });
      }
      setAction(null);
      void client.invalidateQueries({ queryKey: ["chat-conversations", workspaceId, environmentKey] });
      if (operation === "rename") {
        void client.invalidateQueries({ queryKey: chatQueryKey(workspaceId, id, environmentKey), exact: true });
      }
    },
  });

  const archiveMutation = useMutation({
    mutationFn: () => archiveQuickChatConversation({ workspaceId, conversationId: id, archived: true }),
    onSuccess: async (archived) => {
      await client.cancelQueries({ queryKey: ["chat-conversations", workspaceId, environmentKey] });
      await client.cancelQueries({ queryKey: ["chat-archived-conversations", workspaceId, environmentKey] });
      await client.cancelQueries({ queryKey: chatQueryKey(workspaceId, id, environmentKey) });
      client.setQueriesData<ChatConversation[]>(
        { queryKey: ["chat-conversations", workspaceId, environmentKey] },
        (items) => items?.filter((item) => item.id !== id),
      );
      client.setQueriesData<ArchivedQuickChatsPage>(
        { queryKey: ["chat-archived-conversations", workspaceId, environmentKey] },
        (current) => {
          if (!current) return current;
          const rest = current.items.filter((item) => item.id !== id);
          return {
            items: [archived, ...rest],
            total: current.items.some((item) => item.id === id) ? current.total : current.total + 1,
          };
        },
      );
      client.setQueryData<ChatConversationDetail>(
        chatQueryKey(workspaceId, id, environmentKey),
        (detail) => (detail ? { ...detail, conversation: archived } : detail),
      );
      resetActiveRoute();
      onArchived?.(archived);
      void client.invalidateQueries({ queryKey: ["chat-conversations", workspaceId, environmentKey] });
      void client.invalidateQueries({ queryKey: ["chat-archived-conversations", workspaceId, environmentKey] });
    },
    onError: (error) => {
      toast.error(formatMutationError(t, error));
    },
  });

  function openAction(next: "rename" | "delete") {
    trigger.current?.focus();
    setMenuOpen(false);
    setDraft(title);
    mutation.reset();
    setAction(next);
  }

  const busy = mutation.isPending || archiveMutation.isPending;
  const errorMessage = formatMutationError(t, mutation.error);
  const status = sidebarConversationStatus(conversation);
  const labels = sidebarNavigationLabels(t);
  const statusLabel = labels[status];
  const hasAttentionOrActiveStatus = status !== "user";
  const tag = SIDEBAR_STATUS_TAGS[status];
  const sidebar = presentation === "sidebar";
  const Icon = hasAttentionOrActiveStatus
    ? SIDEBAR_STATUS_ICONS[status]
    : (sidebar ? MessageCircle : MessageSquare);
  const iconTone = SIDEBAR_STATUS_ICON_TONES[status];
  const age = compactAge(conversation.updatedAt, en, t);
  return (
    <div
      className={cn(
        sidebar
          ? cn(sidebarItemVariants(), "relative px-4 font-normal")
          : "relative flex h-8 min-w-0 items-center gap-2 rounded-md pr-1 pl-2 text-muted-foreground transition-colors hover:bg-surface-hover hover:text-foreground",
        "group/row",
        active && "bg-surface-selected text-foreground hover:bg-surface-selected",
      )}
      data-active={(sidebar && active) || undefined}
      data-slot="chat-conversation-row"
      data-status={status}
    >
      <Icon
        size={sidebar ? 16 : 13}
        className={cn(
          "shrink-0",
          sidebar ? "text-muted-foreground" : !hasAttentionOrActiveStatus && "opacity-60",
          iconTone,
        )}
        role={hasAttentionOrActiveStatus ? "img" : undefined}
        aria-label={hasAttentionOrActiveStatus ? statusLabel : undefined}
        aria-hidden={!hasAttentionOrActiveStatus || undefined}
      />
      <Link
        className="min-w-0 flex-1 truncate text-sm outline-none after:absolute after:inset-0 after:rounded-md focus-visible:after:ring-2 focus-visible:after:ring-ring"
        aria-current={active ? "page" : undefined}
        title={hasAttentionOrActiveStatus ? `${title} · ${statusLabel}` : title}
        reloadDocument={crossesEnvironment}
        to={buildConversationHref(workspaceId, mode, id, projectId, environment)}
      >
        {title}
      </Link>
      <div className="relative z-10 grid shrink-0 place-items-center *:col-start-1 *:row-start-1" onClick={(event) => event.stopPropagation()}>
        {tag ? (
          <span
            aria-hidden="true"
            className={cn(
              "pointer-events-none shrink-0 rounded px-1.5 py-0.5 text-3xs font-semibold leading-none transition-opacity group-hover/row:opacity-0 group-has-[:focus-visible]/row:opacity-0 group-has-[[data-state=open]]/row:opacity-0",
              tag.tone,
            )}
          >
            {t(tag.key)}
          </span>
        ) : (
          age && (
            <time
              dateTime={conversation.updatedAt}
              className="pointer-events-none text-2xs tabular-nums text-muted-foreground transition-opacity group-hover/row:opacity-0 group-has-[:focus-visible]/row:opacity-0 group-has-[[data-state=open]]/row:opacity-0"
            >
              {age}
            </time>
          )
        )}
        <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
          <DropdownMenuTrigger asChild>
            <Button
              ref={trigger}
              variant="ghost"
              size="icon"
              disabled={busy}
              className="relative z-10 size-6 min-h-6 rounded-md opacity-0 group-hover/row:opacity-100 group-has-[:focus-visible]/row:opacity-100 data-[state=open]:opacity-100"
              aria-label={t("chat.chatConversationRow.moreOperations", { value1: title })}
            >
              <MoreHorizontal size={14} />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent
            align="start"
            aria-label={t("chat.chatConversationRow.sessionOperations")}
            aria-labelledby={undefined}
            onCloseAutoFocus={(event) => {
              if (action) event.preventDefault();
            }}
          >
            <DropdownMenuItem onSelect={() => openAction("rename")}>
              <Pencil size={14} />
              {t("chat.chatConversationRow.rename")}
            </DropdownMenuItem>
            {mode === "agent" && environment.kind === "cloud" && (
              <DropdownMenuItem
                onSelect={() => {
                  setMenuOpen(false);
                  navigate(`/w/${encodeURIComponent(workspaceId)}/skybot/schedules?create=1&conversation=${encodeURIComponent(id)}`);
                }}
              >
                <CalendarClock size={14} />
                {t("skybot.schedules.addFromChatMenu")}
              </DropdownMenuItem>
            )}
            {quickChat ? (
              <DropdownMenuItem
                onSelect={() => {
                  setMenuOpen(false);
                  archiveMutation.mutate();
                }}
              >
                <Archive size={14} />
                {t("chat.archive.menuConversation")}
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem className="text-destructive" onSelect={() => openAction("delete")}>
                <Trash2 size={14} />
                {t("chat.chatConversationRow.delete")}
              </DropdownMenuItem>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <div className="contents" onClick={(event) => event.stopPropagation()}>
        <ConversationActionDialog
          open={action !== null}
          action={action}
          conversationId={id}
          title={title}
          inputId={inputId}
          draft={draft}
          busy={mutation.isPending}
          waking={waking}
          error={mutation.error ? errorMessage : undefined}
          triggerRef={trigger}
          onDraftChange={setDraft}
          onClose={() => setAction(null)}
          onSubmit={(op) => mutation.mutate(op)}
        />
      </div>
    </div>
  );
}

function ConversationActionDialog({
  open,
  action,
  conversationId,
  title,
  inputId,
  draft,
  busy,
  waking,
  error,
  triggerRef,
  onDraftChange,
  onClose,
  onSubmit,
}: {
  open: boolean;
  action: "rename" | "delete" | null;
  conversationId: string;
  title: string;
  inputId: string;
  draft: string;
  busy: boolean;
  waking: boolean;
  error?: string;
  triggerRef: React.RefObject<HTMLButtonElement | null>;
  onDraftChange: (value: string) => void;
  onClose: () => void;
  onSubmit: (op: "rename" | "delete") => void;
}) {
  const { t } = useI18n();
  const invalidRename = action === "rename" && (!draft.trim() || Array.from(draft.trim()).length > 120);
  return (
    <Dialog
      open={open}
      title={action === "delete" ? t("chat.chatConversationRow.deleteSession") : t("chat.chatConversationRow.renameSession")}
      busy={busy}
      closeDisabled={busy}
      onClose={onClose}
      fallbackFocusRef={triggerRef}
      initialFocusSelector={action === "delete" ? "[data-cancel]" : "input"}
      footer={
        <>
          <Button data-cancel variant="outline" disabled={busy} onClick={onClose}>
            {t("chat.chatConversationRow.cancel")}
          </Button>
          <Button
            variant={action === "delete" ? "destructive" : "default"}
            disabled={busy || invalidRename}
            onClick={() => {
              if (action) onSubmit(action);
            }}
          >
            {busy
              ? t("chat.chatConversationRow.submitting")
              : action === "delete"
                ? t("chat.chatConversationRow.delete")
                : t("chat.chatConversationRow.save")}
          </Button>
        </>
      }
    >
      <div className="grid min-w-0 gap-3">
        {action === "rename" ? (
          <form
            onSubmit={(event) => {
              event.preventDefault();
              if (!busy && !invalidRename) onSubmit("rename");
            }}
          >
            <label className="mb-2 block text-sm font-medium" htmlFor={inputId}>
              {t("chat.chatConversationRow.sessionName")}
            </label>
            <Input id={inputId} value={draft} disabled={busy} onChange={(event) => onDraftChange(event.target.value)} autoComplete="off" />
            <p className="mt-2 text-xs text-muted-foreground">{t("chat.chatConversationRow.pleaseEnter1120Characters")}</p>
          </form>
        ) : (
          <>
            <p className="break-words text-sm font-medium">{title}</p>
            <p className="text-sm text-muted-foreground">{t("chat.chatConversationRow.onceDeletedTheSessionWillBeRemoved")}</p>
          </>
        )}
        <p className="break-all font-mono text-xs text-muted-foreground">{conversationId}</p>
        {busy && waking && <p role="status" className="text-xs text-muted-foreground">{t("skybot.localConnector.envWakingHint")}</p>}
        {error && <p role="alert" className="break-words text-sm text-destructive">{error}</p>}
      </div>
    </Dialog>
  );
}

function compactAge(value: string, en: boolean, t: Translator = fallbackTranslator) {
  const minutes = Math.floor(Math.max(0, Date.now() - Date.parse(value)) / 60_000);
  if (!Number.isFinite(minutes)) return "";
  if (minutes < 1) return t("chat.chatConversationRow.justNow");
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  const days = Math.floor(hours / 24);
  if (days < 7) return `${days}d`;
  if (days < 365) return `${Math.floor(days / 7)}w`;
  return `${Math.floor(days / 365)}y`;
}
