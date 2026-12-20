import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { useAgentsScope } from "../../lib/fusion-agents/api-context";
import { useI18n } from "../use-i18n";
import type { FieldSpec, FlowDefinition, RunDetail, TrialScope } from "../../lib/fusion-agents/contract";
import { LocalizedError } from "../../lib/i18n-errors";
import { flowInputs } from "../../lib/fusion-agents/flow-rules";
import { useCancelRun, useRequestRun } from "../../lib/fusion-agents/mutations";
import { agentsQuery } from "../../lib/fusion-agents/queries";
import { isRunFinished } from "../../lib/fusion-agents/query-keys";
import { inputRows, rejectedRunRequest, validInputs, type InputValidation } from "../../lib/fusion-agents/run-inputs";
import { createRequestId } from "../../lib/request-id";
import { validateDraft, type RunInputDraft } from "../../pages/fusion-agents/run-input-fields";
import type { SaveStatus } from "../../pages/fusion-agents/flow-draft";
import {
  bindingSnapshot,
  buildTypedUpstreamValues,
  buildUpstreamOutputsPayload,
  consumeNewFlowTrialHandoff,
  extractStepResultText,
  resolveUpstreamBindings,
  sampleUpstreamMock,
  stashNewFlowTrialHandoff,
  type ResolvedUpstreamState,
  type StepTrialCacheEntry,
} from "./trial-workbench-state";

type InlineTrialPhase = "closed" | "setup" | "active";
type InlineTrialScopeMode = "full" | "step";

type StartAttempt = {
  flowId: string;
  inputs: Record<string, unknown>;
  idempotencyKey: string;
  scope?: TrialScope;
};

interface Options {
  flow: FlowDefinition;
  isNew: boolean;
  isDirty: boolean;
  saveStatus: SaveStatus;
  saveDraftNow: (flow: FlowDefinition) => Promise<FlowDefinition>;
  onCreatedSaved: (saved: FlowDefinition) => void;
  openStepId: string | null;
  setOpenStepId: (id: string | null) => void;
}

export interface EditorTrialController {
  phase: InlineTrialPhase;
  scopeMode: InlineTrialScopeMode;
  targetStepId: string;
  inputsConfirmedOnce: boolean;
  inputsExpanded: boolean;
  revealInputs: boolean;
  draft: RunInputDraft;
  fields: FieldSpec[];
  validation: InputValidation;
  activeRunId: string;
  runQuery: UseQueryResult<RunDetail, Error>;
  running: boolean;
  savingBeforeTrial: boolean;
  requestPending: boolean;
  requestError: unknown;
  cancelPending: boolean;
  cancelError: unknown;
  uncertain: boolean;
  stepTrialCache: Record<string, StepTrialCacheEntry>;
  upstreamMocks: Record<string, Record<string, string>>;
  upstreamState: ResolvedUpstreamState;
  promptChanged: boolean;
  openFullTrial: () => void;
  openStepTrial: (stepId: string) => void;
  closeWorkbench: () => void;
  reopenWorkbench: () => void;
  toggleInputsExpanded: () => void;
  setDraft: (next: RunInputDraft) => void;
  startTrial: (opts?: { includeUpstream?: boolean; targetStepId?: string; ignoreTargetMocks?: boolean }) => Promise<void>;
  cancelTrial: () => void;
  abandonRecovery: () => void;
  relayToNextStep: (nextStepId: string) => void;
  setUpstreamMock: (targetId: string, upstreamId: string, value: string) => void;
  clearUpstreamMock: (targetId: string, upstreamId: string) => void;
  fillSampleUpstreamMock: (targetId: string, upstreamId: string) => void;
}

/**
 * 编辑器原位试运行状态机：
 * 1. 未触发前保持零请求、零占位；
 * 2. 首次触发进入参数确认条（confirm），确认后在本次编辑生命周期内记住入参；
 * 3. 发起试运行前先确保草稿已落库（isNew / isDirty），失败时保留编辑草稿；
 * 4. 仅在有进行中 activeRunId 时通过 agentsQuery.run(..., live: true) 轮询单次运行结果。
 */
export function useEditorTrial({
  flow,
  isNew,
  isDirty,
  saveStatus,
  saveDraftNow,
  onCreatedSaved,
  openStepId,
  setOpenStepId,
}: Options): EditorTrialController {
  const scopeCtx = useAgentsScope();
  const { t } = useI18n();
  const handoffRef = useRef<ReturnType<typeof consumeNewFlowTrialHandoff>>(undefined);
  if (handoffRef.current === undefined) {
    handoffRef.current = isNew ? null : consumeNewFlowTrialHandoff(flow.id);
  }
  const initialHandoff = handoffRef.current;

  const fields = useMemo(() => flowInputs(flow), [flow]);
  const [phase, setPhase] = useState<InlineTrialPhase>(() => (initialHandoff ? "active" : "closed"));
  const [scopeMode, setScopeMode] = useState<InlineTrialScopeMode>(() => initialHandoff?.scopeMode ?? "full");
  const [explicitTargetId, setExplicitTargetId] = useState<string>(() => initialHandoff?.targetStepId ?? "");
  const [inputsConfirmedOnce, setInputsConfirmedOnce] = useState(() => initialHandoff?.inputsConfirmedOnce ?? false);
  const [inputsExpanded, setInputsExpanded] = useState(false);
  const [revealInputs, setRevealInputs] = useState(false);
  const [draft, setDraft] = useState<RunInputDraft>(() =>
    initialHandoff?.draft ?? { mode: "table", rows: inputRows(fields), raw: "{}" },
  );
  const [activeRunId, setActiveRunId] = useState(() => initialHandoff?.activeRunId ?? "");
  const [savingBeforeTrial, setSavingBeforeTrial] = useState(false);
  const [saveError, setSaveError] = useState<unknown>(null);
  const [attempt, setAttempt] = useState<StartAttempt | null>(null);
  const [stepTrialCache, setStepTrialCache] = useState<Record<string, StepTrialCacheEntry>>(
    () => initialHandoff?.stepTrialCache ?? {},
  );
  const [upstreamMocks, setUpstreamMocks] = useState<Record<string, Record<string, string>>>(
    () => initialHandoff?.upstreamMocks ?? {},
  );
  const [lastValidatedTasks, setLastValidatedTasks] = useState<Record<string, string>>(
    () => initialHandoff?.lastValidatedTasks ?? {},
  );

  // Flow steps 变动（增减 {{参数}}）时保留已填入参并补齐新参数行。
  useEffect(() => {
    setDraft((current) => {
      if (current.mode !== "table") return current;
      const nextRows: Record<string, string> = {};
      let same = Object.keys(current.rows).length === fields.length;
      for (const field of fields) {
        if (Object.hasOwn(current.rows, field.name)) {
          nextRows[field.name] = current.rows[field.name];
        } else {
          nextRows[field.name] = "";
          same = false;
        }
      }
      return same ? current : { ...current, rows: nextRows };
    });
  }, [fields]);

  const targetStepId =
    flow.mode === "multi"
      ? (openStepId ?? (flow.steps.some((s) => s.id === explicitTargetId) ? explicitTargetId : flow.steps[0]?.id ?? ""))
      : flow.steps[0]?.id ?? "";

  const targetStep = flow.steps.find((s) => s.id === targetStepId) ?? flow.steps[0];
  const validation = useMemo(() => validateDraft(fields, draft), [fields, draft]);
  const request = useRequestRun(true);
  const cancel = useCancelRun("inline");
  const inflight = useRef(false);

  const runQuery = useQuery({
    ...agentsQuery.run({ ...scopeCtx, live: true }, activeRunId),
    enabled: Boolean(activeRunId),
  });

  // 多步试运行返回成功节点结果后自动写入 stepTrialCache，供下游单步调试和画布状态灯使用。
  const runData = runQuery.data;
  useEffect(() => {
    if (!runData || !isRunFinished(runData.status) || runData.status !== "succeeded") return;
    if (!runData.steps.length) return;
    setStepTrialCache((prev) => {
      let changed = false;
      const next = { ...prev };
      for (const stepSummary of runData.steps) {
        if (stepSummary.status !== "succeeded") continue;
        if (prev[stepSummary.id]?.runId === runData.id) continue;
        const matchedDef = runData.flowSteps?.find((s) => s.id === stepSummary.id) ?? flow.steps.find((s) => s.id === stepSummary.id);
        const output = matchedDef?.managedAgentRef && matchedDef.outputs?.length && stepSummary.output
          ? JSON.stringify(stepSummary.output, null, 2)
          : extractStepResultText(stepSummary);
        if (!output) continue;
        next[stepSummary.id] = {
          output,
          taskSnapshot: matchedDef?.task ?? "",
          bindingSnapshot: matchedDef ? bindingSnapshot(matchedDef) : undefined,
          runId: runData.id,
        };
        changed = true;
      }
      return changed ? next : prev;
    });
  }, [runData, flow.steps]);

  const active = Boolean(activeRunId && (!runData || !isRunFinished(runData.status)));
  const uncertain = request.isError && attempt !== null;
  const running = savingBeforeTrial || request.isPending || active;

  const upstreamState = useMemo(() => {
    if (flow.mode !== "multi" || scopeMode !== "step" || !targetStep) {
      return { status: "root" as const, items: [], primary: null };
    }
    return resolveUpstreamBindings(flow.steps, targetStep, stepTrialCache, upstreamMocks);
  }, [flow.mode, flow.steps, scopeMode, stepTrialCache, targetStep, upstreamMocks]);

  const promptChanged = useMemo(() => {
    if (!activeRunId && Object.keys(lastValidatedTasks).length === 0) return false;
    if (flow.mode === "single" || scopeMode === "full") {
      return flow.steps.some((step) => {
        const snap = lastValidatedTasks[step.id];
        return snap !== undefined && snap !== step.task;
      });
    }
    if (!targetStep) return false;
    const snap = lastValidatedTasks[targetStep.id];
    return snap !== undefined && snap !== targetStep.task;
  }, [activeRunId, flow.mode, flow.steps, lastValidatedTasks, scopeMode, targetStep]);

  const startTrial = useCallback(
    async (opts?: { includeUpstream?: boolean; targetStepId?: string; ignoreTargetMocks?: boolean }) => {
      if (inflight.current || running) return;
      if (!uncertain && fields.length > 0 && !validInputs(validation)) {
        setRevealInputs(true);
        setInputsExpanded(true);
        setPhase("active");
        return;
      }
      setInputsConfirmedOnce(true);
      setInputsExpanded(false);
      setPhase("active");
      setSaveError(null);

      const effectiveTargetId = opts?.targetStepId ?? targetStepId;
      const stepObj = flow.steps.find((s) => s.id === effectiveTargetId) ?? flow.steps[0];
      const nextMode: InlineTrialScopeMode = opts?.targetStepId ? "step" : scopeMode;

      let trialScope: TrialScope | undefined;
      if (flow.mode === "multi" && nextMode === "step" && stepObj) {
        const effectiveMocks = opts?.ignoreTargetMocks
          ? { ...upstreamMocks, [stepObj.id]: {} }
          : upstreamMocks;
        const resolved = resolveUpstreamBindings(flow.steps, stepObj, stepTrialCache, effectiveMocks);
        const includeUpstream = Boolean(opts?.includeUpstream) || resolved.status === "missing";
        if (includeUpstream) {
          trialScope = { targetNodeId: stepObj.id, includeUpstream: true };
        } else {
          try {
            const versioned = flow.authoringVersion === 2;
            trialScope = {
              targetNodeId: stepObj.id,
              includeUpstream: false,
              upstreamOutputs: buildUpstreamOutputsPayload(resolved, versioned),
              ...(versioned ? { upstreamValues: buildTypedUpstreamValues(resolved) } : {}),
            };
          } catch {
            setSaveError(new LocalizedError("automation.trial.upstreamObjectRequired"));
            return;
          }
        }
      }

      inflight.current = true;
      let targetFlowId = flow.id;
      const shouldFlush = isNew || isDirty || saveStatus === "failed";
      let newlyCreatedFlow: FlowDefinition | null = null;
      if (shouldFlush) {
        setSavingBeforeTrial(true);
        try {
          const saved = await saveDraftNow(flow);
          targetFlowId = saved.id;
          if (isNew) newlyCreatedFlow = saved;
        } catch (err) {
          setSaveError(err);
          setSavingBeforeTrial(false);
          inflight.current = false;
          return;
        }
        setSavingBeforeTrial(false);
      }

      const taskSnapshots: Record<string, string> = { ...lastValidatedTasks };
      if (flow.mode === "single" || nextMode === "full") {
        for (const s of flow.steps) taskSnapshots[s.id] = s.task;
      } else if (stepObj) {
        taskSnapshots[stepObj.id] = stepObj.task;
      }
      setLastValidatedTasks(taskSnapshots);

      const nextAttempt: StartAttempt = attempt ?? {
        flowId: targetFlowId,
        inputs: structuredClone(validation.values),
        idempotencyKey: createRequestId(),
        scope: trialScope,
      };
      setAttempt(nextAttempt);
      cancel.reset();

      request.mutate(nextAttempt, {
        onSuccess: ({ runId }) => {
          setAttempt(null);
          setActiveRunId(runId);
          if (newlyCreatedFlow) {
            stashNewFlowTrialHandoff({
              flowId: newlyCreatedFlow.id,
              activeRunId: runId,
              scopeMode: nextMode,
              targetStepId: effectiveTargetId,
              inputsConfirmedOnce: true,
              draft,
              stepTrialCache,
              upstreamMocks,
              lastValidatedTasks: taskSnapshots,
            });
            onCreatedSaved(newlyCreatedFlow);
          }
        },
        onError: (error) => {
          if (rejectedRunRequest(error)) setAttempt(null);
        },
        onSettled: () => {
          inflight.current = false;
        },
      });
    },
    [
      attempt,
      cancel,
      draft,
      fields.length,
      flow,
      isDirty,
      isNew,
      lastValidatedTasks,
      onCreatedSaved,
      request,
      running,
      saveDraftNow,
      saveStatus,
      scopeMode,
      stepTrialCache,
      targetStepId,
      uncertain,
      upstreamMocks,
      validation,
    ],
  );

  const openFullTrial = useCallback(() => {
    if (running) return;
    setScopeMode("full");
    if (!inputsConfirmedOnce) {
      setInputsExpanded(true);
      setPhase("setup");
      return;
    }
    void startTrial();
  }, [inputsConfirmedOnce, running, startTrial]);

  const openStepTrial = useCallback(
    (stepId: string) => {
      if (running) return;
      setScopeMode("step");
      setExplicitTargetId(stepId);
      if (!inputsConfirmedOnce) {
        setInputsExpanded(true);
        setPhase("setup");
        return;
      }
      const stepObj = flow.steps.find((s) => s.id === stepId);
      if (stepObj) {
        const up = resolveUpstreamBindings(flow.steps, stepObj, stepTrialCache, upstreamMocks);
        if (up.status === "missing") {
          setInputsExpanded(false);
          setPhase("active");
          return;
        }
      }
      void startTrial({ targetStepId: stepId });
    },
    [flow.steps, inputsConfirmedOnce, running, startTrial, stepTrialCache, upstreamMocks],
  );

  const closeWorkbench = useCallback(() => {
    if (running) return;
    setPhase("closed");
    setInputsExpanded(false);
  }, [running]);

  const reopenWorkbench = useCallback(() => {
    setPhase("active");
  }, []);

  const toggleInputsExpanded = useCallback(() => {
    setInputsExpanded((prev) => !prev);
  }, []);

  const cancelTrial = useCallback(() => {
    if (activeRunId && active) cancel.mutate(activeRunId);
  }, [active, activeRunId, cancel]);

  const abandonRecovery = useCallback(() => {
    if (inflight.current) return;
    setAttempt(null);
    setSaveError(null);
    request.reset();
  }, [request]);

  const relayToNextStep = useCallback(
    (nextStepId: string) => {
      if (running) return;
      setUpstreamMocks((prev) => {
        if (!prev[nextStepId]) return prev;
        const copy = { ...prev };
        delete copy[nextStepId];
        return copy;
      });
      setOpenStepId(nextStepId);
      setScopeMode("step");
      setExplicitTargetId(nextStepId);
      setInputsConfirmedOnce(true);
      setPhase("active");
      void startTrial({ targetStepId: nextStepId, ignoreTargetMocks: true });
    },
    [running, setOpenStepId, startTrial],
  );

  const setUpstreamMock = useCallback((targetId: string, upstreamId: string, value: string) => {
    setUpstreamMocks((prev) => ({
      ...prev,
      [targetId]: { ...(prev[targetId] ?? {}), [upstreamId]: value },
    }));
  }, []);

  const clearUpstreamMock = useCallback((targetId: string, upstreamId: string) => {
    setUpstreamMocks((prev) => {
      const current = prev[targetId];
      if (!current || !(upstreamId in current)) return prev;
      const nextStepMocks = { ...current };
      delete nextStepMocks[upstreamId];
      return { ...prev, [targetId]: nextStepMocks };
    });
  }, []);

  const fillSampleUpstreamMock = useCallback(
    (targetId: string, upstreamId: string) => {
      const upstream = flow.steps.find((s) => s.id === upstreamId);
      if (!upstream) return;
      setUpstreamMock(
        targetId,
        upstreamId,
        sampleUpstreamMock(upstream, t("automation.trial.sampleUpstreamSummary", { name: upstream.name })),
      );
    },
    [flow.steps, setUpstreamMock, t],
  );

  return {
    phase,
    scopeMode,
    targetStepId,
    inputsConfirmedOnce,
    inputsExpanded,
    revealInputs,
    draft,
    fields,
    validation,
    activeRunId,
    runQuery,
    running,
    savingBeforeTrial,
    requestPending: request.isPending,
    requestError: saveError ?? request.error,
    cancelPending: cancel.isPending,
    cancelError: cancel.error,
    uncertain,
    stepTrialCache,
    upstreamMocks,
    upstreamState,
    promptChanged,
    openFullTrial,
    openStepTrial,
    closeWorkbench,
    reopenWorkbench,
    toggleInputsExpanded,
    setDraft,
    startTrial,
    cancelTrial,
    abandonRecovery,
    relayToNextStep,
    setUpstreamMock,
    clearUpstreamMock,
    fillSampleUpstreamMock,
  };
}
