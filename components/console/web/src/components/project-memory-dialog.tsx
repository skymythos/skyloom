import { MemoryEntryActions, MemoryForgetDialog } from "./memory-entry-actions";
import { LocalizedError, formatTranslatedError } from "../lib/i18n-errors";
import { memorySourceHref } from "../lib/memory-source";
import { ResourceActionLink } from "./resource-actions";
import { CursorPagination, useCursorPagination } from "./cursor-pagination";
import { MemoryEntryCard } from "./memory-entry-card";
import { useI18n } from "./use-i18n";
import { useEffect, useReducer, useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { deleteChatProjectMemory, listChatProjectMemories, upsertChatProjectMemory, type ChatProject, type ChatProjectMemory } from "../api/chat-projects";
import { ProjectMemoryHistoryDialog } from "../features/project-memory/project-memory-history-dialog";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { Textarea } from "./ui/textarea";
import { useProjectCommandIdentity } from "./use-project-command-identity";

type Props = { workspaceId: string; environmentKey: string; project: ChatProject; targetMemoryId: string; onClose: () => void };

/** 仅由记忆深链打开；记忆编辑草稿和失败重试身份归此弹窗持有。 */
export function ProjectMemoryDialog({ workspaceId, environmentKey, project, targetMemoryId, onClose }: Props) {
  const { t } = useI18n();
  const [editorOpen, setEditorOpen] = useState(false);
  const [deleting, setDeleting] = useState<{ id: string; title: string; revision: number }>();
  const [historyTarget, setHistoryTarget] = useReducer((_cur: ChatProjectMemory | undefined, next: ChatProjectMemory | undefined) => next, undefined);
  const [latest, setLatest] = useState<string>();
  const searchRef = useRef<HTMLInputElement>(null);
  const [memoryTitle, setMemoryTitle] = useState("");
  const [memoryContent, setMemoryContent] = useState("");
  const [editingMemory, setEditingMemory] = useState<{ id?: string; revision: number; disabled?: boolean }>();
  const command = useProjectCommandIdentity();
  const [search,setSearch] = useState("");
  const paging = useCursorPagination(JSON.stringify([targetMemoryId,search]));
  const memories = useQuery({ queryKey: ["chat-project-memories", workspaceId, environmentKey, project.id, targetMemoryId, search, paging.cursor], queryFn: ({signal}) => listChatProjectMemories(workspaceId, project.id,{id:targetMemoryId,query:search,cursor:paging.cursor,size:20},signal), retry: false });
  useEffect(() => {
    if (!memories.data) return;
    const row = Array.from(document.querySelectorAll<HTMLElement>("[data-memory-id]")).find((item) => item.dataset.memoryId === targetMemoryId);
    row?.scrollIntoView?.({ block: "center" });
    row?.focus();
  }, [targetMemoryId, memories.data]);
  const memoryPayload = { workspaceId, projectId: project.id, id: editingMemory?.id, title: memoryTitle.trim(), content: memoryContent.trim(), disabled: editingMemory?.disabled, expectedRevision: editingMemory?.revision ?? 0 };
  const memory = useMutation({ mutationFn: () => upsertChatProjectMemory({ ...memoryPayload, idempotencyKey: command.key("memory-editor", memoryPayload) }), onSuccess: () => { command.reset("memory-editor"); setMemoryTitle(""); setMemoryContent(""); setEditingMemory(undefined); setEditorOpen(false); void memories.refetch(); } });
  const toggleMemory = useMutation({ mutationFn: (item: { id: string; title: string; content: string; disabled: boolean; revision: number }) => {
    const payload = { workspaceId, projectId: project.id, id: item.id, title: item.title, content: item.content, disabled: !item.disabled, expectedRevision: item.revision };
    return upsertChatProjectMemory({ ...payload, idempotencyKey: command.key(`memory-toggle:${item.id}`, payload) });
  }, onSuccess: (_next, item) => { command.reset(`memory-toggle:${item.id}`); void memories.refetch(); } });
  const remove = useMutation({ mutationFn: (item: { id: string; revision: number }) => {
    const payload = { workspaceId, projectId: project.id, id: item.id, expectedRevision: item.revision };
    return deleteChatProjectMemory({ ...payload, idempotencyKey: command.key(`memory-delete:${item.id}`, payload) });
  }, onSuccess: (_next, item) => { command.reset(`memory-delete:${item.id}`); setDeleting(undefined); void memories.refetch(); } });
  const reread = useMutation({
    mutationFn: async () => {
      const page = await listChatProjectMemories(workspaceId, project.id, { id: editingMemory!.id, size: 1 });
      const current = page.items.find(item => item.id === editingMemory!.id);
      if (!current) throw new LocalizedError("memory.memoryEntryDialogs.thisMemoryNoLongerExistsOrIs");
      return current;
    },
    onSuccess: current => { setEditingMemory({ id: current.id, revision: current.revision, disabled: current.disabled }); setLatest(current.content); memory.reset(); },
  });
  const busy = memory.isPending || toggleMemory.isPending || remove.isPending || reread.isPending;
  return (
    <>
    <Dialog
      layer="nested"
      open
      title={t("memory.projectMemoryDialog.projectMemory", {
        value1: project.name,
      })}
      onClose={onClose}
      busy={busy}
      closeDisabled={busy}
      footer={
        <Button variant="outline" disabled={busy} onClick={onClose}>
          {t("memory.projectMemoryDialog.close")}
        </Button>
      }
    >
      <div className="grid gap-3">
        <div className="flex items-center gap-3">
          <Input ref={searchRef} aria-label={t("memory.rootMemoryPanel.searchTitleOrContent")} placeholder={t("memory.rootMemoryPanel.searchTitleOrContent")} value={search} onChange={event => setSearch(event.target.value)} />
          <Button variant="outline" size="sm" disabled={busy} onClick={() => { setEditingMemory(undefined); setMemoryTitle(""); setMemoryContent(""); setLatest(undefined); memory.reset(); reread.reset(); setEditorOpen(true); }}>{t("memory.actions.addTitle")}</Button>
        </div>
        {memories.isLoading ? (
          <p className="text-xs text-muted-foreground">
            {t("memory.projectMemoryDialog.loadingProjectMemory")}
          </p>
        ) : memories.isError ? (
          <p role="alert" className="text-xs text-destructive">
            {t("memory.projectMemoryDialog.failedToReadProjectMemory")}
          </p>
        ) : (
          (memories.data?.items ?? []).map((item) => (
            <MemoryEntryCard
              key={item.id}
              id={item.id}
              selected={item.id === targetMemoryId}
              title={item.title}
              status={item.disabled ? t("memory.actions.paused") : undefined}
              actions={<MemoryEntryActions title={item.title} disabled={busy}
                onEdit={() => { setMemoryTitle(item.title); setMemoryContent(item.content); setEditingMemory({ id: item.id, revision: item.revision, disabled: item.disabled }); setLatest(undefined); memory.reset(); reread.reset(); setEditorOpen(true); }}
                onForget={() => { remove.reset(); setDeleting(item); }}
                onHistory={() => setHistoryTarget(item)}
                onToggle={() => toggleMemory.mutate(item)} paused={item.disabled}
                source={(item.sourceUri || item.sourceStatus === "unavailable") ? <>
                  {memorySourceHref(workspaceId, item.sourceUri) && <ResourceActionLink to={memorySourceHref(workspaceId, item.sourceUri)!}>{t("employee.employeeComponents.source_c63f79")}</ResourceActionLink>}
                  {item.sourceStatus === "unavailable" && <p className="text-sm text-muted-foreground">{t("memory.projectMemoryDialog.theSourceIsNotAccessible")}</p>}
                </> : undefined}
              />}
            >
              <p className="mt-2 whitespace-pre-wrap break-words text-sm">{item.content}</p>
            </MemoryEntryCard>
          ))
        )}
        <CursorPagination page={paging.page} nextCursor={memories.data?.nextCursor} busy={memories.isFetching} onPrevious={paging.previous} onNext={() => paging.next(memories.data?.nextCursor ?? "")} />
        {toggleMemory.error && <p role="alert" className="text-sm text-destructive">{formatTranslatedError(t, toggleMemory.error)}</p>}
      </div>
    </Dialog>
    {editorOpen && <Dialog layer="nested" open title={t(editingMemory?.id ? "memory.actions.editTitle" : "memory.actions.addTitle")} onClose={() => setEditorOpen(false)} closeDisabled={busy} fallbackFocusRef={searchRef} footer={<>
      <Button variant="ghost" disabled={busy} onClick={() => setEditorOpen(false)}>{t("memory.memoryEntryDialogs.cancel")}</Button>
      <Button disabled={!memoryTitle.trim() || !memoryContent.trim() || busy} onClick={() => memory.mutate()}>{t("memory.memoryEntryDialogs.saveMemory")}</Button>
    </>}>
      <div className="space-y-4">
        <label className="block space-y-2 text-xs font-semibold"><span>{t("memory.memoryEntryDialogs.title")}</span><Input aria-label={t("memory.memoryEntryDialogs.memoryTitle")} value={memoryTitle} onChange={event => setMemoryTitle(event.target.value)} /></label>
        <label className="block space-y-2 text-xs font-semibold"><span>{t("memory.memoryEntryDialogs.content")}</span><Textarea aria-label={t("memory.memoryEntryDialogs.memoryContent")} rows={6} value={memoryContent} onChange={event => setMemoryContent(event.target.value)} /></label>
        {memory.isError && <>
          <p role="alert" className="text-sm text-destructive">{formatTranslatedError(t, memory.error)}</p>
          {editingMemory?.id && <Button variant="outline" size="sm" disabled={busy} onClick={() => reread.mutate()}>{t("memory.memoryEntryDialogs.reloadTheCurrentVersion")}</Button>}
        </>}
        {reread.isError && <p role="alert" className="text-sm text-destructive">{formatTranslatedError(t, reread.error)}</p>}
        {latest !== undefined && <section className="space-y-2 text-sm"><h3 className="font-semibold">{t("memory.actions.latestContent")}</h3><p className="whitespace-pre-wrap break-words">{latest}</p><p className="text-xs text-muted-foreground">{t("memory.memoryEntryDialogs.yourInputHasBeenRetainedConfirmThe")}</p></section>}
      </div>
    </Dialog>}
    {deleting && <MemoryForgetDialog title={deleting.title} busy={busy} error={remove.error ? formatTranslatedError(t, remove.error) : undefined} onClose={() => setDeleting(undefined)} onConfirm={() => remove.mutate(deleting)} fallbackFocusRef={searchRef} />}
    {historyTarget && <ProjectMemoryHistoryDialog workspaceId={workspaceId} projectId={project.id} memory={historyTarget} onClose={() => setHistoryTarget(undefined)} onRestored={() => { setHistoryTarget(undefined); void memories.refetch(); }} fallbackFocusRef={searchRef} />}
    </>
  );
}
