import { useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { listWorkNodeDefinitions } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { createRequestId } from "../lib/request-id";
import { LocalizedError } from "../lib/i18n-errors";
import { useAuthoringDraft } from "../lib/use-authoring-draft";
import { loadTaskCreationInventory, parseTaskCreationSuggestion, validateTaskCreationSource, validateTaskEmployeeSuggestion, type TaskCreationKind, type TaskCreationReceipt, type TaskCreationSuggestion } from "../lib/task-creation-assistant";
import { useOnboardingScope } from "../pages/use-onboarding-scope";
import type { AssistantCreationStageOneConfig } from "../pages/workspace-chat-page";
import { useRegisterTaskCreationBinding } from "./task-creation-context";
import { TaskEmployeeDependency, TaskSkillDependency } from "./task-creation-dependencies";
import { PageSection } from "./product/page";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

type CreationState = { id: string; receipts: TaskCreationReceipt[]; handled: string[]; pending?: { id: string; suggestion: TaskCreationSuggestion; locked?: boolean }; conversationId?: string; request?: { id: string; text: string } };
type Props = { workspaceId: string; kind: TaskCreationKind; draftKey?: string; source: string; revisionFingerprint?: string; configurationInventory?: unknown; scope: "workspace_private" | "public"; disabled?: boolean; stageOneElement?: HTMLElement | null; stageOneConfig?: AssistantCreationStageOneConfig; onApplied?: () => void; onSource: (source: string) => void | Promise<void>; children: ReactNode };

export function TaskCreationAssistant(props: Props) {
  const { workspaceId, kind, source, scope, disabled, children, onSource, stageOneElement, stageOneConfig, onApplied } = props;
  const { t, formatError } = useI18n();
  const [state, setState] = useAuthoringDraft<CreationState>(workspaceId, `task-creation:${kind}${props.draftKey ? `:${props.draftKey}` : ""}`, () => ({ id: createRequestId(), receipts: [], handled: [] }));
  const [error, setError] = useState<unknown>();
  const [submitting, setSubmitting] = useState(false);
  const [finishing, setFinishing] = useState(false);
  const [applied, setApplied] = useState(false);
  const [applying, setApplying] = useState(false);
  const receiving = useRef(false);
  const client = useQueryClient();
  const identity = useCurrentIdentity();
  const inventory = useQuery({ queryKey: ["task-creation-inventory", identity.data?.userId, workspaceId, kind === "automation" ? "automation" : "templates"], queryFn: ({ signal }) => kind === "automation" ? Promise.resolve({ employees: [], capabilities: [], worknodes: [] }) : loadTaskCreationInventory(workspaceId, identity.data!.userId, signal, () => client.fetchQuery({ queryKey: ["worknode-definitions", workspaceId], queryFn: () => listWorkNodeDefinitions(workspaceId), staleTime: 60_000 })), enabled: !!identity.data?.userId, retry: false });
  const inventoryState = identity.isError || inventory.isError ? "unavailable" : inventory.isSuccess ? "ready" : "loading";
  const catalog = inventory.data;
  const snapshotInventory = { status: inventoryState, employees: catalog?.employees.map(({ id, name, responsibility, status, revision, configuration }) => ({ id, name, responsibility, status, revision, configuration })), capabilities: catalog?.capabilities, worknodes: catalog?.worknodes.map(item => ({ workspaceId: item.workspaceId, name: item.name, draft: item.draft?.spec, releases: item.releases })) };
  const fingerprint = JSON.stringify([source, props.revisionFingerprint, props.configurationInventory, scope, state.pending, state.receipts, snapshotInventory, disabled, submitting, finishing, applying]);
  const version = useRef({ fingerprint, value: 0 });
  if (version.current.fingerprint !== fingerprint) version.current = { fingerprint, value: version.current.value + 1 };
  const busy = !!disabled || submitting || finishing || applying;
  const bind = useOnboardingScope(`${workspaceId}:${state.id}`);

  async function receive(text: string, revision: number, turnId: string) {
    if (state.handled.includes(turnId) || busy || receiving.current) return;
    const guard = bind();
    setState(current => ({ ...current, handled: [...current.handled, turnId] }));
    try {
      if (revision !== version.current.value) throw new LocalizedError("taskCreation.stale");
      if (inventoryState !== "ready" || !catalog) throw new LocalizedError("taskCreation.inventoryFailed");
      const suggestion = parseTaskCreationSuggestion(text, kind);
      if (state.pending && (state.pending.locked || state.pending.suggestion.stage !== suggestion.stage)) throw new LocalizedError("taskCreation.awaiting");
      if (suggestion.stage === "employee") {
        validateTaskEmployeeSuggestion(suggestion.employee, catalog);
        if (state.pending?.suggestion.stage === "employee") suggestion.employee.defaultModel = state.pending.suggestion.employee.defaultModel;
      }
      else if (suggestion.stage === kind) validateTaskCreationSource(kind, suggestion.source, catalog, workspaceId);
      setError(undefined);
      if (suggestion.stage === "skill" || suggestion.stage === "employee") setState(current => ({ ...current, pending: { id: createRequestId(), suggestion } }));
      else { receiving.current = true; setApplying(true); await onSource(suggestion.source); guard(); setApplied(true); onApplied?.(); }
    } catch (reason) { try { guard(); setError(reason); } catch { /* 已离开的草稿不再接收候选。 */ } }
    finally { receiving.current = false; try { guard(); setApplying(false); } catch { /* 草稿生命周期已结束。 */ } }
  }
  async function completed(receipt: TaskCreationReceipt) {
    const guard = bind();
    setFinishing(true); setError(undefined);
    try {
      const result = await inventory.refetch({ throwOnError: true }); guard();
      if (!result.data) throw new LocalizedError("taskCreation.inventoryFailed");
      if (receipt.kind === "employee" && !result.data.employees.some(item => item.id === receipt.id && item.status === "ready")) throw new LocalizedError("taskCreation.employeeNotReady");
      if (receipt.kind === "skill" && !result.data.capabilities.some(item => item.assetId === receipt.reference.assetId && item.version === receipt.reference.version && item.digest === receipt.reference.digest)) throw new LocalizedError("taskCreation.skillNotReady");
      setState(current => ({ ...current, pending: undefined, receipts: [...current.receipts, receipt], request: { id: createRequestId(), text: t("taskCreation.continue") } }));
    } catch (reason) { guard(); throw reason; }
    finally { try { guard(); setFinishing(false); } catch { /* 已离开本草稿。 */ } }
  }
  useRegisterTaskCreationBinding({ id: state.id, workspaceId, kind, read: () => ({ revision: version.current.value, scope, source, status: state.pending ? `awaiting_${state.pending.suggestion.stage}` : busy ? "saving" : "editing", pending: state.pending, inventory: snapshotInventory, configurationInventory: props.configurationInventory, receipts: state.receipts, conversationId: state.conversationId, request: state.request }), receive,
    consume: id => setState(current => current.request?.id === id ? { ...current, request: undefined } : current),
    conversation: id => setState(current => current.conversationId === id ? current : { ...current, conversationId: id }),
    finish: () => setState({ id: createRequestId(), receipts: [], handled: [] }),
    stageOne: () => (stageOneConfig && !state.pending ? { element: stageOneElement ?? null, config: stageOneConfig } : undefined),
  });
  const cancel = () => { if (!busy) { setState(current => ({ ...current, pending: undefined })); setError(undefined); } };
  const dependencyBusy = (value: boolean) => { setSubmitting(value); if (value) setState(current => current.pending ? { ...current, pending: { ...current.pending, locked: true } } : current); };
  const editDependency = (suggestion: TaskCreationSuggestion) => setState(current => current.pending && JSON.stringify(current.pending.suggestion) !== JSON.stringify(suggestion) ? { ...current, pending: { ...current.pending, suggestion } } : current);
  const suggestion = state.pending?.suggestion;
  return <>
    {inventoryState !== "ready" && <div role={inventoryState === "unavailable" ? "alert" : "status"} className="mb-3 flex shrink-0 items-center gap-3 text-xs text-muted-foreground">{t(inventoryState === "unavailable" ? "taskCreation.inventoryFailed" : "taskCreation.inventoryLoading")}{inventoryState === "unavailable" && <Button type="button" size="sm" variant="outline" onClick={() => { void identity.refetch(); void inventory.refetch(); }}>{t("common.retry")}</Button>}</div>}
    {Boolean(error) && <p role="alert" className="mb-3 shrink-0 text-xs text-destructive">{formatError(error)}</p>}
    {suggestion && state.pending ? <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-auto" data-slot="task-creation-dependency">
      <PageSection title={t(suggestion.stage === "skill" ? "taskCreation.skillTitle" : "taskCreation.employeeTitle")} actions={suggestion.stage === "skill" ? <Button type="button" variant="outline" disabled={busy} onClick={cancel}>{t("common.cancel")}</Button> : undefined}>{null}</PageSection>
      {suggestion.stage === "skill" ? <TaskSkillDependency key={state.pending.id} workspaceId={workspaceId} id={state.pending.id} source={suggestion.source} onBusyChange={dependencyBusy} onDraftChange={source => editDependency({ stage: "skill", source })} onCompleted={reference => completed({ kind: "skill", reference })} />
        : suggestion.stage === "employee" ? <TaskEmployeeDependency key={state.pending.id} workspaceId={workspaceId} id={state.pending.id} suggestion={suggestion.employee} onBusyChange={dependencyBusy} onDraftChange={employee => editDependency({ stage: "employee", employee })} onCancel={cancel} onCompleted={employee => completed({ kind: "employee", id: employee.id, name: employee.name, revision: employee.revision })} /> : null}
    </div> : <>{applied && <p role="status" className="mb-3 shrink-0 text-xs text-success">{t("taskCreation.draftApplied")}</p>}{children}</>}
  </>;
}
