import { useLocation, useSearchParams } from "react-router-dom";
import { type WorkflowFeedback, workflowFailure, workflowMessage, formatWorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { useI18n } from "./use-i18n";
import { translate, type Translator, type MessageKey, type MessageValues } from "../lib/i18n";
import { createRequestId } from "../lib/request-id";
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CircleAlert, ChevronDown, GitBranch, Plus, Redo2, Undo2 } from "lucide-react";
import { PageState } from "./product/page";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { ResizableSplitPane } from "./resizable-split-pane";
import { FlowNodeInspector } from "./flow-node-inspector";
import { FlowDefinitionCanvas } from "./flow-definition-canvas";
import { parseDocument } from "yaml";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { RadioGroup, RadioGroupItem } from "./ui/radio-group";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { Textarea } from "./ui/textarea";
import { applyFlowDesignChanges, extractFlowWorkNode, listWorkNodeDefinitions, type FlowDefinitionView, type FlowDesignOperation, type FlowWorkNodeDefinition } from "../lib/http-api";
import { currentWorkNodeDefinition, flowDraftYAML } from "../lib/flow-registry-definition";
import { useRegisterAgentDesignBinding } from "./agent-page-context";

type ViewMode = "dag" | "source" | "dependencies";
type SaveState = "saved" | "dirty" | "saving" | "invalid" | "conflict";

type ParsedFlow = {
  worknodes: FlowWorkNodeDefinition[];
  title: string;
  description: string;
};

export function FlowDesignWorkbench({ workspaceId, definition, editable, yaml, onYAMLChange, onSave, saving, onReload, autoSave = true, assignExistingReference = false }: {
  workspaceId: string;
  definition: FlowDefinitionView;
  editable: boolean;
  yaml: string;
  onYAMLChange: (yaml: string) => void;
  onSave: () => Promise<boolean>;
  saving: boolean;
  onReload: () => Promise<unknown>;
  autoSave?: boolean;
  assignExistingReference?: boolean;
}) {
  const { t } = useI18n();
  const parsed = useMemo(() => parseFlow(yaml, t), [yaml, t]);
  const [lastValid, setLastValid] = useState<ParsedFlow>(() => parsed.value ?? { worknodes: [], title: definition.name, description: "" });
  const [creationParams] = useSearchParams();
  const location = useLocation();
  const [selectedId, setSelectedId] = useState<string | undefined>(
    () => creationParams.get("employeeTarget") ?? creationParams.get("node") ?? undefined,
  );
  const requestedNodeId = creationParams.get("node");
  useEffect(() => {
    if (requestedNodeId) setSelectedId(requestedNodeId);
  }, [requestedNodeId]);
  const [view, setView] = useState<ViewMode>("dag");
  const [savedYAML, setSavedYAML] = useState(yaml);
  const [history, setHistory] = useState<string[]>([]);
  const [future, setFuture] = useState<string[]>([]);
  const [notice, setNotice] = useState<WorkflowFeedback>();
  const [failure, setFailure] = useState<WorkflowFeedback>();
  const [pending, setPending] = useState<{ operations: FlowDesignOperation[]; local?: boolean; titleKey: MessageKey; titleValues?: MessageValues; baseRevision?: number; risk?: "low" | "high" }>();
  const [extracting, setExtracting] = useState(false);
  const [extractName, setExtractName] = useState("");
  const [extractOpen, setExtractOpen] = useState(false);
  const [referenceOpen, setReferenceOpen] = useState(false);
  const [referenceTargetID, setReferenceTargetID] = useState<string>();
  const [referenceID, setReferenceID] = useState("");
  const lastSaveRef = useRef(0);
  const workNodes = useQuery({ queryKey: ["worknode-definitions", workspaceId], queryFn: () => listWorkNodeDefinitions(workspaceId), enabled: editable, retry: false });
  const referenceableWorkNodes = useMemo(() => (workNodes.data ?? []).flatMap((item) => {
    const release = item.releases.find((candidate) => candidate.version === item.tags.latest);
    const spec = assignExistingReference ? release?.spec : item.draft?.spec ?? release?.spec ?? item.releases[0]?.spec;
    if (!spec) return [];
    const currentTemplate=(parsed.value ?? lastValid).worknodes.find(node=>node.id===referenceTargetID)?.template;
    const currentSource=currentTemplate ? currentWorkNodeDefinition(currentTemplate.name,workNodes.data ?? [],workspaceId,currentTemplate.workspaceId) : undefined;
    const retainingLegacy=currentTemplate?.name===item.name && (currentSource?.workspaceId || workspaceId)===(item.workspaceId || workspaceId);
    if (!spec.employee && !retainingLegacy) return [];
    return [{ id: `${item.workspaceId || workspaceId}:${item.name}`, workspaceId: item.workspaceId || workspaceId, name: item.name, title: spec.title || item.name }];
  }), [workNodes.data, workspaceId, parsed.value, lastValid, referenceTargetID, assignExistingReference]);

  useRegisterAgentDesignBinding(autoSave && editable && definition.draft ? {
    assetKind: "flow",
    assetName: definition.name,
    baseRevision: definition.draft.revision,
    onApplied: async () => { setNotice(workflowMessage("workflow.flowDesignWorkbench.assistantChangeSetAppliedTheEditorIs")); await onReload(); },
    onPending: (event) => {
      const operations = (event.operations ?? []) as FlowDesignOperation[];
      if (operations.length) setPending({ operations, titleKey: event.risk === "low" ? "workflow.flowDesignWorkbench.confirmAssistantFlowChanges" : "workflow.flowDesignWorkbench.confirmHighRiskAssistantFlowChanges", baseRevision: event.baseRevision, risk: event.risk });
    },
  } : undefined);

  useEffect(() => {
    if (parsed.value) setLastValid(parsed.value);
  }, [parsed.value]);
  useEffect(() => {
    setSavedYAML(editable ? flowDraftYAML(definition) : yaml);
    setHistory([]);
    setFuture([]);
  }, [definition.name, definition.draft?.revision, editable]);
  useEffect(() => {
    if (!autoSave || !editable || !parsed.value || yaml === savedYAML || saving) return;
    const sequence = ++lastSaveRef.current;
    const timer = window.setTimeout(async () => {
      const ok = await onSave();
      if (ok && sequence === lastSaveRef.current) setSavedYAML(yaml);
    }, 1200);
    return () => window.clearTimeout(timer);
  }, [autoSave, editable, onSave, parsed.value, savedYAML, saving, yaml]);

  const spec = parsed.value ?? lastValid;
  const selected = spec.worknodes.find((worknode) => worknode.id === selectedId) ?? spec.worknodes[0];
  const flowReturn = definition.name === "new-flow" ? undefined : {
    workspaceId,
    flowId: definition.name,
    flowTitle: spec.title || definition.name,
    href: `${location.pathname}${location.search}`,
  };
  const saveState: SaveState = parsed.error ? "invalid" : flowFailureIsConflict(failure) ? "conflict" : saving ? "saving" : yaml === savedYAML ? "saved" : "dirty";

  const commitYAML = (next: string) => {
    if (next === yaml) return;
    setHistory((items) => [...items.slice(-19), yaml]);
    setFuture([]);
    onYAMLChange(next);
  };
  const INLINE_ONLY_FIELDS = [
    "prompt",
    "model",
    "agentRuntime",
    "skills",
    "mcp",
    "allowSubagents",
    "subagents",
    "hooks",
    "attemptBudget",
    "interaction",
    "environment",
    "caches",
  ] as const;
  const patchWorkNode = (patch: Partial<FlowWorkNodeDefinition>) => {
    const index = spec.worknodes.findIndex((worknode) => worknode.id === selected?.id);
    if (index < 0 || !parsed.value || !editable) return;
    const nextEmployee = "employee" in patch ? Boolean(patch.employee?.id) : Boolean(selected?.employee?.id);
    const isEmptyInline = (val: unknown) =>
      val === undefined || val === "" || val === false || (Array.isArray(val) && val.length === 0);
    const next = mutateYAML(yaml, (document) => {
      for (const [key, value] of Object.entries(patch)) {
        const path = ["spec", "worknodes", index, key];
        if (key === "allowSubagents" || value === undefined || (nextEmployee && key !== "employee" && (INLINE_ONLY_FIELDS as readonly string[]).includes(key) && isEmptyInline(value))) {
          document.deleteIn(path);
        } else {
          document.setIn(path, value);
        }
      }
      if (nextEmployee) {
        for (const field of INLINE_ONLY_FIELDS) {
          if (isEmptyInline(document.getIn(["spec", "worknodes", index, field]))) {
            document.deleteIn(["spec", "worknodes", index, field]);
          }
        }
      } else if ("employee" in patch && !patch.employee) {
        document.deleteIn(["spec", "worknodes", index, "employee"]);
        if (!document.getIn(["spec", "worknodes", index, "model"])) {
          document.setIn(["spec", "worknodes", index, "model"], "task-default");
        }
      }
    });
    if (next) commitYAML(next);
  };
  const applyOperations = async (operations: FlowDesignOperation[], confirmedHighRisk = false, baseRevision = definition.draft?.revision ?? 0) => {
    if (!autoSave) return;
    setFailure(undefined);
    try {
      const result = await applyFlowDesignChanges({
        workspaceId,
        name: definition.name,
        baseRevision,
        idempotencyKey: createRequestId(),
        confirmHighRisk: confirmedHighRisk || undefined,
        operations,
      });
      const next = flowDraftYAML(result.definition);
      onYAMLChange(next);
      setSavedYAML(next);
      setNotice(result.auditSummary || workflowMessage("workflow.flowDesignWorkbench.changeSetValueApplied", { value1: result.changeSetId }));
      await onReload();
    } catch (error) {
      setFailure(workflowFailure(error, "workflow.flowDesignWorkbench.unableToApplyFlowChangeSet"));
    }
  };
  const addInline = () => {
    if (!parsed.value || !editable) return;
    const id = nextNodeId(spec.worknodes);
    const node = { id, title: t("workflow.flowDesignWorkbench.newWorknode"), kind: "generated", prompt: "", model: "task-default", outputs: ["result"] };
    const next = mutateYAML(yaml, (document) => document.addIn(["spec", "worknodes"], node));
    if (next) { commitYAML(next); setSelectedId(id); }
  };
  const openReferences = (nodeId?: string) => {
    const target = spec.worknodes.find(node => node.id === nodeId);
    setReferenceTargetID(nodeId);
    const source = target?.template ? currentWorkNodeDefinition(target.template.name, workNodes.data ?? [], workspaceId, target.template.workspaceId) : undefined;
    setReferenceID(source ? `${source.workspaceId || workspaceId}:${source.name}` : referenceableWorkNodes[0]?.id ?? "");
    setReferenceOpen(true);
  };
  const addReference = () => {
    const reference = referenceableWorkNodes.find((item) => item.id === referenceID);
    if (!reference || !parsed.value || !editable) return;
    const index = referenceTargetID ? spec.worknodes.findIndex(node => node.id === referenceTargetID) : -1;
    if (referenceTargetID && index < 0) return;
    const id = referenceTargetID ?? nextNodeId(spec.worknodes);
    const currentReference = index >= 0 ? spec.worknodes[index].template : undefined;
    const currentSource = currentReference ? currentWorkNodeDefinition(currentReference.name, workNodes.data ?? [], workspaceId, currentReference.workspaceId) : undefined;
    const sameSource = currentReference?.name === reference.name && (currentSource?.workspaceId || workspaceId) === reference.workspaceId;
    const template = sameSource ? { ...currentReference! } : { name: reference.name, ...(reference.workspaceId !== workspaceId ? { workspaceId: reference.workspaceId } : {}) };
    const next = mutateYAML(yaml, (document) => {
      if (referenceTargetID) {
        document.setIn(["spec", "worknodes", index, "template"], template);
        if (assignExistingReference) document.setIn(["spec", "worknodes", index, "kind"], "template");
        if (!sameSource) {
          for (const field of ["employee", "employeeId", "prompt", "model", "agentRuntime", "skills", "mcp", "hooks", "subagents", "attemptBudget", "interaction", "environment", "caches"])
            document.deleteIn(["spec", "worknodes", index, field]);
        }
      } else document.addIn(["spec", "worknodes"], { id, title: reference.title, kind: "template", template, outputs: ["result"] });
    });
    if (next) {
      commitYAML(next);
      setSelectedId(id);
      setReferenceOpen(false);
      setNotice(workflowMessage(referenceTargetID ? "workflow.flowDesignWorkbench.referenceReplaced" : "workflow.flowDesignWorkbench.valueValueAddedToTheDraftAs", { value1: reference.name }));
    } else setReferenceOpen(false);
  };
  const confirmPending = () => {
    if (!pending) return;
    if (pending.local) {
      const operation = pending.operations[0];
      const nodes = operation.op === "worknode.remove"
        ? spec.worknodes.filter((node) => node.id !== operation.nodeId).map((node) => ({ ...node, dependsOn: node.dependsOn?.filter((id) => id !== operation.nodeId) }))
        : operation.op === "worknode.setDependencies" ? spec.worknodes.map((node) => node.id === operation.nodeId ? { ...node, dependsOn: operation.dependsOn } : node) : spec.worknodes;
      const next = mutateYAML(yaml, (document) => document.setIn(["spec", "worknodes"], nodes));
      if (next) commitYAML(next);
    } else void applyOperations(pending.operations, true, pending.baseRevision);
    setPending(undefined);
  };
  const undo = () => {
    const previous = history.at(-1);
    if (!previous) return;
    setHistory((items) => items.slice(0, -1));
    setFuture((items) => [yaml, ...items].slice(0, 20));
    onYAMLChange(previous);
  };
  const redo = () => {
    const next = future[0];
    if (!next) return;
    setFuture((items) => items.slice(1));
    setHistory((items) => [...items, yaml].slice(-20));
    onYAMLChange(next);
  };
  const extract = async () => {
    if (!autoSave || !selected || !/^[a-z][a-z0-9-]*$/.test(extractName)) return;
    setExtracting(true);
    setFailure(undefined);
    try {
      const result = await extractFlowWorkNode({ workspaceId, flowName: definition.name, baseRevision: definition.draft?.revision ?? 0, nodeId: selected.id, worknodeName: extractName, idempotencyKey: createRequestId() });
      setNotice(workflowMessage("workflow.flowDesignWorkbench.valueExtractedIntoAStandaloneWorknodeDraft", { value1: result.worknodeName }));
      setExtractOpen(false);
    } catch (error) {
      setFailure(workflowFailure(error, "workflow.flowDesignWorkbench.unableToExtractWorknode"));
    } finally {
      setExtracting(false);
    }
  };

  return <section className="flex min-w-0 flex-1 flex-col overflow-hidden border-b border-border bg-transparent min-h-0" data-slot="flow-design-workbench">
    <Tabs value={view} onValueChange={(value) => setView(value as ViewMode)} className="flex min-h-0 min-w-0 flex-1 flex-col">
    <header className="flex min-w-0 shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-3">
        <TabsList aria-label={t("workflow.flowDesignWorkbench.flowEditorView")}>
          <TabsTrigger value="dag"><GitBranch size={13} />{t("workflow.agent.visual")}</TabsTrigger>
          <TabsTrigger value="source">{t("workflow.flowDesignWorkbench.source")}</TabsTrigger>
          <TabsTrigger value="dependencies">{t("template.lifecycle.references")}</TabsTrigger>
        </TabsList>
      <div className="flex min-w-0 flex-wrap items-center gap-2 text-2xs text-muted-foreground">
        {autoSave && <SaveStatus state={saveState} />}
        {editable && <><Button size="sm" variant="ghost" disabled={!history.length} onClick={undo}><Undo2 size={13} />{t("workflow.flowDesignWorkbench.undo")}</Button><Button size="sm" variant="ghost" disabled={!future.length} onClick={redo}><Redo2 size={13} />{t("workflow.flowDesignWorkbench.redo")}</Button><AddNodeMenu disabled={!parsed.value} onCreate={addInline} onReference={() => openReferences()} /></>}
      </div>
    </header>
    {(failure || notice) && <div className={failure ? "shrink-0 border-b border-destructive/30 bg-destructive-soft px-4 py-2.5 text-xs text-destructive" : "shrink-0 border-b border-border bg-console-subtle px-4 py-2.5 text-xs text-console-secondary"} role={failure ? "alert" : "status"}>{formatWorkflowFeedback(t, failure ?? notice)}</div>}
    {parsed.error && <div className="flex shrink-0 items-start gap-2 border-b border-destructive/30 bg-destructive-soft px-4 py-2.5 text-xs leading-5 text-destructive" role="alert"><CircleAlert className="mt-0.5 shrink-0" size={14} /><span>{parsed.error}{t("workflow.flowDesignWorkbench.sourceIsPreservedTheDagShowsThe")}</span></div>}
    <TabsContent value={view} className="flex min-h-0 min-w-0 flex-1" data-slot="flow-design-content">
      {view === "dag" && <ResizableSplitPane layout="stacked" storageKey={`flow:${workspaceId}:${definition.name}:dag-split`} defaultLeftPercent={60} minLeftPercent={60} minLeftPixels={0} minRightPixels={320} label={t("workflow.agent.resize")} left={<div className="relative h-full min-h-0 min-w-0 bg-canvas" aria-label={t("workflow.flowDesignWorkbench.flowDagEditor")}>
        <FlowDefinitionCanvas workspaceId={workspaceId} worknodes={spec.worknodes} selectedId={selected?.id} onSelect={setSelectedId} onConnect={editable && !!parsed.value ? (source, target) => { const node = spec.worknodes.find((item) => item.id === target); if (node) setPending({ local: true, operations: [{ op: "worknode.setDependencies", nodeId: target, dependsOn: [...(node.dependsOn ?? []), source] }], titleKey: "workflow.flowDesignWorkbench.updateDependenciesForValue", titleValues: { value1: node.title || node.id } }); } : undefined} />
      </div>} right={<FlowNodeInspector key={selected?.id} workspaceId={workspaceId} editable={editable && !!parsed.value} selected={selected} worknodes={spec.worknodes} flowReturn={flowReturn} onPatch={patchWorkNode} onDependencies={(dependsOn) => selected && setPending({ local: true, operations: [{ op: "worknode.setDependencies", nodeId: selected.id, dependsOn }], titleKey: "workflow.flowDesignWorkbench.updateDependenciesForValue", titleValues: { value1: selected.title || selected.id } })} onDelete={() => selected && setPending({ local: true, operations: [{ op: "worknode.remove", nodeId: selected.id }], titleKey: "environment.environmentDetail.deleteValue", titleValues: { value1: selected.title || selected.id } })} onReplaceReference={() => openReferences(selected?.id)} assignExistingReference={assignExistingReference} onExtract={autoSave ? () => { if (!selected) return; setExtractName(`${selected.id}-worknode`); setExtractOpen(true); } : undefined} />} />}
      {view === "source" && <SourceEditor yaml={yaml} editable={editable} onChange={commitYAML} />}
      {view === "dependencies" && <section className="min-h-0 min-w-0 flex-1 overflow-auto p-6" aria-label={t("template.lifecycle.references")}><h2 className="text-sm font-semibold">{t("workflow.flowDesignWorkbench.currentDefinitionDependencies")}</h2><div className="mt-3 divide-y divide-border border-y border-border">{spec.worknodes.filter((node) => node.template).map((node) => <div className="grid gap-1 py-3 text-xs" key={node.id}><strong>{node.title || node.id}</strong><code className="break-all text-muted-foreground">{node.template!.name}</code></div>)}{!spec.worknodes.some((node) => node.template) && <p className="py-4 text-xs text-muted-foreground">{t("workflow.flowDesignWorkbench.noStandaloneWorknodeReferences")}</p>}</div></section>}
    </TabsContent>
    </Tabs>
    {pending && <Dialog open title={t(pending.titleKey, pending.titleValues)} eyebrow={t(pending.risk === "low" ? "workflow.flowDesignWorkbench.confirmationRequiredByMode" : "workflow.flowDesignWorkbench.highRiskChange")} onClose={() => setPending(undefined)} footer={<><Button variant="ghost" onClick={() => setPending(undefined)}>{t("environment.environmentDetail.cancel")}</Button><Button variant={pending.risk === "low" ? "default" : "destructive"} onClick={confirmPending}>{t("workflow.flowDesignWorkbench.confirmApplication")}</Button></>}><p className="m-0 text-sm leading-6 text-console-secondary">{pending.risk === "low" ? t("workflow.flowDesignWorkbench.thisSessionRequiresConfirmationForEveryChange") : t("workflow.flowDesignWorkbench.thisChangeModifiesTheFlowExecutionTopology")} {t("workflow.flowDesignWorkbench.theControlPlaneChecksConflictsAgainstThe")}</p></Dialog>}
    {extractOpen && <Dialog open title={t("workflow.flowDesignWorkbench.extractStandaloneWorknode")} eyebrow={t("workflow.interface.keepOriginalFlowUnchanged")} onClose={() => setExtractOpen(false)} footer={<><Button variant="ghost" disabled={extracting} onClick={() => setExtractOpen(false)}>{t("environment.environmentDetail.cancel")}</Button><Button disabled={extracting || !/^[a-z][a-z0-9-]*$/.test(extractName)} onClick={() => void extract()}>{extracting ? t("workflow.flowDesignWorkbench.extracting") : t("template.lifecycle.createNode")}</Button></>}><label className="grid gap-1.5 text-xs font-medium text-console-secondary">{t("workflow.interface.worknodeName")}<Input autoFocus value={extractName} onChange={(event) => setExtractName(event.target.value.toLowerCase())} />{extractName && !/^[a-z][a-z0-9-]*$/.test(extractName) && <small className="text-destructive">{t("workflow.flowDesignWorkbench.useLowercaseLettersDigitsAndHyphensStart")}</small>}</label><p className="mt-3 text-xs leading-5 text-muted-foreground">{t("template.lifecycle.extractHint")}</p></Dialog>}
    {referenceOpen && <Dialog open title={t("workflow.flowDesignWorkbench.referenceExistingNode")} onClose={() => setReferenceOpen(false)} footer={<><Button variant="ghost" onClick={() => setReferenceOpen(false)}>{t("environment.environmentDetail.cancel")}</Button><Button disabled={!referenceID || workNodes.isError || !referenceableWorkNodes.some(item => item.id === referenceID)} onClick={addReference}>{t("workflow.flowDesignWorkbench.referencePinnedRelease")}</Button></>}>
      <p className="m-0 text-xs leading-5 text-muted-foreground">{t("template.lifecycle.referenceHint")}</p>
      {workNodes.isPending ? <PageState kind="loading" title={t("common.loading")} /> : workNodes.isError ? <PageState kind="error" title={t("feedback.loadFailed.title")} action={<Button variant="outline" onClick={() => void workNodes.refetch()}>{t("common.retry")}</Button>} /> : !referenceableWorkNodes.length ? <PageState kind="empty" title={t("template.lifecycle.emptyNodes")} /> : <RadioGroup aria-label={t("template.lifecycle.selectNode")} value={referenceID} onValueChange={setReferenceID} className="mt-3 max-h-64 overflow-auto">{referenceableWorkNodes.map((item) => <label className="flex min-h-11 items-center gap-3 rounded-lg px-2 py-1.5 text-xs hover:bg-surface-hover" key={item.id}><RadioGroupItem value={item.id} /><span className="grid min-w-0"><strong className="truncate text-foreground">{item.title}</strong><code className="truncate text-3xs text-muted-foreground">{item.name}{item.workspaceId !== workspaceId ? ` · ${item.workspaceId}` : ""}</code></span></label>)}</RadioGroup>}
    </Dialog>}
  </section>;
}

function AddNodeMenu({ disabled, onCreate, onReference }: { disabled: boolean; onCreate: () => void; onReference: () => void }) {
  const { t } = useI18n();
  return <DropdownMenu><DropdownMenuTrigger asChild><Button size="sm" variant="outline" disabled={disabled}><Plus className="size-3.5" />{t("workflow.agent.add")}<ChevronDown className="size-3.5" /></Button></DropdownMenuTrigger><DropdownMenuContent align="end" className="max-w-sm">
    <DropdownMenuItem onSelect={onCreate}><span className="grid gap-1"><strong className="text-xs font-medium">{t("workflow.flowDesignWorkbench.createInlineNode")}</strong><span className="whitespace-normal text-xs leading-5 text-muted-foreground">{t("workflow.flowDesignWorkbench.createInlineNodeHint")}</span></span></DropdownMenuItem>
    <DropdownMenuItem onSelect={onReference}><span className="grid gap-1"><strong className="text-xs font-medium">{t("workflow.flowDesignWorkbench.referenceExistingNode")}</strong><span className="whitespace-normal text-xs leading-5 text-muted-foreground">{t("workflow.flowDesignWorkbench.referenceExistingNodeHint")}</span></span></DropdownMenuItem>
  </DropdownMenuContent></DropdownMenu>;
}

function SourceEditor({ yaml, editable, onChange }: { yaml: string; editable: boolean; onChange: (value: string) => void }) {
  const { t } = useI18n();
  return <section className="flex h-full min-w-0 flex-1 flex-col bg-surface min-h-0" aria-label={t("workflow.flowDesignWorkbench.flowSourceEditor")}><header className="flex min-h-11 shrink-0 items-center justify-between gap-3 border-b border-border px-4 font-mono text-2xs text-muted-foreground"><span>flow.yaml</span><span>{t("workflow.flowDesignWorkbench.yamlIsTheAuthoritativeExecutionDefinition")}</span></header>{editable ? <Textarea aria-label={t("workflow.flowDesignWorkbench.editFlowYaml")} spellCheck={false} className="flex-1 resize-none rounded-none border-0 bg-background p-4 font-mono text-xs leading-5 text-foreground focus-visible:ring-inset min-h-0" value={yaml} onChange={(event) => onChange(event.target.value)} /> : <pre className="m-0 min-w-0 w-full flex-1 overflow-auto whitespace-pre bg-background p-4 font-mono text-xs leading-5 text-foreground min-h-0" aria-label={t("workflow.flowDesignWorkbench.flowYamlDefinition")}>{yaml}</pre>}</section>;
}

function flowFailureIsConflict(feedback: WorkflowFeedback | undefined): boolean {
  if (!feedback || typeof feedback === "string") return false;
  const cause = feedback.failure?.cause;
  if (!cause || typeof cause !== "object") return false;
  const code = "code" in cause && typeof cause.code === "string" ? cause.code.split(".").at(-1) : undefined;
  return code === "revision_conflict" || code === "version_conflict" || ("status" in cause && cause.status === 409);
}

function SaveStatus({ state }: { state: SaveState }) {
  const { t } = useI18n();
  const label = { saved: t("workflow.flowDesignWorkbench.saved"), dirty: t("workflow.flowDesignWorkbench.waitingForAutosave"), saving: t("workflow.flowDesignWorkbench.saving"), invalid: t("workflow.flowDesignWorkbench.sourceHasErrors"), conflict: t("workflow.flowDesignWorkbench.conflictsDetected") }[state];
  return <span className="inline-flex min-h-7 items-center gap-1.5 rounded-full border border-border bg-console-subtle px-2.5"><i className={state === "saved" ? "size-1.5 rounded-full bg-success" : state === "invalid" || state === "conflict" ? "size-1.5 rounded-full bg-destructive" : "size-1.5 rounded-full bg-warning"} aria-hidden="true" />{label}</span>;
}

function parseFlow(yaml: string, t: Translator = (key, values) => translate("zh-CN", key, values)): { value?: ParsedFlow; error?: string } {
  const document = parseDocument(yaml, { keepSourceTokens: true });
  if (document.errors.length) return { error: document.errors[0].message.split(" at line ")[0] };
  let value: { spec?: { title?: unknown; description?: unknown; worknodes?: unknown; stages?: unknown } } | null;
  try { value = document.toJS(); } catch { return { error: t("workflow.agent.invalidNode") }; }
  if (!value?.spec || typeof value.spec !== "object" || Array.isArray(value.spec)) return { error: t("workflow.flowDesignWorkbench.specWorknodesMustBeAnArray") };
  if ("stages" in value.spec) return { error: t("workflow.flowDesignWorkbench.specStagesIsDeprecatedUseSpecWorknodes") };
  if (!value?.spec || !Array.isArray(value.spec.worknodes)) return { error: t("workflow.flowDesignWorkbench.specWorknodesMustBeAnArray") };
  const worknodes = value.spec.worknodes.filter(validNodeShape);
  if (worknodes.length !== value.spec.worknodes.length) return { error: t("workflow.agent.invalidNode") };
  return { value: { worknodes, title: typeof value.spec.title === "string" ? value.spec.title : "", description: typeof value.spec.description === "string" ? value.spec.description : "" } };
}

function validNodeShape(item: unknown): item is FlowWorkNodeDefinition {
  if (!item || typeof item !== "object") return false;
  const node = item as Record<string, unknown>;
  if (typeof node.id !== "string") return false;
  if (!["title", "prompt", "model", "agentRuntime"].every((key) => node[key] === undefined || typeof node[key] === "string")) return false;
  if (!["dependsOn", "inputs", "outputs", "skills", "mcp"].every((key) => node[key] === undefined || (Array.isArray(node[key]) && node[key].every((value) => typeof value === "string")))) return false;
  if (node.employee && (typeof node.employee !== "object" || typeof (node.employee as { id?: unknown }).id !== "string")) return false;
  return !node.template || (typeof node.template === "object" && typeof (node.template as { name?: unknown }).name === "string");
}

function mutateYAML(yaml: string, mutate: (document: ReturnType<typeof parseDocument>) => void) {
  const document = parseDocument(yaml, { keepSourceTokens: true });
  if (document.errors.length) return undefined;
  mutate(document);
  return document.toString({ lineWidth: 0 });
}

function nextNodeId(worknodes: FlowWorkNodeDefinition[]) {
  let sequence = worknodes.length + 1;
  while (worknodes.some((worknode) => worknode.id === `worknode-${sequence}`)) sequence += 1;
  return `worknode-${sequence}`;
}
