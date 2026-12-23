import { useReducer, type RefObject } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
  listChatProjectMemories,
  listChatProjectMemoryHistory,
  restoreChatProjectMemory,
  type ChatProjectMemory,
} from "../../api/chat-projects";
import { CursorPagination, useCursorPagination } from "../../components/cursor-pagination";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { Disclosure } from "../../components/ui/disclosure";
import { RadioGroup, RadioGroupItem } from "../../components/ui/radio-group";
import { useI18n } from "../../components/use-i18n";
import { useProjectCommandIdentity } from "../../components/use-project-command-identity";
import { formatTranslatedError, LocalizedError } from "../../lib/i18n-errors";

type State = {
  selected: string;
  current: ChatProjectMemory;
};

type Action =
  | { type: "select"; revision: string }
  | { type: "reloaded"; current: ChatProjectMemory };

function historyReducer(state: State, action: Action): State {
  switch (action.type) {
    case "select":
      return { ...state, selected: action.revision };
    case "reloaded":
      return { ...state, current: action.current };
  }
}

export function ProjectMemoryHistoryDialog({
  workspaceId,
  projectId,
  memory,
  onClose,
  onRestored,
  fallbackFocusRef,
}: {
  workspaceId: string;
  projectId: string;
  memory: ChatProjectMemory;
  onClose: () => void;
  onRestored: (restored: ChatProjectMemory) => void;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
}) {
  const { t, formatDateTime } = useI18n();
  const [state, dispatch] = useReducer(historyReducer, {
    selected: "",
    current: memory,
  });
  const command = useProjectCommandIdentity();
  const paging = useCursorPagination(memory.id);
  const history = useQuery({
    queryKey: [
      "chat-project-memory-history",
      workspaceId,
      projectId,
      memory.id,
      state.current.revision,
      paging.cursor,
    ],
    queryFn: ({ signal }) =>
      listChatProjectMemoryHistory(
        workspaceId,
        projectId,
        memory.id,
        { cursor: paging.cursor, size: 20 },
        signal,
      ),
    retry: false,
    gcTime: 0,
  });
  const restore = useMutation({
    mutationFn: () => {
      const payload = {
        workspaceId,
        projectId,
        id: memory.id,
        revision: Number(state.selected),
        expectedRevision: state.current.revision,
      };
      return restoreChatProjectMemory({
        ...payload,
        idempotencyKey: command.key(`memory-restore:${memory.id}`, payload),
      });
    },
    onSuccess: (restored) => {
      command.reset(`memory-restore:${memory.id}`);
      onRestored(restored);
    },
  });
  const reread = useMutation({
    mutationFn: async () => {
      const page = await listChatProjectMemories(workspaceId, projectId, {
        id: memory.id,
        size: 1,
      });
      const latest = page.items.find((item) => item.id === memory.id);
      if (!latest) {
        throw new LocalizedError(
          "memory.memoryEntryDialogs.thisMemoryNoLongerExistsOrIs",
        );
      }
      return latest;
    },
    onSuccess: (latest) => {
      dispatch({ type: "reloaded", current: latest });
      restore.reset();
    },
  });

  return (
    <Dialog
      layer="nested"
      open
      title={t("memory.actions.history")}
      eyebrow={state.current.title}
      onClose={onClose}
      closeDisabled={restore.isPending}
      busy={restore.isPending}
      fallbackFocusRef={fallbackFocusRef}
      footer={
        <>
          <Button
            variant="ghost"
            disabled={restore.isPending}
            onClick={onClose}
          >
            {t("memory.memoryEntryDialogs.cancel")}
          </Button>
          <Button
            disabled={
              !state.selected ||
              restore.isPending ||
              restore.isError ||
              reread.isPending ||
              history.isError
            }
            onClick={() => restore.mutate()}
          >
            {restore.isPending
              ? t("memory.memoryEntryDialogs.recovering")
              : t("memory.memoryEntryDialogs.restoreSelectedVersion")}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <p className="text-xs text-muted-foreground">
          {t("memory.memoryEntryDialogs.recoveryPreservesVersionHistoryAndUsesThe")}
        </p>
        {history.isPending && (
          <p role="status">{t("memory.memoryEntryDialogs.loadingHistory")}</p>
        )}
        {history.isError && (
          <p role="alert" className="text-sm text-destructive">
            {formatTranslatedError(t, history.error)}
          </p>
        )}
        {!history.isError && (
          <RadioGroup
            aria-label={t("memory.memoryEntryDialogs.selectBackgroundFactVersion")}
            value={state.selected}
            onValueChange={(revision) =>
              dispatch({ type: "select", revision })
            }
            disabled={restore.isPending}
          >
            {history.data?.items.map((item, index) => (
              <label
                key={item.revision}
                className="flex min-w-0 items-start gap-3 border-b border-border py-3"
              >
                <RadioGroupItem
                  value={String(item.revision)}
                  aria-label={t("memory.actions.historyItem", {
                    number: index + 1,
                  })}
                />
                <span className="min-w-0">
                  <strong className="text-xs">
                    {formatDateTime(item.updatedAt)} ·{" "}
                    {t(
                      item.event === "ADD"
                        ? "memory.actions.historySaved"
                        : item.event === "DELETE"
                          ? "memory.actions.historyDeleted"
                          : "memory.actions.historyUpdated",
                    )}
                  </strong>
                  {item.title && (
                    <span className="mt-1 block break-words text-xs font-medium text-muted-foreground">
                      {item.title}
                    </span>
                  )}
                  <span className="mt-1 block whitespace-pre-wrap break-words text-sm">
                    {item.content}
                  </span>
                </span>
              </label>
            ))}
          </RadioGroup>
        )}
        <CursorPagination
          page={paging.page}
          nextCursor={history.data?.nextCursor}
          busy={history.isFetching}
          onPrevious={paging.previous}
          onNext={() => paging.next(history.data?.nextCursor ?? "")}
        />
        {restore.isError && (
          <>
            <p role="alert" className="text-sm text-destructive">
              {formatTranslatedError(t, restore.error)}
            </p>
            <Button
              variant="outline"
              size="sm"
              disabled={reread.isPending}
              onClick={() => reread.mutate()}
            >
              {t("memory.memoryEntryDialogs.reloadTheCurrentVersion")}
            </Button>
          </>
        )}
        {reread.isError && (
          <p role="alert" className="text-sm text-destructive">
            {formatTranslatedError(t, reread.error)}
          </p>
        )}
        {state.current.revision !== memory.revision && (
          <Disclosure title={t("memory.actions.latestContent")} defaultOpen>
            <p className="whitespace-pre-wrap break-words text-sm">
              {state.current.content}
            </p>
            <p className="mt-2 text-xs text-muted-foreground">
              {t("memory.memoryEntryDialogs.yourInputHasBeenRetainedConfirmThe")}
            </p>
          </Disclosure>
        )}
      </div>
    </Dialog>
  );
}
