import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { AlertCircle, FlaskConical, Play, RotateCcw, TriangleAlert } from "lucide-react";
import { useMutation } from "@tanstack/react-query";
import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import type { AutopilotPublishedAgentSummary } from "../../../api/generated/models";
import { TrialReopenBadge } from "../../../components/fusion-agents/inline-trial-workbench";
import { SampleDataNotice, useAgentsHref } from "../../../components/fusion-agents/primitives";
import { PublishedManagedAgentPicker } from "../../../components/fusion-agents/publication/published-managed-agent-picker";
import { useEditorTrial, type EditorTrialController } from "../../../components/fusion-agents/use-editor-trial";
import { PageHeader } from "../../../components/product/page";
import { TraceIdButton } from "../../../components/trace-id-button";
import { Alert, AlertAction, AlertTitle } from "../../../components/ui/alert";
import { Badge } from "../../../components/ui/badge";
import { Button } from "../../../components/ui/button";
import { Input } from "../../../components/ui/input";
import { useI18n } from "../../../components/use-i18n";
import { useDeliveryTargets } from "../../../lib/fusion-agents/api-context";
import type { Capability, FlowDefinition, FlowIssue, FlowStep, RunEnvironment } from "../../../lib/fusion-agents/contract";
import { bindSteps, deliverTargetIssue, flowIssues, newStep, renameStep, stepEnvironmentId } from "../../../lib/fusion-agents/flow-rules";
import { allowedCommands, canRun, COMMAND_LABEL, statusLabel } from "../../../lib/fusion-agents/flow-state";
import { refusalIssues } from "../../../lib/fusion-agents/http-api";
import { useFlowCommand, useSaveDefinition } from "../../../lib/fusion-agents/mutations";
import type { Translator } from "../../../lib/i18n";
import { traceIdOf } from "../../../lib/query-feedback";
import { FlowActions } from "../flow-actions";
import { SaveIndicator, type SaveControl } from "../flow-draft";
import { FlowMemorySection } from "../flow-memory-section";
import { FlowNotifications } from "../flow-notifications";
import { LimitsSection, PlaceSection, TaskSection, WhenSection } from "../flow-sections";
import { FlowStateSection } from "../flow-state-section";
import { StepSheet } from "../step-sheet";
import { FlowConversionControls } from "./flow-conversion-controls";
import { ConfirmDialogs } from "./flow-editor-dialogs";

/** 保存失败的问题列表；能力类拒绝标记在步骤上，结果去向的问题显示在它的行中，其他错误按代码翻译。 */
function saveIssues(error: unknown, t: Translator, formatError: (error: unknown) => string): FlowIssue[] {
  return refusalIssues(error, t) ?? [{ message: formatError(error) }];
}

export function FlowEditorWorkbench({
  flow,
  env,
  environments,
  catalog,
  isNew,
  isDirty,
  focusTitle,
  onTitleFocused,
  update,
  saveNow,
  saveDraftNow,
  discardLocalChanges,
  discardUnpublishedDraft,
  onCreatedSaved,
  allowNavigation,
  save,
  restoredNode,
  sample,
  onCreate,
}: {
  flow: FlowDefinition;
  env?: RunEnvironment;
  environments: RunEnvironment[];
  catalog: Capability[];
  isNew: boolean;
  isDirty: boolean;
  focusTitle: boolean;
  onTitleFocused: () => void;
  update: (p: Partial<FlowDefinition>) => void;
  saveNow: (f: FlowDefinition) => Promise<FlowDefinition>;
  saveDraftNow: (f: FlowDefinition) => Promise<FlowDefinition>;
  discardLocalChanges: () => void;
  discardUnpublishedDraft: () => Promise<FlowDefinition | null>;
  onCreatedSaved: (saved: FlowDefinition) => void;
  allowNavigation: (action: () => void) => void;
  save: SaveControl;
  restoredNode?: string;
  sample: boolean;
  onCreate: (id: string) => void;
}) {
  const { t, formatError } = useI18n();
  const location = useLocation();
  const titleInputRef = useRef<HTMLInputElement | null>(null);
  const attachTitleRef = useCallback((node: HTMLInputElement | null) => {
    titleInputRef.current = node;
    if (node && focusTitle) {
      onTitleFocused();
      requestAnimationFrame(() => node.focus());
    }
  }, [focusTitle, onTitleFocused]);

  const saveDraftMutation = useMutation({
    mutationFn: saveDraftNow,
    meta: { feedback: { success: "agents.feedback.draftSaved", error: "inline" } },
  });
  const publishMutation = useSaveDefinition(saveNow);
  const revertMutation = useMutation({
    mutationFn: discardUnpublishedDraft,
    meta: { feedback: { success: "agents.feedback.revertedToLive", error: "inline" } },
  });
  const deliveryTargets = useDeliveryTargets();
  const resumeFlow = useFlowCommand("resume");
  const href = useAgentsHref();
  const [issues, setIssues] = useState<FlowIssue[]>([]);
  const [saveError, setSaveError] = useState<unknown>(null);
  const [dialog, setDialog] = useState<"single" | "publish" | "leave" | "revert" | null>(null);
  const [validationBlocked, setValidationBlocked] = useState(false);
  const [openingRun, setOpeningRun] = useState(false);
  const navigate = useNavigate();
  const headerTrialButtonRef = useRef<HTMLButtonElement>(null);

  const openRunner = () => {
    const open = () => navigate(href(`flows/${flow.id}/run`));
    if (!isDirty && save.status !== "saving" && save.status !== "failed") return open();
    setOpeningRun(true);
    void saveDraftNow(flow).then(open).catch(() => undefined).finally(() => setOpeningRun(false));
  };

  const [creationParams, setCreationParams] = useSearchParams();
  const [openStep, setOpenStep] = useState<string | null>(() => restoredNode ?? null);
  useEffect(() => {
    if (!restoredNode) return;
    const frame = requestAnimationFrame(() => {
      Array.from(document.querySelectorAll<HTMLButtonElement>("button[data-managed-binding-node]"))
        .find((button) => button.dataset.managedBindingNode === restoredNode)?.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [restoredNode]);
  const legacy = flow.authoringVersion !== 2;
  const trial = useEditorTrial({
    flow,
    isNew,
    isDirty,
    saveStatus: save.status,
    saveDraftNow,
    onCreatedSaved,
    openStepId: openStep,
    setOpenStepId: setOpenStep,
  });

  const change = (patch: Partial<FlowDefinition>) => {
    setIssues([]);
    setSaveError(null);
    setValidationBlocked(false);
    update(patch.steps ? { ...patch, steps: bindSteps(patch.steps, (patch.authoringVersion ?? flow.authoringVersion) === 2) } : patch);
  };

  const clearCreationParams = () => {
    if (creationParams.get("create") === "1" || creationParams.get("method") === "form") {
      setCreationParams((previous) => {
        const next = new URLSearchParams(previous);
        next.delete("create");
        next.delete("method");
        return next;
      }, { replace: true });
    }
  };

  const saveDraft = async () => {
    setIssues([]);
    setSaveError(null);
    setValidationBlocked(false);
    try {
      const saved = await saveDraftMutation.mutateAsync(flow);
      if (isNew) onCreatedSaved(saved);
      return saved;
    } catch (error) {
      setIssues(saveIssues(error, t, formatError));
      setSaveError(error);
      return null;
    }
  };

  const requestPublish = () => {
    const found = flowIssues(flow, environments, catalog, t);
    if (flow.deliverTo && deliveryTargets.isSuccess && !deliveryTargets.data.some(target => target.value === flow.deliverTo)) found.push(deliverTargetIssue("deliver_target_invalid", t)!);
    setIssues(found);
    setSaveError(null);
    setValidationBlocked(found.length > 0);
    if (found.length) return;
    setDialog("publish");
  };

  const confirmPublish = () => {
    setDialog(null);
    setValidationBlocked(false);
    publishMutation.mutate(flow, {
      onSuccess: (saved) => {
        if (isNew) onCreatedSaved(saved);
        else clearCreationParams();
      },
      onError: (error) => {
        setIssues(saveIssues(error, t, formatError));
        setSaveError(error);
      },
    });
  };

  const confirmRevert = () => {
    setDialog(null);
    revertMutation.mutate(undefined, {
      onError: (error) => {
        setIssues(saveIssues(error, t, formatError));
        setSaveError(error);
      },
    });
  };

  const switchMode = (mode: string) => {
    if (mode === flow.mode) return;
    if (mode === "single" && flow.steps.length > 1) return setDialog("single");
    change({ mode: mode as FlowDefinition["mode"] });
  };

  const [pickTarget, setPickTarget] = useState<string | null>(null);
  const selectAgent = (agent: AutopilotPublishedAgentSummary) => {
    change({
      steps: flow.steps.map((step) => step.id === pickTarget ? {
        ...step,
        managedAgentRef: { agentId: agent.agentId, version: agent.version },
        agentName: agent.name,
      } : step),
    });
    setPickTarget(null);
  };
  const addStep = () => {
    const id = `s${Date.now().toString(36)}`;
    const last = flow.steps[flow.steps.length - 1];
    change({ steps: [...flow.steps, newStep(id, t("agents.flows.newStepName", { count: flow.steps.length + 1 }), { dependsOn: last ? [last.id] : [], environmentId: last?.environmentId ?? null })] });
    setOpenStep(id);
  };
  const step = flow.steps.find((s) => s.id === openStep) ?? null;

  const summaryIssues = validationBlocked ? issues : issues.filter((i) => !i.field);
  const deliverIssue = issues.find((i) => i.field === "deliverTo")?.message;
  const patchStep = (patch: Partial<FlowStep>) => {
    const renamed = patch.name !== undefined && openStep ? renameStep(flow.steps, openStep, patch.name) : flow.steps;
    change({ steps: renamed.map((s) => (s.id === openStep ? { ...s, ...patch } : s)) });
  };
  const updateStepTask = (stepId: string, nextTask: string) => {
    change({ steps: flow.steps.map((s) => (s.id === stepId ? { ...s, task: nextTask } : s)) });
  };
  const removeStep = () => { change({ steps: flow.steps.filter((s) => s.id !== openStep).map((s) => ({ ...s, dependsOn: s.dependsOn.filter((d) => d !== openStep) })) }); setOpenStep(null); };

  const busy = openingRun || save.status === "conflict" || save.status === "saving" || saveDraftMutation.isPending || publishMutation.isPending || revertMutation.isPending || resumeFlow.isPending;
  const handleBackClick = (event: React.MouseEvent<HTMLAnchorElement>) => {
    if (!isDirty) return;
    event.preventDefault();
    setDialog("leave");
  };

  const meta = isNew ? (
    <>
      <Badge tone="info">{t("agents.flows.unsavedNewBadge")}</Badge>
      <span>{t("agents.flows.unsavedNewHint")}</span>
      <SaveIndicator save={save} />
      <SampleDataNotice />
    </>
  ) : flow.publishedRevision === null ? (
    <>
      <Badge tone="warning">{t("agents.flows.draftStateBadge")}</Badge>
      <span>{t("agents.flows.draftStateHint")}</span>
      {isDirty && <Badge tone="warning">{t("agents.flows.unsavedChangesBadge")}</Badge>}
      <SaveIndicator save={save} />
      <SampleDataNotice />
    </>
  ) : (
    <>
      <span>{statusLabel(flow, t)}</span>
      <span>{t("agents.flows.publishedVersion", { revision: flow.publishedRevision })}</span>
      {isDirty && <Badge tone="warning">{t("agents.flows.unsavedChangesBadge")}</Badge>}
      <SaveIndicator save={save} />
      <SampleDataNotice />
    </>
  );

  return (
    <>
      <PageHeader
        layout="description-below"
        back={{ label: t("agents.flows.productName"), to: href("flows"), onClick: handleBackClick }}
        meta={meta}
        title={
          <Input
            ref={attachTitleRef}
            id="flow-name"
            aria-label={t("agents.flows.name")}
            value={flow.name}
            placeholder={t("agents.flows.namePlaceholder")}
            onChange={(e) => change({ name: e.target.value })}
            className="min-w-52 max-w-96 flex-1 text-base font-semibold text-foreground placeholder:text-sm placeholder:font-normal placeholder:text-muted-foreground"
          />
        }
        actions={
          <HeaderActions
            flow={flow}
            isNew={isNew}
            busy={busy}
            trial={trial}
            trialButtonRef={headerTrialButtonRef}
            onSaveDraft={() => void saveDraft()}
            readOnly={legacy && !sample}
            onRequestPublish={requestPublish}
            onResume={() => resumeFlow.mutate({ id: flow.id, current: flow })}
            onRun={openRunner}
            onTrial={trial.openFullTrial}
          />
        }
      />
      {!isNew && <FlowConversionControls flow={flow} busy={busy} dirty={isDirty} onConvert={saveDraftNow} onRestored={save.reload} />}
      {summaryIssues.length > 0 && (
        <div role="alert" className="mb-6 flex gap-3 rounded-lg border border-destructive bg-destructive-soft p-4 text-sm text-foreground">
          <AlertCircle className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
          <div className="grid gap-1.5">
            {validationBlocked && <p className="font-medium">{t("agents.flows.validationSummaryTitle")}</p>}
            <ul className="grid gap-1">
              {summaryIssues.map((i) => <li key={i.message}>{i.message}</li>)}
              {traceIdOf(saveError) && <li><TraceIdButton error={saveError} inline className="ml-0" /></li>}
            </ul>
          </div>
        </div>
      )}
      {flow.publishedRevision !== null && flow.changed && (
        <Alert variant="warning" className="mb-6">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>{t("agents.flows.pendingDraftBanner", { revision: flow.publishedRevision })}</AlertTitle>
          <AlertAction>
            <Button size="sm" variant="outline" disabled={busy} onClick={() => setDialog("revert")}>
              <RotateCcw className="size-3.5" aria-hidden="true" />
              {t("agents.flows.revertToLive")}
            </Button>
          </AlertAction>
        </Alert>
      )}
      <fieldset
        disabled={busy}
        className="grid min-w-0 gap-10"
        data-slot="flow-editor-column"
        onKeyDown={(event) => {
          if (!event.nativeEvent.isComposing && event.key === "Enter" && (event.metaKey || event.ctrlKey) && trial.phase !== "closed" && !trial.running) {
            event.preventDefault();
            void trial.startTrial();
          }
        }}
      >
        <TaskSection
          flow={flow}
          env={env}
          environments={environments}
          catalog={catalog}
          update={change}
          onMode={switchMode}
          selectedId={openStep}
          onSelect={setOpenStep}
          onAddStep={addStep}
          onAgentChange={legacy ? undefined : () => setPickTarget(flow.steps[0].id)}
          trial={trial}
          headerTrialButtonRef={headerTrialButtonRef}
          onUpdateStepTask={updateStepTask}
        />
        <PlaceSection flow={flow} env={env} environments={environments} catalog={catalog} update={change} />
        <WhenSection flow={flow} update={change} />
        <FlowNotifications flow={flow} update={change} deliverIssue={deliverIssue} collapsible />
        <LimitsSection flow={flow} update={change} collapsible focusPolicy={location.hash === "#flow-policy"} />
        <FlowStateSection flow={flow} />
        <FlowMemorySection key={flow.id} flow={flow} />
      </fieldset>
      <ConfirmDialogs
        flow={flow}
        isNew={isNew}
        busy={busy}
        open={dialog}
        onClose={() => setDialog(null)}
        onSingle={() => {
          change({ mode: "single", environmentId: stepEnvironmentId(flow, flow.steps[0]), steps: [{ ...flow.steps[0], dependsOn: [], environmentId: null }] });
          setOpenStep(null);
          setDialog(null);
        }}
        onConfirmPublish={confirmPublish}
        onSaveDraftOnly={() => {
          setDialog(null);
          void saveDraft();
        }}
        onDiscardAndLeave={() => {
          setDialog(null);
          discardLocalChanges();
          allowNavigation(() => navigate(href("flows")));
        }}
        onSaveDraftAndLeave={async () => {
          const saved = await saveDraft();
          if (saved) {
            setDialog(null);
            allowNavigation(() => navigate(href("flows")));
          }
        }}
        onConfirmRevert={confirmRevert}
      />
      <StepSheet
        busy={busy}
        step={flow.mode === "multi" ? step : null}
        flow={flow}
        environments={environments}
        catalog={catalog}
        canRemove={flow.steps.length > 1}
        onChange={patchStep}
        onRemove={removeStep}
        onClose={() => setOpenStep(null)}
        onAgentChange={legacy ? undefined : () => setPickTarget(step!.id)}
        trial={trial}
        onUpdateStepTask={updateStepTask}
      />
      {pickTarget && <PublishedManagedAgentPicker workspaceId={flow.workspaceId} nested={!!openStep}
        current={flow.steps.find((item) => item.id === pickTarget)?.managedAgentRef}
        onClose={() => setPickTarget(null)} onSelect={selectAgent} onCreate={() => onCreate(pickTarget)} />}
    </>
  );
}

function HeaderActions({
  flow,
  isNew,
  busy,
  trial,
  trialButtonRef,
  onSaveDraft,
  readOnly,
  onRequestPublish,
  onResume,
  onRun,
  onTrial,
}: {
  flow: FlowDefinition;
  isNew: boolean;
  busy: boolean;
  trial: EditorTrialController;
  trialButtonRef: RefObject<HTMLButtonElement | null>;
  onSaveDraft: () => void;
  readOnly: boolean;
  onRequestPublish: () => void;
  onResume: () => void;
  onRun: () => void;
  onTrial: () => void;
}) {
  const { t } = useI18n();
  const commands = allowedCommands(flow);
  const published = flow.publishedRevision !== null;
  const trialPressed = trial.phase !== "closed" && (flow.mode === "single" || trial.scopeMode === "full");
  return (
    <fieldset disabled={busy} className="flex min-w-0 items-center gap-2">
      {(flow.mode === "single" || trial.scopeMode === "full") && <TrialReopenBadge controller={trial} />}
      {!isNew && <FlowActions flow={flow} current={flow} inEditor />}
      {canRun(flow) && <Button variant="outline" onClick={onRun}><Play className="size-3.5" aria-hidden="true" />{t("agents.action.run")}</Button>}
      <Button
        ref={trialButtonRef}
        type="button"
        variant="outline"
        aria-pressed={trialPressed}
        onClick={onTrial}
      >
        <FlaskConical className="size-3.5" aria-hidden="true" />
        {t(flow.mode === "multi" ? "automation.trial.runFullFlow" : "agents.action.testRun")}
      </Button>
      {commands.includes("resume") && <Button variant="outline" disabled={busy} onClick={onResume}>{t(COMMAND_LABEL.resume)}</Button>}
      <Button variant="outline" disabled={busy || readOnly} onClick={onSaveDraft}>{t("agents.flows.saveDraft")}</Button>
      <Button disabled={busy || readOnly} onClick={onRequestPublish}>{t(published ? "agents.flows.saveAndApply" : "agents.flows.saveAndEnable")}</Button>
    </fieldset>
  );
}
