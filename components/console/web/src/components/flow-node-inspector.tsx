import { useEffect, useState } from "react";
import { type FlowWorkNodeDefinition } from "../lib/http-api";
import { validFlowConnection } from "./flow-definition-canvas";
import type { WorkNodeAgentValue } from "./worknode-agent-editor";
import { WorkNodeAgentEditor } from "./worknode-agent-editor";
import { WorkNodeReferenceDetails, type FlowReturnContext } from "./worknode-reference-details";
import { PageFormField, PageFormGrid, PageSection, PageState } from "./product/page";
import { useI18n } from "./use-i18n";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Input } from "./ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { Textarea } from "./ui/textarea";
import { Trash2 } from "lucide-react";

export function FlowNodeInspector({ workspaceId, editable, selected, worknodes, flowReturn, onPatch, onDependencies, onDelete, onExtract, onReplaceReference, assignExistingReference = false }: { workspaceId: string; editable: boolean; selected?: FlowWorkNodeDefinition; worknodes: FlowWorkNodeDefinition[]; flowReturn?: FlowReturnContext; onPatch: (patch: Partial<FlowWorkNodeDefinition>) => void; onDependencies: (ids: string[]) => void; onDelete: () => void; onExtract?: () => void; onReplaceReference?: () => void; assignExistingReference?: boolean }) {
  const { t } = useI18n();
  if (!selected) return <PageState kind="empty" title={t("workflow.flowDesignWorkbench.selectAWorknodeToViewAndEdit")} />;
  const value: WorkNodeAgentValue = { employee: selected.employee, prompt: selected.prompt ?? "", model: selected.model ?? "task-default", agentRuntime: selected.agentRuntime ?? "", skills: selected.skills ?? [], mcp: selected.mcp ?? [], mcpAllowedTools: selected.mcpAllowedTools };
  const changeAgent = ({ allowSubagents: _allowSubagents, subagents, ...patch }: Partial<WorkNodeAgentValue>) => onPatch({ ...patch, ...(subagents ? { subagents: subagents.map((item) => ({ name: item.name, prompt: item.prompt, model: { inheritFrom: "primary" }, runtime: { inheritFrom: "primary" } })) } : {}) });
  return <aside className="flex h-full min-h-0 min-w-0 flex-col bg-surface" aria-label={t("workflow.interface.worknodeInspector")}>
    <header className="flex min-h-15 shrink-0 items-center justify-between gap-3 border-b border-border px-5"><div className="flex min-w-0 items-center gap-2"><strong className="min-w-0 truncate text-sm">{selected.title || selected.id}</strong><Badge tone={selected.template ? "info" : "default"} className="shrink-0">{t(selected.template ? "resourceLifecycle.referenceNodeBadge" : "resourceLifecycle.inlineNodeBadge")}</Badge></div><code className="max-w-28 truncate font-mono text-2xs text-muted-foreground">#{selected.id}</code></header>
    <Tabs defaultValue="config" className="flex min-h-0 flex-1 flex-col">
      <TabsList variant="underline" className="mx-5 shrink-0" aria-label={t("workflow.agent.config")}><TabsTrigger variant="underline" value="config">{t("workflow.agent.config")}</TabsTrigger><TabsTrigger variant="underline" value="io">{t("workflow.agent.io")}</TabsTrigger></TabsList>
      <TabsContent value="config" className="min-h-0 flex-1 overflow-y-auto p-5"><div className="grid min-w-0 gap-6">
        <PageFormField label={t("workflow.flowDesignWorkbench.nodeName")} htmlFor="flow-node-title" hint={<p id="flow-node-title-hint">{t(selected.template ? "workflow.flowDesignWorkbench.referenceNodeNameHint" : "workflow.flowDesignWorkbench.inlineNodeNameHint")}</p>}><Input id="flow-node-title" disabled={!editable} value={selected.title ?? ""} aria-describedby="flow-node-title-hint" onChange={(event) => onPatch({ title: event.target.value })} /></PageFormField>
        {selected.template ? <WorkNodeReferenceDetails workspaceId={workspaceId} reference={selected.template} nodeId={selected.id} flowReturn={flowReturn} onReplace={editable ? onReplaceReference : undefined} /> : <WorkNodeAgentEditor workspaceId={workspaceId} creationKey={selected.id} value={value} disabled={!editable} onChange={changeAgent} />}
      </div></TabsContent>
      <TabsContent value="io" className="min-h-0 flex-1 overflow-y-auto p-5"><div className="grid gap-6"><PageSection title={t("workflow.flowDesignWorkbench.dependencyEdges")}><fieldset disabled={!editable} className="grid gap-1">{worknodes.filter((node) => node.id !== selected.id).map((node) => { const checked = (selected.dependsOn ?? []).includes(node.id); return <label key={node.id} className="flex min-h-9 items-center gap-2 text-xs"><Checkbox checked={checked} disabled={!checked && !validFlowConnection(worknodes, node.id, selected.id)} onCheckedChange={() => onDependencies(checked ? (selected.dependsOn ?? []).filter((id) => id !== node.id) : [...(selected.dependsOn ?? []), node.id])} />{node.title || node.id}</label>; })}</fieldset><p className="mt-3 text-3xs leading-5 text-muted-foreground">{t("workflow.agent.connect")}</p></PageSection><PageSection title={t("workflow.agent.io")}><PageFormGrid><ReferenceListField label={t("workflow.flowDesignWorkbench.inputs")} values={selected.inputs ?? []} disabled={!editable} onChange={(inputs) => onPatch({ inputs })} /><ReferenceListField label={t("workflow.flowDesignWorkbench.outputs")} values={selected.outputs ?? []} disabled={!editable} onChange={(outputs) => onPatch({ outputs })} /></PageFormGrid></PageSection></div></TabsContent>
    </Tabs>
    {editable && <footer className="flex shrink-0 flex-wrap gap-2 border-t border-border px-5 py-3">{assignExistingReference && !selected.template && onReplaceReference && <Button size="sm" variant="outline" onClick={onReplaceReference}>{t("workflow.flowDesignWorkbench.selectPublishedWorknode")}</Button>}{!selected.template && onExtract && <Button size="sm" variant="outline" onClick={onExtract}>{t("workflow.flowDesignWorkbench.extractWorknode")}</Button>}<Button size="sm" variant="ghost" className="text-destructive" onClick={onDelete}><Trash2 className="size-3.5" />{t("workflow.flowDesignWorkbench.removeNode")}</Button></footer>}
  </aside>;
}

function ReferenceListField({ label, values, disabled, onChange }: { label: string; values: string[]; disabled: boolean; onChange: (values: string[]) => void }) {
  const serialized = values.join("\n");
  const [draft, setDraft] = useState(serialized);
  useEffect(() => setDraft(serialized), [serialized]);
  return <PageFormField label={label}><Textarea aria-label={label} disabled={disabled} rows={3} value={draft} onChange={(event) => { setDraft(event.target.value); onChange(event.target.value.split("\n").map((line) => line.trim()).filter(Boolean)); }} /></PageFormField>;
}
