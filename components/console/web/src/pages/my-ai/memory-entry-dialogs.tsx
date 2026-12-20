import { CursorPagination, useCursorPagination } from "../../components/cursor-pagination";
import { useI18n } from "../../components/use-i18n";
import { useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Textarea } from "../../components/ui/textarea";
import { Dialog } from "../../components/ui/dialog";
import { Disclosure } from "../../components/ui/disclosure";
import { RadioGroup, RadioGroupItem } from "../../components/ui/radio-group";
import {
  getPersonalMemory,
  listPersonalMemoryHistory,
  restorePersonalMemory,
  savePersonalMemory,
} from "../../lib/http-api";
import type { PersonalMemory } from "../../lib/types";
import { colleagueFailure } from "../../store/colleague-store";

export function MemoryEntryEditor({
  memory,
  onClose,
  onSaved,
}: {
  memory?: PersonalMemory;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t, formatDateTime } = useI18n();
  const [title, setTitle] = useState(memory?.title ?? "");
  const [content, setContent] = useState(memory?.content ?? "");
  const [current, setCurrent] = useState(memory);
  const save = useMutation({
    mutationFn: () =>
      savePersonalMemory({
        id: memory?.id,
        category: memory?.category ?? "identity_goal",
        title: title.trim(),
        content: content.trim(),
        expectedRevision: current?.revision ?? 0,
        expirationDate: current?.expirationDate,
      }),
    onSuccess: onSaved,
  });
  const reread = useMutation({
    mutationFn: async () => {
      const value = await getPersonalMemory(memory!.id);
      return value;
    },
    onSuccess: setCurrent,
  });
  return (
    <Dialog
      open
      title={t(memory ? "memory.actions.editTitle" : "memory.actions.addTitle")}
      onClose={onClose}
      closeDisabled={save.isPending}
      footer={
        <>
          <Button variant="ghost" disabled={save.isPending} onClick={onClose}>
            {t("memory.memoryEntryDialogs.cancel")}</Button>
          <Button
            disabled={!title.trim() || !content.trim() || save.isPending || reread.isPending}
            onClick={() => save.mutate()}
          >
            {save.isPending
              ? t("memory.memoryEntryDialogs.saving")
              : t("memory.memoryEntryDialogs.saveMemory")}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <label className="block space-y-2 text-xs font-semibold">
          <span>{t("memory.memoryEntryDialogs.title")}</span>
          <Input
            aria-label={t("memory.memoryEntryDialogs.memoryTitle")}
            value={title}
            onChange={(event) => setTitle(event.target.value)}
          />
        </label>
        <label className="block space-y-2 text-xs font-semibold">
          <span>{t("memory.memoryEntryDialogs.content")}</span>
          <Textarea
            aria-label={t("memory.memoryEntryDialogs.memoryContent")}
            rows={6}
            value={content}
            onChange={(event) => setContent(event.target.value)}
          />
        </label>
        {save.isError && (
          <>
            <p role="alert" className="text-sm text-destructive">
              {colleagueFailure(save.error, t)}
            </p>
            {memory && (
              <Button
                variant="outline"
                size="sm"
                disabled={reread.isPending}
                onClick={() => reread.mutate()}
              >
                {t("memory.memoryEntryDialogs.reloadTheCurrentVersion")}</Button>
            )}
          </>
        )}
        {reread.isError && (
          <p role="alert" className="text-sm text-destructive">
            {colleagueFailure(reread.error, t)}
          </p>
        )}
        {current && current.revision !== memory?.revision && (
          <Disclosure title={t("memory.actions.latestContent")} defaultOpen>
            <p className="whitespace-pre-wrap break-words text-sm">
              {current.content}
            </p>
            <p className="mt-2 text-xs text-muted-foreground">
              {t("memory.memoryEntryDialogs.yourInputHasBeenRetainedConfirmThe")}</p>
          </Disclosure>
        )}
      </div>
    </Dialog>
  );
}
export function MemoryEntryHistory({
  ownerId,
  memory,
  onClose,
  onRestored,
}: {
  ownerId: string;
  memory: PersonalMemory;
  onClose: () => void;
  onRestored: () => void;
}) {
  const { t, formatDateTime } = useI18n();
  const [selected, setSelected] = useState("");
  const [current, setCurrent] = useState(memory);
  const paging = useCursorPagination(memory.id);
  const history = useQuery({
    queryKey: ["about-me", ownerId, "history", memory.id, current.revision, paging.cursor],
    queryFn: ({signal}) => listPersonalMemoryHistory(memory.id, paging.cursor, signal),
    retry: false,
    gcTime: 0,
  });
  const restore = useMutation({
    mutationFn: () =>
      restorePersonalMemory({
        id: memory.id,
        revision: Number(selected),
        expectedRevision: current.revision,
      }),
    onSuccess: onRestored,
  });
  const reread = useMutation({
    mutationFn: () => getPersonalMemory(memory.id),
    onSuccess: (value) => {
      setCurrent(value);
      restore.reset();
    },
  });
  return (
    <Dialog
      open
      title={t("memory.actions.history")}
      eyebrow={current.title}
      onClose={onClose}
      closeDisabled={restore.isPending}
      footer={
        <>
          <Button
            variant="ghost"
            disabled={restore.isPending}
            onClick={onClose}
          >
            {t("memory.memoryEntryDialogs.cancel")}</Button>
          <Button
            disabled={!selected || restore.isPending || restore.isError || reread.isPending || history.isError}
            onClick={() => restore.mutate()}
          >
            {restore.isPending ? t("memory.memoryEntryDialogs.recovering") : t("memory.memoryEntryDialogs.restoreSelectedVersion")}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <p className="text-xs text-muted-foreground">
          {t("memory.memoryEntryDialogs.recoveryPreservesVersionHistoryAndUsesThe")}</p>
        {history.isPending && <p role="status">{t("memory.memoryEntryDialogs.loadingHistory")}</p>}
        {history.isError && (
          <p role="alert" className="text-sm text-destructive">
            {colleagueFailure(history.error, t)}
          </p>
        )}
        {!history.isError && (
          <RadioGroup
            aria-label={t("memory.memoryEntryDialogs.selectBackgroundFactVersion")}
            value={selected}
            onValueChange={setSelected}
            disabled={restore.isPending}
          >
            {history.data?.items.map((item, index) => (
                <label
                  key={item.revision}
                  className="flex min-w-0 items-start gap-3 border-b border-border py-3"
                >
                  <RadioGroupItem
                    value={String(item.revision)}
                    aria-label={t("memory.actions.historyItem", { number: index + 1 })}
                  />
                  <span className="min-w-0">
                    <strong className="text-xs">
                      {formatDateTime(item.updatedAt)} · {t(item.event === "ADD" ? "memory.actions.historySaved" : item.event === "DELETE" ? "memory.actions.historyDeleted" : "memory.actions.historyUpdated")}
                    </strong>
                    <span className="mt-2 block whitespace-pre-wrap break-words text-sm">
                      {item.content}
                    </span>
                  </span>
                </label>
              ))}
          </RadioGroup>
        )}
        <CursorPagination page={paging.page} nextCursor={history.data?.nextCursor} busy={history.isFetching} onPrevious={paging.previous} onNext={() => paging.next(history.data?.nextCursor ?? "")} />
        {restore.isError && (
          <>
            <p role="alert" className="text-sm text-destructive">
              {colleagueFailure(restore.error, t)}
            </p>
            <Button variant="outline" size="sm" disabled={reread.isPending} onClick={() => reread.mutate()}>
              {t("memory.memoryEntryDialogs.reloadTheCurrentVersion")}
            </Button>
          </>
        )}
        {reread.isError && (
          <p role="alert" className="text-sm text-destructive">
            {colleagueFailure(reread.error, t)}
          </p>
        )}
        {current.revision !== memory.revision && (
          <Disclosure title={t("memory.actions.latestContent")} defaultOpen>
            <p className="whitespace-pre-wrap break-words text-sm">{current.content}</p>
            <p className="mt-2 text-xs text-muted-foreground">{t("memory.memoryEntryDialogs.yourInputHasBeenRetainedConfirmThe")}</p>
          </Disclosure>
        )}
      </div>
    </Dialog>
  );
}
