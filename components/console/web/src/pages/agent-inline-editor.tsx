import { useI18n } from "../components/use-i18n";
import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { parseAgentDefinition, stringifyAgentDefinition } from "../lib/agent-definition-format";
import { saveMarketplaceAssetDraft } from "../lib/http-api";
import type { MarketplaceAsset } from "../lib/types";
import { AgentCreateCapabilities } from "./agent-create-capabilities";
import { FusionManagedRoleForm } from "./fusion-managed-role-form";
import { managedAgentAssetContent, fusionManagedRoleIssue, readFusionManagedRole } from "./fusion-managed-role";
import { useRegisterEmployeeDraftBinding } from "../components/employee/employee-draft-context";

/** 保存当前内容与可见范围；冲突时保留本地输入供人工核对。 */
export function AgentInlineEditor({ asset, workspaceId, onCancel, onSaved, onBusyChange }: { asset: MarketplaceAsset; workspaceId: string; onCancel: () => void; onSaved: () => void; onBusyChange?: (busy: boolean) => void }) { const { t, formatError } = useI18n();
  const client = useQueryClient();
  const initialContent = managedAgentAssetContent(asset);
  const [value, setValue] = useState(() => stringifyAgentDefinition(initialContent ?? {}));
  const [scope, setScope] = useState<"workspace" | "public">(asset.scope === "public" ? "public" : "workspace");
  const [tab, setTab] = useState("basic");
  const [issue, setIssue] = useState<unknown>("");
  const maintenanceWorkspaceId = asset.maintenanceWorkspaceId || asset.originWorkspaceId || workspaceId;
  const dirty = value !== stringifyAgentDefinition(initialContent ?? {}) || scope !== asset.scope;
  const sections = [{ id: "basic", label: t("agent.agentInlineEditor.basicInformation") }, { id: "models", label: t("agent.agentInlineEditor.executionConfiguration") }, { id: "capabilities", label: t("agent.agentInlineEditor.boundCapabilities") }];
  const save = useMutation({
    mutationFn: () => {
      const content = parseAgentDefinition(value);
      const role = readFusionManagedRole(content);
      return saveMarketplaceAssetDraft({ assetId: asset.id, scope: asset.scope, targetScope: scope, workspaceId: asset.maintenanceWorkspaceId || asset.originWorkspaceId, expectedRevision: asset.revision, content, ...(role?.displayName ? { displayName: role.displayName.trim() } : {}) });
    },
    onMutate: () => onBusyChange?.(true),
    onSettled: () => onBusyChange?.(false),
    onSuccess: (updated) => { client.setQueryData(["marketplace-asset", updated.id], updated); void client.invalidateQueries({ queryKey: ["marketplace-assets"] }); onSaved(); },
  });
  useRegisterEmployeeDraftBinding(initialContent ? {
    workspaceId,
    read: () => { const role = readFusionManagedRole(parseAgentDefinition(value)); return { displayName: role?.displayName ?? asset.displayName, description: role?.description, instructions: role?.instructions, capabilityRefs: role?.capabilityRefs }; },
    apply: patch => {
      if (save.isPending) return false;
      const role = readFusionManagedRole(parseAgentDefinition(value));
      if (!role) return false;
      setValue(stringifyAgentDefinition({ ...role, ...patch }));
      setIssue(""); setTab("basic");
      return true;
    },
  } : undefined);
  function submit() {
    if (save.isPending) return;
    const validation = fusionManagedRoleIssue(value);
    if (validation) { setIssue(validation); return; }
    setIssue(""); save.mutate();
  }
  return <section className="grid min-w-0 gap-5" aria-label={t("resourceLifecycle.editAgent")} data-slot="agent-inline-editor">
    <div className="sticky top-0 z-20 flex flex-wrap items-center justify-between gap-3 border-y border-border bg-background py-3"><div><h2 className="m-0 text-sm font-semibold">{t("resourceLifecycle.editing")}</h2><p role="status" className="mt-1 mb-0 text-xs text-muted-foreground">{t(dirty ? "agent.agentInlineEditor.unsavedChanges" : "agent.agentInlineEditor.noUnsavedChanges")}</p></div><div className="flex gap-2"><Button type="button" variant="ghost" disabled={save.isPending} onClick={onCancel}>{t("agent.agentInlineEditor.cancel")}</Button><Button type="button" disabled={save.isPending || !initialContent} onClick={submit}>{save.isPending ? t("agent.agentInlineEditor.saving") : t("resourceLifecycle.save")}</Button></div></div>
    {(Boolean(issue) || save.isError) && <p role="alert" className="m-0 text-xs text-destructive">{issue ? formatError(issue) : `${t("resourceLifecycle.saveFailed")} ${formatError(save.error)}`}</p>}
    <label className="grid max-w-xs gap-1.5 text-xs font-medium">{t("resourceLifecycle.visibility")}<SelectControl ariaLabel={t("resourceLifecycle.visibility")} placeholder={t("resourceLifecycle.visibility")} value={scope} disabled={save.isPending} options={[{ value: "workspace", label: t("agentCreate.scopeWorkspace") }, { value: "public", label: t("agentCreate.scopePublic") }]} onChange={next => setScope(next as "workspace" | "public")} /></label>
    {initialContent && <Tabs value={tab} onValueChange={(next) => { setTab(next); setIssue(""); }} className="grid min-w-0 gap-4"><TabsList variant="underline" aria-label={t("agent.agentInlineEditor.editContent")} className="flex max-w-full justify-start gap-3 overflow-x-auto">{sections.map((section) => <TabsTrigger key={section.id} variant="underline" value={section.id} disabled={save.isPending}>{section.label}</TabsTrigger>)}</TabsList>
      {sections.map((section) => <TabsContent key={section.id} value={section.id} className="min-w-0"><fieldset disabled={save.isPending} className="min-w-0">{section.id === "capabilities" ? <AgentCreateCapabilities workspaceId={maintenanceWorkspaceId} value={readFusionManagedRole(parseAgentDefinition(value))?.capabilityRefs ?? []} onChange={capabilityRefs => setValue(stringifyAgentDefinition({ ...parseAgentDefinition(value) as object, capabilityRefs }))} disabled={save.isPending} /> : <FusionManagedRoleForm fallbackDisplayName={asset.displayName} section={section.id as "basic" | "models"} showHeading={false} workspaceId={maintenanceWorkspaceId} value={value} onChange={setValue} />}</fieldset></TabsContent>)}
    </Tabs>}
    <p className="text-xs text-muted-foreground">{t("resourceLifecycle.savedImmediately")}</p>
  </section>;
}
