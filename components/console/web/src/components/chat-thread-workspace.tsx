import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from "react";
import { ArrowLeft, FolderTree, Info, MessageSquare, PanelRightClose } from "lucide-react";
import type { ChatProjectThread } from "../api/chat-projects";
import type { FileReference } from "./session-editor-state";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";

const ProjectIDEWorkspace = lazy(() =>
  import("./project-ide-workspace").then((module) => ({ default: module.ProjectIDEWorkspace })),
);

export function ChatThreadInfo({ thread }: { thread: ChatProjectThread }) {
  const { t } = useI18n();
  return <Popover>
    <PopoverTrigger asChild><Button variant="ghost" size="icon" aria-label={t("chat.threadWorkspace.info")}><Info className="size-3.5" /></Button></PopoverTrigger>
    <PopoverContent align="end" aria-label={t("chat.threadWorkspace.info")} className="max-h-[var(--radix-popover-content-available-height)] w-80 space-y-4 overflow-y-auto break-words text-xs leading-6">
      <h2 className="font-semibold">{t("chat.threadWorkspace.info")}</h2>
      <dl className="space-y-3">
        <div><dt className="text-muted-foreground">{t("chat.threadWorkspace.thread")}</dt><dd className="break-all font-mono">{thread.id}</dd></div>
        <div><dt className="text-muted-foreground">{t("chat.threadWorkspace.objective")}</dt><dd className="whitespace-pre-wrap">{thread.objective}</dd></div>
        <div><dt className="text-muted-foreground">{t("chat.threadWorkspace.frozen")}</dt><dd className="whitespace-pre-wrap">{thread.context.project.instructions || t("chat.threadWorkspace.noInstructions")}</dd></div>
        <div><dt className="text-muted-foreground">{t("chat.threadWorkspace.worktrees")}</dt><dd>{thread.repositories.length ? <ul className="space-y-2">{thread.repositories.map(repository => <li key={repository.path}><p>{repository.path}</p><p className="break-all font-mono text-2xs text-muted-foreground">{repository.worktreePath}</p></li>)}</ul> : t("chat.threadWorkspace.noRepositories")}</dd></div>
      </dl>
    </PopoverContent>
  </Popover>;
}

export function ChatThreadActions({ thread, onMain, onWorkspace }: { thread: ChatProjectThread; onMain: () => void; onWorkspace: () => void }) {
  const { t } = useI18n();
  return <>
    <Button variant="ghost" size="sm" onClick={onMain}><ArrowLeft className="size-3.5" />{t("chat.threadWorkspace.main")}</Button>
    <Button variant="ghost" size="sm" onClick={onWorkspace}><FolderTree className="size-3.5" />{t("chat.threadWorkspace.open")}</Button>
    <ChatThreadInfo thread={thread} />
  </>;
}

type Props = {
  thread: ChatProjectThread;
  chat: ReactNode;
  onBack: () => void;
  onReference: (reference: FileReference) => void;
  revealReference?: FileReference & { nonce: number };
};

export function ChatThreadWorkspace({ thread, chat, onBack, onReference, revealReference }: Props) {
  const { t } = useI18n();
  const heading = useRef<HTMLHeadingElement>(null);
  const [chatOpen, setChatOpen] = useState(false);
  const readOnly = thread.archived || thread.state !== "active";
  useEffect(() => { heading.current?.focus(); }, [thread.id]);
  const reference = (file: FileReference) => { onReference(file); setChatOpen(true); };
  return <section aria-label={t("chat.threadWorkspace.open")} className="flex h-full min-h-0 min-w-0 flex-1 flex-col">
    <header className="flex h-14 shrink-0 items-center gap-3 border-b border-border px-4">
      <Button variant="ghost" size="sm" onClick={onBack}><ArrowLeft className="size-3.5" />{t("chat.threadWorkspace.back")}</Button>
      <h1 ref={heading} tabIndex={-1} className="min-w-0 flex-1 truncate rounded text-sm font-semibold outline-none focus-visible:ring-2 focus-visible:ring-ring">{thread.title}</h1>
      {thread.state === "cleaned" && <span className="shrink-0 text-2xs text-muted-foreground">{t("chat.threadWorkspace.cleaned")}</span>}
      <Button variant="ghost" size="sm" aria-pressed={chatOpen} onClick={() => setChatOpen(!chatOpen)}>{chatOpen ? <PanelRightClose className="size-3.5" /> : <MessageSquare className="size-3.5" />}{t(chatOpen ? "chat.threadWorkspace.hideChat" : "chat.threadWorkspace.showChat")}</Button>
      <ChatThreadInfo thread={thread} />
    </header>
    <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden">
      <div className="min-h-0 min-w-0 flex-1"><Suspense fallback={<p role="status" className="p-4 text-xs text-muted-foreground">{t("common.loading")}</p>}><ProjectIDEWorkspace key={thread.id} workspaceId={thread.workspaceId} conversationId={thread.id} active embedded initialScope="repositories" readOnly={readOnly} editorUnavailableReason={readOnly ? t("chat.threadWorkspace.unavailable") : undefined} onReference={readOnly ? undefined : reference} revealReference={revealReference} /></Suspense></div>
      <div hidden={!chatOpen} className={chatOpen ? "flex min-h-0 w-96 shrink-0 flex-col overflow-hidden border-l border-border" : "hidden"}>{chat}</div>
    </div>
  </section>;
}
