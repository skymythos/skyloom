import { useCallback, useEffect, useRef, useState } from "react";
import type { UseQueryResult } from "@tanstack/react-query";
import type { QueryStateSource } from "../../components/query-state";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { useFlow, useFusionAgentsApi, useSaveFlow } from "../../lib/fusion-agents/api-context";
import type { FlowDefinition, RunEnvironment } from "../../lib/fusion-agents/contract";
import { asVersionedDraft, newStep } from "../../lib/fusion-agents/flow-rules";
import { useAuthoringDraft } from "../../lib/use-authoring-draft";
import type { Translator } from "../../lib/i18n";
import { TraceIdButton } from "../../components/trace-id-button";
import { classifyError, describeError, type QueryFetchStatus } from "../../lib/query-feedback";
import { cn } from "../../lib/utils";

/** 保存状态。conflict 表示有人先保存了这个流程，需要重新加载最新内容。 */
export type SaveStatus = "idle" | "saving" | "saved" | "failed" | "conflict";

export interface SaveControl {
  status: SaveStatus;
  /** 最近一次保存失败的错误；未失败时为 null。 */
  error: unknown;
  /** 本次编辑是否有尚未提交到服务端的本地修改。 */
  dirty: boolean;
  /** 最近一次尝试的保存方式。 */
  mode: "draft" | "publish" | null;
  /** 重试最近一次失败的保存。 */
  retry: () => void;
  /** 丢弃本地修改，重新载入服务端版本或重置空白草稿。 */
  reload: () => void;
}

export type NewFlowCreationStage = "assistant" | "form";

type NewFlowSessionState = {
  flow: FlowDefinition;
  dirty: boolean;
  stage: NewFlowCreationStage;
};

type NewFlowDraftMemory = {
  flowId: string;
  draft: FlowDefinition;
  dirty: boolean;
};

function blankNewFlow(workspaceId: string, t: Translator): FlowDefinition {
  return {
    authoringVersion: 2,
    id: `flow-${Date.now().toString(36)}`,
    workspaceId,
    name: "",
    description: "",
    mode: "single",
    environmentId: "",
    steps: [newStep("s1", t("agents.flows.newStepName", { count: 1 }))],
    trigger: { kind: "manual" },
    deliverTo: null,
    notifications: [],
    policy: { budgetUsd: 0, timeoutMinutes: 20, whenBusy: "skip" },
    state: "draft",
    changed: false,
    draftRevision: 0,
    publishedRevision: null,
    updatedAt: "",
  };
}

function saveStatus(save: { isPending: boolean; isError: boolean; isSuccess: boolean; error: unknown }, dirty: boolean, savedOnce: boolean): SaveStatus {
  if (save.isPending) return "saving";
  if (save.isError) return classifyError(save.error) === "conflict" ? "conflict" : "failed";
  if (!dirty && (save.isSuccess || savedOnce)) return "saved";
  return "idle";
}

/**
 * 显式双轨保存草稿管理（不自动发送服务端写请求）：
 * - 新建流程（isNew）完全保留在前端会话内存中，不预先写入 `"未命名流程"`；
 * - 已有流程加载后只在本地记录修改（dirty），仅当点击“保存草稿”或“保存并启用 / 保存并生效”时提交服务端；
 * - 保存失败时保留全部本地修改并支持原样重试；冲突（409）时提供重新加载。
 */
export function useDraft(id: string, options: { isNew?: boolean; workspaceId: string; defaultEnvironmentId?: string } = { workspaceId: "" }) {
  const { isNew = false, workspaceId, defaultEnvironmentId = "" } = options;
  const { t } = useI18n();
  const api = useFusionAgentsApi();
  const saveFlow = useSaveFlow();
  const { mutateAsync: saveAsync, reset } = saveFlow;
  const query = useFlow(id, !isNew);

  const [newSession, setNewSession] = useAuthoringDraft<NewFlowSessionState>(
    workspaceId,
    "automation-new-draft",
    () => ({ flow: blankNewFlow(workspaceId, t), dirty: false, stage: "assistant" }),
  );
  const [editMemory, setEditMemory] = useAuthoringDraft<NewFlowDraftMemory | null>(
    workspaceId,
    isNew ? "automation-edit-draft:none" : `automation-edit-draft:${id}`,
    () => null,
  );

  const [draft, setDraft] = useState<FlowDefinition | null>(() => {
    if (isNew) {
      const flow = asVersionedDraft(newSession.flow);
      return !flow.environmentId && defaultEnvironmentId ? { ...flow, environmentId: defaultEnvironmentId } : flow;
    }
    if (editMemory && editMemory.flowId === id) return editMemory.draft;
    return null;
  });
  const [dirty, setDirty] = useState<boolean>(() => {
    if (isNew) return newSession.dirty;
    if (editMemory && editMemory.flowId === id) return editMemory.dirty;
    return false;
  });
  const [savedOnce, setSavedOnce] = useState(false);
  const [lastMode, setLastMode] = useState<"draft" | "publish" | null>(null);
  // 显式丢弃草稿或重新加载后递增，强制重建编辑器中的局部缓存。
  const [resetVersion, setResetVersion] = useState(0);

  const failedAttempt = useRef<{ flow: FlowDefinition; draftOnly: boolean } | null>(null);
  const latest = useRef<FlowDefinition | null>(draft);
  latest.current = draft;

  // 新建模式下可用环境就绪后补全默认环境，且不视为用户修改。
  useEffect(() => {
    if (!isNew || !defaultEnvironmentId) return;
    const current = latest.current;
    if (!current || current.environmentId) return;
    const next = { ...current, environmentId: defaultEnvironmentId };
    latest.current = next;
    setDraft(next);
    setNewSession((session) => (session.flow.environmentId ? session : { ...session, flow: next }));
  }, [isNew, defaultEnvironmentId, setNewSession]);

  // 已有流程读取或刷新服务端数据时，仅在尚未加载或无本地脏改动时覆盖；否则只同步元数据。
  useEffect(() => {
    if (isNew) return;
    const server = query.data;
    if (!server) return;
    setDraft((current) => {
      if (!current || (!dirty && server.draftRevision >= current.draftRevision)) return server;
      if (server.draftRevision < current.draftRevision) return current;
      return { ...current, state: server.state, publishedRevision: server.publishedRevision };
    });
  }, [dirty, isNew, query.data]);

  const syncMemory = useCallback((next: FlowDefinition, nextDirty: boolean) => {
    if (isNew) {
      setNewSession((session) => ({ ...session, flow: next, dirty: nextDirty }));
    } else if (nextDirty) {
      setEditMemory({ flowId: id, draft: next, dirty: true });
    } else {
      setEditMemory(null);
    }
  }, [id, isNew, setEditMemory, setNewSession]);

  const send = useCallback((flow: FlowDefinition, draftOnly: boolean) => {
    const attempt = { flow, draftOnly };
    setLastMode(draftOnly ? "draft" : "publish");
    failedAttempt.current = attempt;
    return saveAsync(attempt).then((saved) => {
      failedAttempt.current = null;
      latest.current = saved;
      setDraft(saved);
      setDirty(false);
      setSavedOnce(true);
      syncMemory(saved, false);
      return saved;
    });
  }, [saveAsync, syncMemory]);

  const update = useCallback((patch: Partial<FlowDefinition>) => {
    const current = latest.current;
    if (!current) return;
    const next = { ...current, ...patch };
    latest.current = next;
    reset();
    setDraft(next);
    setDirty(true);
    setSavedOnce(false);
    syncMemory(next, true);
  }, [reset, syncMemory]);

  /** 显式发布或覆盖生效（draftOnly = false）。 */
  const saveNow = useCallback(async (flow: FlowDefinition) => send(flow, false), [send]);

  /** 显式保存草稿（draftOnly = true）；新建草稿未填写名称时兜底填入“未命名流程”。 */
  const saveDraftNow = useCallback(async (flow: FlowDefinition) => {
    const normalized = flow.name.trim() ? flow : { ...flow, name: t("agents.flows.untitled") };
    return send(normalized, true);
  }, [send, t]);

  const retry = useCallback(() => {
    const flow = latest.current;
    if (!flow) return;
    const draftOnly = failedAttempt.current?.draftOnly ?? true;
    void send(flow, draftOnly).catch(() => undefined);
  }, [send]);

  const reload = useCallback(() => {
    if (isNew) {
      const fresh = blankNewFlow(workspaceId, t);
      if (defaultEnvironmentId) fresh.environmentId = defaultEnvironmentId;
      failedAttempt.current = null;
      reset();
      setDirty(false);
      setSavedOnce(false);
      setLastMode(null);
      setDraft(fresh);
      setNewSession({ flow: fresh, dirty: false, stage: "assistant" });
      setResetVersion((version) => version + 1);
      return;
    }
    void query.refetch().then((fresh) => {
      if (!fresh.isSuccess || !fresh.data) return;
      failedAttempt.current = null;
      reset();
      setDirty(false);
      setSavedOnce(false);
      setLastMode(null);
      setEditMemory(null);
      setDraft(fresh.data);
      setResetVersion((version) => version + 1);
    });
  }, [defaultEnvironmentId, isNew, query, reset, setEditMemory, setNewSession, t, workspaceId]);

  const discardLocalChanges = useCallback(() => {
    if (isNew) {
      reload();
      return;
    }
    if (!query.data) return;
    failedAttempt.current = null;
    reset();
    setDirty(false);
    setSavedOnce(false);
    setLastMode(null);
    setEditMemory(null);
    setDraft(query.data);
    setResetVersion((version) => version + 1);
  }, [isNew, query.data, reload, reset, setEditMemory]);

  const discardUnpublishedDraft = useCallback(async (): Promise<FlowDefinition | null> => {
    const current = latest.current;
    if (!current || current.publishedRevision === null) return null;
    const live = await api.getFlow(current.id, current.publishedRevision);
    return send({ ...live, draftRevision: current.draftRevision }, false);
  }, [api, send]);

  const setCreationStage = useCallback((stage: NewFlowCreationStage) => {
    if (!isNew) return;
    setNewSession((session) => (session.stage === stage ? session : { ...session, stage }));
  }, [isNew, setNewSession]);

  const resetNewDraft = useCallback(() => {
    if (!isNew) return;
    const fresh = blankNewFlow(workspaceId, t);
    setNewSession({ flow: fresh, dirty: false, stage: "assistant" });
  }, [isNew, setNewSession, t, workspaceId]);

  return {
    draft,
    isNew,
    isDirty: dirty,
    creationStage: newSession.stage,
    setCreationStage,
    resetNewDraft,
    resetVersion,
    update,
    saveNow,
    saveDraftNow,
    discardLocalChanges,
    discardUnpublishedDraft,
    query,
    save: {
      status: saveStatus(saveFlow, dirty, savedOnce),
      error: saveFlow.error,
      dirty,
      mode: lastMode,
      retry,
      reload,
    } satisfies SaveControl,
  };
}

/**
 * 编辑页等待编排、Agent、能力要求与环境状态：任一个首次读取失败就显示错误，
 * 重试只重新读取失败的查询。新建编排尚未写入服务端时不等待 query，仅检查环境与能力依赖。
 */
export function editorSource(flow: UseQueryResult<FlowDefinition> | null, envs: UseQueryResult<RunEnvironment[]>, ...requirements: UseQueryResult<unknown>[]): QueryStateSource {
  const queries = [...(flow ? [flow] : []), envs, ...requirements] as const;
  const failed = queries.find((q) => q.status === "error");
  const pending = queries.some((q) => q.status === "pending");
  return {
    status: failed ? "error" : pending ? "pending" : "success",
    error: failed?.error,
    data: !pending && !failed && (!flow || flow.data) && envs.data ? [flow?.data, envs.data] : undefined,
    refetch: () => Promise.all(queries.filter((q) => q.status === "error").map((q) => q.refetch())),
    isFetching: queries.some((q) => q.isFetching),
    fetchStatus: combinedFetchStatus(queries.map((q) => q.fetchStatus)),
  };
}

/** 合并多个查询的 fetchStatus：任一个在等待网络就是 paused，否则任一个在请求就是 fetching。 */
export function combinedFetchStatus(statuses: QueryFetchStatus[]): QueryFetchStatus {
  if (statuses.includes("paused")) return "paused";
  return statuses.some((s) => s !== "idle") ? "fetching" : "idle";
}

/**
 * 保存的状态文字，放在编辑页标题下的状态说明里。
 * role="status" 的元素一直挂载，只更新内容；还没有保存时元素为空，并且不参与布局（sr-only）。
 */
export function SaveIndicator({ save }: { save: SaveControl }) {
  const { t } = useI18n();
  const idle = save.status === "idle";
  const failed = save.status === "failed" || save.status === "conflict";
  return (
    <span role="status" data-slot="save-status" data-status={save.status} className={cn(idle && "sr-only", failed && "inline-flex items-center gap-1 text-destructive")}>
      {idle ? null : failed
        ? <SaveFailure save={save} />
        : t(save.status === "saving" ? "agents.flows.save.saving" : "agents.flows.save.saved")}
    </span>
  );
}

/**
 * 保存失败的说明。冲突时只能重新加载；其他失败说明原因（describeError 的文案）。
 * 只有可以重试的失败（断网、服务不可用、未知错误）才给“重试”；403、400 这类失败重试也不会成功，只给原因和错误编号。
 */
function SaveFailure({ save }: { save: SaveControl }) {
  const { t } = useI18n();
  if (save.status === "conflict") return <>{t("agents.flows.save.conflict")}
    <Button variant="link" size="inline" className="text-xs text-destructive" onClick={save.reload}>{t("agents.flows.save.reload")}</Button></>;
  const described = describeError(save.error, { t });
  const canRetry = described.retryable || described.kind === "unknown";
  return <>{t("agents.flows.save.failedReason", { reason: described.message })}
    {canRetry && <Button variant="link" size="inline" className="text-xs text-destructive" onClick={save.retry}>{t("common.retry")}</Button>}
    <TraceIdButton error={save.error} inline className="ml-0" /></>;
}
