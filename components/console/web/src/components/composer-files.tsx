import { formatTranslatedError, LocalizedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { FileUp, FolderUp } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { listProjectRepositories } from "../api/chat-project-repositories";
import { currentExecutionEnvironment, executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import * as httpApi from "../lib/http-api";
import { listSessionRepositories, prepareChatConversation } from "../lib/http-api";
import type { RepositoryCloneJob } from "../lib/http-api";
import type { ChatConversationDetail } from "../lib/types";
import { createRequestId } from "../lib/request-id";
import { editSessionWorkspaceFile } from "../lib/session-file-commands";
import { formatSessionUploadError, uploadSingleSessionFile, validateUploadFile } from "../lib/session-file-upload-utils";
import { ComposerFilesPanel, ComposerRepositoryControl, type ComposerTarget } from "./composer-files-panel";
import { useSessionEditor, workspaceFilesMarker } from "./session-editor-state";
import { Button } from "./ui/button";
import { DropdownMenuItem } from "./ui/dropdown-menu";

interface Context { repository?: string; paths: string[] }
export interface QueuedUploadItem {
  id: string;
  file: File;
  path: string;
  status: "waking" | "waiting" | "preparing" | "uploading" | "conflict" | "error";
  error?: string;
  revision?: string;
  retryable: boolean;
  overwrite?: boolean;
}
export interface ComposerUploadTransport {
  list?: typeof httpApi.listChatSessionFiles;
  read?: typeof httpApi.readChatSessionFile;
  edit?: typeof editSessionWorkspaceFile;
}
const scopeKey = (workspaceId: string, environmentKey: string, projectId: string | undefined, conversationId: string) => JSON.stringify([workspaceId, environmentKey, projectId ?? "", conversationId]);
const isActiveUploadStatus = (status: QueuedUploadItem["status"]) => status === "waking" || status === "waiting" || status === "preparing" || status === "uploading";
const isBlockedUploadStatus = (status: QueuedUploadItem["status"]) => status === "conflict" || status === "error";

/** 仅补充用户选择的工作路径；不修改 Git 分支，也不改变会话的权限范围。 */
export function promptWithWorkspaceFiles(text: string, repository: string | undefined, paths: string[]) {
  if (!repository && !paths.length) return text;
  return `${text}${workspaceFilesMarker}${JSON.stringify({ ...(repository ? { workingRepository: `repositories/${repository}` } : {}), ...(paths.length ? { materials: paths.map((path) => `inputs/${path}`) } : {}) })}`;
}

export function useComposerFiles({ workspaceId, conversationId, runtimeId, projectId, environment = currentExecutionEnvironment(), enabled, disabled, onPrepared, prepareConversation, onManageRepositories, repositoryScope = "project", allowClone = true, disableRepositories = false, draftScope, ready = true, environmentReady = true, ensureEnvironmentReady, uploadTransport }: {
  workspaceId: string; conversationId: string; runtimeId?: string; projectId?: string; environment?: ExecutionEnvironment; enabled: boolean; disabled: boolean;
  onPrepared: (detail: ChatConversationDetail) => void;
  prepareConversation?: (idempotencyKey: string) => Promise<ChatConversationDetail>;
  onManageRepositories?: () => void;
  repositoryScope?: "project" | "conversation";
  allowClone?: boolean;
  disableRepositories?: boolean;
  draftScope?: string;
  ready?: boolean;
  environmentReady?: boolean;
  ensureEnvironmentReady?: () => Promise<void>;
  uploadTransport?: ComposerUploadTransport;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const environmentKey = executionEnvironmentKey(environment);
  const scope = scopeKey(workspaceId, environmentKey, projectId, conversationId || (draftScope ? `new:${draftScope}` : ""));
  const currentScope = useRef(scope); currentScope.current = scope;
  const writable = useRef(enabled && !disabled); writable.current = enabled && !disabled;
  useEffect(() => { writable.current = enabled && !disabled; return () => { writable.current = false; }; }, [enabled, disabled]);
  const enabledRef = useRef(enabled); enabledRef.current = enabled;
  const environmentReadyRef = useRef(environmentReady); environmentReadyRef.current = environmentReady;
  const ensureEnvironmentReadyRef = useRef(ensureEnvironmentReady); ensureEnvironmentReadyRef.current = ensureEnvironmentReady;
  const uploadTransportRef = useRef(uploadTransport); uploadTransportRef.current = uploadTransport;
  const onPreparedRef = useRef(onPrepared); onPreparedRef.current = onPrepared;
  const prepareConversationRef = useRef(prepareConversation); prepareConversationRef.current = prepareConversation;
  const sessionEditor = useSessionEditor(workspaceId, conversationId);
  const sessionEditorRef = useRef(sessionEditor); sessionEditorRef.current = sessionEditor;
  const mountedRef = useRef(true);
  useEffect(() => { mountedRef.current = true; return () => { mountedRef.current = false; }; }, []);
  const pickerRef = useRef<HTMLInputElement>(null);
  const folderRef = useRef<HTMLInputElement>(null);
  const repositoryControlRef = useRef<HTMLDivElement>(null);
  const repositoryFocusRef = useRef<HTMLElement | null>(null);
  const operation = useRef(false);
  const prepareKey = useRef<{ scope: string; runtimeId?: string; key: string } | undefined>(undefined);
  useEffect(() => { if (prepareKey.current?.scope !== scope) prepareKey.current = undefined; }, [scope]);
  const [contexts, setContexts] = useState<Record<string, Context>>({});
  const context = contexts[scope] ?? { paths: [] };
  const [queuedByScope, setQueuedByScope] = useState<Record<string, QueuedUploadItem[]>>({});
  const queuedByScopeRef = useRef<Record<string, QueuedUploadItem[]>>({});
  const drainingScopesRef = useRef(new Set<string>());
  const cancelledIdsRef = useRef(new Set<string>());
  const [wakingScopes, setWakingScopes] = useState<Record<string, boolean>>({});
  const queued = queuedByScope[scope] ?? [];
  const pendingUploadCount = queued.filter((item) => isActiveUploadStatus(item.status)).length;
  const blockedUploadCount = queued.filter((item) => isBlockedUploadStatus(item.status)).length;
  const wakingForUpload = Boolean(wakingScopes[scope]);
  const [target, setTarget] = useState<ComposerTarget>();
  const activeTarget = target && target.scope === scope ? target : undefined;
  const [preparing, setPreparing] = useState(false);
  const [error, setError] = useState<{ scope: string; message: string }>();
  // 项目仓库在首条消息前已经存在，不应等待会话 ID，也不应查询独立会话目录。
  const useProjectRepositories = Boolean(projectId && repositoryScope === "project");
  const canSessionClone = Boolean(!projectId && allowClone && !disableRepositories);
  const canAddRepository = !disableRepositories && (canSessionClone || Boolean(onManageRepositories));
  const repositoryQueryKey = useProjectRepositories
    ? ["project-repositories", workspaceId, environmentKey, projectId]
    : ["chat-session-git", workspaceId, conversationId, "repositories", environmentKey];
  const repositories = useQuery({
    queryKey: repositoryQueryKey,
    queryFn: async (): Promise<Awaited<ReturnType<typeof listProjectRepositories>>> => useProjectRepositories ? listProjectRepositories(workspaceId, projectId!, environmentKey) : listSessionRepositories(workspaceId, conversationId, environment),
    enabled: enabled && environmentReady && !disableRepositories && Boolean(workspaceId && (useProjectRepositories || conversationId)),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, idleMs: 30_000, maxMs: 60_000, when: () => Boolean(activeTarget) }),
  });
  const availableRepositories = (repositories.data?.repositories ?? []).filter((repository) => !useProjectRepositories || !repositories.data?.detachedRepositories?.includes(repository.path));
  const selected = availableRepositories.find((repository) => repository.path === context.repository);
  const busy = !enabled || disabled || preparing || Boolean(target && target.scope === scope);
  const setRepository = (repository?: string) => setContexts((items) => ({ ...items, [scope]: { ...(items[scope] ?? { paths: [] }), repository } }));
  const setScopeWaking = (targetScope: string, waking: boolean) => {
    setWakingScopes((prev) => Boolean(prev[targetScope]) === waking ? prev : { ...prev, [targetScope]: waking });
  };
  const updateQueuedScope = (targetScope: string, updater: (list: QueuedUploadItem[]) => QueuedUploadItem[]) => {
    const current = queuedByScopeRef.current[targetScope] ?? [];
    const next = updater(current);
    if (next.length) {
      queuedByScopeRef.current = { ...queuedByScopeRef.current, [targetScope]: next };
    } else {
      const copy = { ...queuedByScopeRef.current };
      delete copy[targetScope];
      queuedByScopeRef.current = copy;
    }
    setQueuedByScope(queuedByScopeRef.current);
  };
  const addPath = async (targetScope: string, path: string, targetConversationId = conversationId) => {
    setContexts((items) => ({ ...items, [targetScope]: { ...(items[targetScope] ?? { paths: [] }), paths: [...new Set([...(items[targetScope]?.paths ?? []), path])] } }));
    await client.invalidateQueries({ queryKey: ["chat-session-files", workspaceId, targetConversationId, "inputs"] });
  };
  const drainUploadQueue = async (entryScope: string, initialConversationId: string, initialRuntimeId?: string) => {
    if (drainingScopesRef.current.has(entryScope)) return;
    drainingScopesRef.current.add(entryScope);
    let activeScope = entryScope;
    let targetConversationId = initialConversationId;
    let wokeInDrain = false;
    const isStillInScope = () => mountedRef.current && enabledRef.current && (currentScope.current === entryScope || currentScope.current === activeScope);
    try {
      while (isStillInScope()) {
        const list = queuedByScopeRef.current[activeScope] ?? [];
        const hasRunnable = list.some((item) => item.status === "waking" || item.status === "waiting" || item.status === "preparing");
        if (!hasRunnable) break;

        if (!environmentReadyRef.current && !wokeInDrain && ensureEnvironmentReadyRef.current) {
          updateQueuedScope(activeScope, (items) =>
            items.map((item) => (item.status === "waiting" || item.status === "preparing" ? { ...item, status: "waking", error: undefined } : item)),
          );
          setScopeWaking(activeScope, true);
          try {
            await ensureEnvironmentReadyRef.current();
            wokeInDrain = true;
            environmentReadyRef.current = true;
          } catch (cause) {
            const message = formatSessionUploadError(cause, t, "inputs");
            updateQueuedScope(activeScope, (items) =>
              items.map((item) => (item.status === "waking" ? { ...item, status: "error", retryable: true, error: message } : item)),
            );
            break;
          } finally {
            setScopeWaking(activeScope, false);
          }
          if (!isStillInScope()) break;
        }

        const stillRunnable = (queuedByScopeRef.current[activeScope] ?? []).some((item) => item.status === "waking" || item.status === "waiting" || item.status === "preparing");
        if (!stillRunnable) break;

        if (!targetConversationId) {
          updateQueuedScope(activeScope, (items) =>
            items.map((item) => (item.status === "waking" || item.status === "waiting" ? { ...item, status: "preparing", error: undefined } : item)),
          );
          try {
            if (prepareKey.current?.scope !== activeScope || prepareKey.current?.runtimeId !== initialRuntimeId) {
              prepareKey.current = { scope: activeScope, runtimeId: initialRuntimeId, key: createRequestId() };
            }
            const detail = await (prepareConversationRef.current
              ? prepareConversationRef.current(prepareKey.current.key)
              : prepareChatConversation(workspaceId, prepareKey.current.key, initialRuntimeId, projectId, environment));
            if (!isStillInScope()) break;
            targetConversationId = detail.conversation.id;
            const preparedScope = scopeKey(workspaceId, environmentKey, projectId, targetConversationId);
            if (preparedScope !== activeScope) {
              const previousScope = activeScope;
              const movingQueue = queuedByScopeRef.current[previousScope] ?? [];
              const mergedQueue = [...(queuedByScopeRef.current[preparedScope] ?? []), ...movingQueue];
              const nextQueuedMap = { ...queuedByScopeRef.current };
              delete nextQueuedMap[previousScope];
              if (mergedQueue.length) nextQueuedMap[preparedScope] = mergedQueue;
              queuedByScopeRef.current = nextQueuedMap;
              setQueuedByScope(nextQueuedMap);
              setContexts((items) => {
                const prevCtx = items[previousScope];
                if (!prevCtx) return items;
                const existingCtx = items[preparedScope] ?? { paths: [] };
                return {
                  ...items,
                  [preparedScope]: {
                    repository: existingCtx.repository ?? prevCtx.repository,
                    paths: [...new Set([...existingCtx.paths, ...prevCtx.paths])],
                  },
                };
              });
              drainingScopesRef.current.add(preparedScope);
              drainingScopesRef.current.delete(previousScope);
              activeScope = preparedScope;
            }
            onPreparedRef.current(detail);
          } catch (cause) {
            const message = formatSessionUploadError(cause, t, "inputs");
            updateQueuedScope(activeScope, (items) =>
              items.map((item) => (item.status === "preparing" ? { ...item, status: "error", retryable: true, error: message } : item)),
            );
            break;
          }
          if (!isStillInScope()) break;
        }

        const nextItem = (queuedByScopeRef.current[activeScope] ?? []).find(
          (item) => item.status === "waking" || item.status === "waiting" || item.status === "preparing",
        );
        if (!nextItem) break;

        updateQueuedScope(activeScope, (items) =>
          items.map((item) => (item.id === nextItem.id ? { ...item, status: "uploading", error: undefined } : item)),
        );

        const listFiles = uploadTransportRef.current?.list ?? httpApi.listChatSessionFiles;
        const readFile = uploadTransportRef.current?.read ?? httpApi.readChatSessionFile;
        const editFile = uploadTransportRef.current?.edit ?? editSessionWorkspaceFile;
        const autoWakeOnSleeping = environment.kind === "cloud" && !uploadTransportRef.current;

        try {
          const outcome = await uploadSingleSessionFile({
            workspaceId,
            conversationId: targetConversationId,
            scope: "inputs",
            file: nextItem.file,
            path: nextItem.path,
            overwrite: Boolean(nextItem.overwrite),
            revision: nextItem.revision,
            hasDraft: (path) =>
              sessionEditorRef.current.documents.some(
                (document) => document.scope === "inputs" && document.file.path === path && (document.text !== document.base || Boolean(document.saving)),
              ),
            listFiles,
            readFile,
            editFile,
            isCancelled: () => !isStillInScope() || cancelledIdsRef.current.has(nextItem.id),
            autoWakeOnSleeping,
          });
          if (!isStillInScope() || cancelledIdsRef.current.has(nextItem.id) || outcome.status === "cancelled") {
            updateQueuedScope(activeScope, (items) => items.filter((item) => item.id !== nextItem.id));
            continue;
          }
          if (outcome.status === "conflict") {
            updateQueuedScope(activeScope, (items) =>
              items.map((item) => (item.id === nextItem.id ? { ...item, status: "conflict", revision: outcome.revision, error: undefined } : item)),
            );
            continue;
          }
          updateQueuedScope(activeScope, (items) => items.filter((item) => item.id !== nextItem.id));
          await addPath(activeScope, nextItem.path, targetConversationId);
        } catch (cause) {
          if (!isStillInScope() || cancelledIdsRef.current.has(nextItem.id)) {
            updateQueuedScope(activeScope, (items) => items.filter((item) => item.id !== nextItem.id));
            continue;
          }
          const message = formatSessionUploadError(cause, t, "inputs");
          updateQueuedScope(activeScope, (items) =>
            items.map((item) => (item.id === nextItem.id ? { ...item, status: "error", retryable: true, error: message } : item)),
          );
        }
      }
    } finally {
      setScopeWaking(entryScope, false);
      setScopeWaking(activeScope, false);
      drainingScopesRef.current.delete(entryScope);
      drainingScopesRef.current.delete(activeScope);
    }
  };
  const enqueueLocalUploads = (files: File[]) => {
    if (!enabled || disabled || !files.length) return;
    const entryScope = currentScope.current;
    const initialStatus: QueuedUploadItem["status"] = environmentReadyRef.current ? "waiting" : "waking";
    let hasValid = false;
    const appended: QueuedUploadItem[] = files.map((file) => {
      const path = file.webkitRelativePath || file.name;
      const validationError = validateUploadFile(file, path, t);
      if (validationError) {
        return { id: createRequestId(), file, path, status: "error", error: validationError, retryable: false };
      }
      hasValid = true;
      return { id: createRequestId(), file, path, status: initialStatus, retryable: true };
    });
    updateQueuedScope(entryScope, (items) => [...items, ...appended]);
    if (hasValid) {
      void drainUploadQueue(entryScope, conversationId, runtimeId);
    }
  };
  const removeQueuedUpload = (id: string) => {
    cancelledIdsRef.current.add(id);
    updateQueuedScope(scope, (items) => items.filter((item) => item.id !== id));
  };
  const overwriteQueuedUpload = (id: string) => {
    const nextStatus: QueuedUploadItem["status"] = environmentReadyRef.current ? "waiting" : "waking";
    updateQueuedScope(scope, (items) =>
      items.map((item) => (item.id === id ? { ...item, status: nextStatus, overwrite: true, error: undefined } : item)),
    );
    void drainUploadQueue(scope, conversationId, runtimeId);
  };
  const retryQueuedUpload = (id: string) => {
    const targetItem = (queuedByScopeRef.current[scope] ?? []).find((item) => item.id === id);
    if (!targetItem || !targetItem.retryable) return;
    const nextStatus: QueuedUploadItem["status"] = environmentReadyRef.current ? "waiting" : "waking";
    updateQueuedScope(scope, (items) =>
      items.map((item) => (item.id === id ? { ...item, status: nextStatus, error: undefined } : item)),
    );
    void drainUploadQueue(scope, conversationId, runtimeId);
  };
  const handleSelectedFiles = (files: File[]) => {
    if (!enabled || disabled || !files.length) return;
    const currentQueued = queuedByScopeRef.current[scope] ?? [];
    if (environmentReadyRef.current && currentQueued.length === 0) {
      void open(files);
      return;
    }
    enqueueLocalUploads(files);
  };
  const open = async (files?: File[], retryInput?: RepositoryCloneJob["retryInput"]) => {
    if (operation.current || !enabled || disabled || (!files && !canSessionClone) || (files && !files.length)) return;
    operation.current = true; setPreparing(true); setError(undefined);
    try {
      let id = conversationId;
      if (!id) {
        if (prepareKey.current?.scope !== scope || prepareKey.current?.runtimeId !== runtimeId) prepareKey.current = { scope, runtimeId, key: createRequestId() };
        const detail = await (prepareConversation ? prepareConversation(prepareKey.current.key) : prepareChatConversation(workspaceId, prepareKey.current.key, runtimeId, projectId, environment));
        if (currentScope.current !== scope || !writable.current) return;
        id = detail.conversation.id;
        const preparedScope = scopeKey(workspaceId, environmentKey, projectId, id);
        setContexts((items) => ({ ...items, [preparedScope]: items[scope] ?? { paths: [] } }));
        onPrepared(detail);
      }
      if (currentScope.current !== scope || !writable.current) return;
      setTarget({ originScope: scope, scope: scopeKey(workspaceId, environmentKey, projectId, id), workspaceId, conversationId: id, files, retryInput });
    } catch (cause) {
      if (currentScope.current === scope) setError({ scope, message: formatTranslatedError(t, cause, "chat.composerFiles.unableToPrepareSessionFilePleaseTry") });
    } finally { operation.current = false; setPreparing(false); }
  };
  const addRepository = () => {
    if (busy) return;
    if (onManageRepositories) {
      onManageRepositories();
      return;
    }
    void open();
  };
  useEffect(() => { if (target && target.originScope !== scope && target.scope !== scope) setTarget(undefined); }, [scope, target]);
  useEffect(() => {
    repositoryFocusRef.current = repositoryControlRef.current?.querySelector<HTMLElement>("button") ?? null;
  });
  const addPathForDialog = (targetScope: string, path: string) => addPath(targetScope, path);
  const close = () => {
    setTarget(undefined);
    // 准备新会话会替换原入口；等弹窗卸载和禁用解除后回到当前代码胶囊。
    if (target && !target.files) requestAnimationFrame(() => {
      if (target.scope === currentScope.current) repositoryControlRef.current?.querySelector<HTMLButtonElement>("button")?.focus();
    });
  };
  const menuItems = <>
    <DropdownMenuItem disabled={busy} onSelect={() => pickerRef.current?.click()}><FileUp size={13} />{t("chat.composerFiles.uploadFiles")}</DropdownMenuItem>
    <DropdownMenuItem disabled={busy} onSelect={() => folderRef.current?.click()}><FolderUp size={13} />{t("chat.composerFiles.uploadFolder")}</DropdownMenuItem>
  </>;
  const repositoryControl = enabled && environmentReady && (canAddRepository || context.repository || availableRepositories.length > 0) && (
    <ComposerRepositoryControl
      repositoryControlRef={repositoryControlRef}
      canAddRepository={canAddRepository}
      selectedRepository={context.repository}
      availableRepositories={availableRepositories}
      repositoriesLoading={repositories.isLoading}
      repositoriesIsError={repositories.isError}
      busy={busy}
      preparing={preparing}
      onAddRepository={addRepository}
      onSelectRepository={setRepository}
    />
  );
  const panel = enabled && (
    <ComposerFilesPanel
      scope={scope}
      pickerRef={pickerRef}
      folderRef={folderRef}
      onSelectedFiles={handleSelectedFiles}
      busy={busy}
      environmentReady={environmentReady}
      repositoriesIsError={repositories.isError}
      repositoriesIsPending={repositories.isPending}
      repositoriesTruncated={Boolean(repositories.data?.truncated)}
      onRefetchRepositories={() => void repositories.refetch()}
      selectedRepository={context.repository}
      hasSelectedRepository={Boolean(selected)}
      queued={queued}
      onOverwriteQueued={overwriteQueuedUpload}
      onRemoveQueued={removeQueuedUpload}
      onRetryQueued={retryQueuedUpload}
      uploadedPaths={context.paths}
      onRemoveUploadedPath={(path) => setContexts((items) => ({ ...items, [scope]: { ...items[scope], paths: items[scope].paths.filter((item) => item !== path) } }))}
      error={error}
      conversationId={conversationId}
      workspaceId={workspaceId}
      canSessionClone={canSessionClone}
      activeTarget={activeTarget}
      ready={ready}
      onCloseTarget={close}
      onAddPathForDialog={addPathForDialog}
      onStartedClone={() => {
        void client.invalidateQueries({ queryKey: repositoryQueryKey });
        void client.invalidateQueries({ predicate: query => query.queryKey[0] === "chat-conversation-preparation" && query.queryKey[2] === workspaceId && query.queryKey[3] === environmentKey && query.queryKey[4] === conversationId });
      }}
      onRetryClone={(input) => void open(undefined, input)}
    />
  );
  const attachActions = useMemo(() => <>
    <Button type="button" variant="ghost" size="sm" className="h-8 min-h-8 w-full justify-start gap-2.5 rounded-lg px-2.5 text-xs font-normal" disabled={busy} onClick={() => pickerRef.current?.click()}><FileUp className="size-3.5 text-muted-foreground" />{t("chat.composerFiles.uploadFiles")}</Button>
    <Button type="button" variant="ghost" size="sm" className="h-8 min-h-8 w-full justify-start gap-2.5 rounded-lg px-2.5 text-xs font-normal" disabled={busy} onClick={() => folderRef.current?.click()}><FolderUp className="size-3.5 text-muted-foreground" />{t("chat.composerFiles.uploadFolder")}</Button>
  </>, [busy, t]);
  return { menuItems, repositoryControl, repositoryFocusRef, panel, attachActions, uploadedPaths: context.paths, pendingUploadCount, blockedUploadCount, wakingForUpload, uploadFiles: handleSelectedFiles, moveContext: (id: string) => {
    if (!conversationId) setContexts((items) => ({ ...items, [scopeKey(workspaceId, environmentKey, projectId, id)]: items[scope] ?? { paths: [] } }));
  }, clearPaths: (submitted?: string[]) => {
    setContexts((items) => {
      const current = items[scope];
      if (!current?.paths.length) return items;
      const nextPaths = submitted ? current.paths.filter((path) => !submitted.includes(path)) : [];
      if (nextPaths.length === current.paths.length) return items;
      return { ...items, [scope]: { ...current, paths: nextPaths } };
    });
  }, restorePaths: (paths: string[]) => {
    if (!paths.length) return;
    setContexts((items) => {
      const current = items[scope] ?? { paths: [] };
      const merged = [...new Set([...current.paths, ...paths])];
      if (merged.length === current.paths.length) return items;
      return { ...items, [scope]: { ...current, paths: merged } };
    });
  }, restoreContext: (value?: Context) => setContexts((items) => ({ ...items, [scope]: value ?? { paths: [] } })), busy: preparing || Boolean(activeTarget), hasContext: Boolean(context.repository || context.paths.length || queued.length), selectedRepository: context.repository, setRepository, prompt: (text: string) => {
    if (context.repository && (!selected || repositories.isError)) throw new LocalizedError("chat.composerFiles.theSelectedRepositoryIsTemporarilyUnavailablePlease_d83b9f");
    return promptWithWorkspaceFiles(text, context.repository, context.paths);
  } };
}
