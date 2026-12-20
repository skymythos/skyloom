import { useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { parseDocument } from "yaml";
import { canManageWorkspaceResource } from "../lib/access";
import { listWorkNodeDefinitions, requestHTTP } from "../lib/http-api";
import type { PlatformResourceFormProps } from "../lib/platform-resource-draft";
import type { WorkNodeDefinition, WorkNodeDefinitionSpec } from "../lib/types";
import { useCreationCatalog } from "../pages/worknode-create-page";
import { blankWorkNode, specFromValues, valuesFromSpec, WorkNodeEditor, worknodeAgentValid } from "../pages/worknode-definition-form";
import { projectResourceSpec } from "./platform-resource-spec";
import { useResourceAttempt } from "./platform-resource-reconcile";
import { Button } from "./ui/button";
import { Textarea } from "./ui/textarea";
import { SelectControl } from "./ui/select";
import { useI18n } from "./use-i18n";

function validSpec(spec: Record<string, unknown>) {
  const strings = ["title", "model", "agentRuntime", "unitGate", "timeout", "prompt"];
  if (strings.some(key => spec[key] !== undefined && typeof spec[key] !== "string")) return false;
  if (["skills", "mcp"].some(key => spec[key] !== undefined && (!Array.isArray(spec[key]) || !(spec[key] as unknown[]).every(item => typeof item === "string")))) return false;
  if (spec.allowSubagents !== undefined && typeof spec.allowSubagents !== "boolean") return false;
  if (spec.employee !== undefined && (!spec.employee || typeof spec.employee !== "object" || Array.isArray(spec.employee) || typeof (spec.employee as { id?: unknown }).id !== "string")) return false;
  if (spec.subagents !== undefined && (!Array.isArray(spec.subagents) || !spec.subagents.every(item => item && typeof item === "object" && !Array.isArray(item) && ["name", "model", "prompt"].every(key => typeof item[key] === "string")))) return false;
  return true;
}

export function PlatformResourceWorknode(props: PlatformResourceFormProps) {
  const { t, formatError } = useI18n();
  const catalog = useCreationCatalog(props.workspaceId);
  const client = useQueryClient();
  const attempt = useResourceAttempt(props, catalog.identity.data?.userId);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const lock = useRef(false);
  const document = useMemo(() => parseDocument(props.source), [props.source]);
  const draft = useMemo(() => {
    try {
      if (document.errors.length) return undefined;
      const value = document.toJS({ maxAliasCount: 0 });
      if (!value || value.apiVersion !== "fusion.io/v1alpha1" || value.kind !== "WorkNode" || !value.metadata || typeof value.metadata.name !== "string" || !value.spec || typeof value.spec !== "object" || Array.isArray(value.spec) || !validSpec(value.spec)) return undefined;
      return valuesFromSpec(value.metadata.name, { title: "", ...value.spec } as WorkNodeDefinitionSpec, blankWorkNode("", "", catalog.models.data ?? [], catalog.runtimes.data ?? []));
    } catch { return undefined; }
  }, [document, catalog.models.data, catalog.runtimes.data]);
  const disabled = !!props.disabled || busy;
  const duplicate = !!draft && catalog.definitions.data?.some(item => item.name === draft.name);
  const valid = !!draft && !!draft.title.trim() && /^[a-z][a-z0-9-]*$/.test(draft.name) && (!duplicate || attempt.hasAttempt) && worknodeAgentValid(draft, catalog.models.data ?? [], catalog.runtimes.data ?? []);
  const save = async () => {
    if (lock.current || disabled || !valid || !draft) return;
    lock.current = true; setBusy(true); props.onBusyChange(true); setError(undefined);
    const scope = props.scope === "public" ? "public" : "workspace_private";
    const spec = specFromValues({ ...draft, title: draft.title.trim() });
    const projected = projectResourceSpec("worknode", spec);
    const reconcile = () => attempt.reconcile(draft.name, scope, projected, async () => (await listWorkNodeDefinitions(props.workspaceId)).find(item => item.name === draft.name));
    const complete = (reconciled: boolean) => {
      attempt.clear();
      void client.invalidateQueries({ queryKey: ["worknode-definitions", props.workspaceId] });
      props.onCreated({ resourceKind: "worknode", resourceId: draft.name, receipt: { workspaceId: props.workspaceId, status: "draft", ...(reconciled ? { reconciled: true } : {}) } });
    };
    try {
      if (attempt.hasAttempt && await reconcile()) { complete(true); return; }
      await attempt.record(draft.name, scope, projected);
      await requestHTTP<WorkNodeDefinition>("worknode.saveDraft", { workspaceId: props.workspaceId, name: draft.name, expectedRevision: 0, scope, spec });
      complete(false);
    } catch (cause) {
      try { if (await reconcile()) { complete(true); return; } } catch { /* 保留原失败，不认领不匹配的定义 */ }
      setError(cause);
    }
    finally { lock.current = false; setBusy(false); props.onBusyChange(false); }
  };
  if (catalog.loading) return <p role="status">{t("common.loading")}</p>;
  if (catalog.identity.isSuccess && !canManageWorkspaceResource(catalog.identity.data, props.workspaceId)) return <p role="alert">{t("workspaceSettings.denied")}</p>;
  if (catalog.failed) return <Button type="button" onClick={catalog.retry}>{t("common.retry")}</Button>;
  return <div className="grid min-w-0 gap-4">
    <label className="grid gap-2 text-xs">{t("template.lifecycle.scope")}<SelectControl placeholder={t("template.lifecycle.scope")} ariaLabel={t("template.lifecycle.scope")} value={props.scope} disabled={disabled} options={[{ value: "workspace", label: t("template.lifecycle.workspace") }, { value: "public", label: t("template.lifecycle.public") }]} onChange={value => props.onChange(props.source, value as "workspace" | "public")} /></label>
    {draft ? <fieldset disabled={disabled} className="min-w-0"><legend className="sr-only">{t("workflow.worknodesPage.createForm")}</legend><WorkNodeEditor workspaceId={props.workspaceId} disabled={disabled} identityEditable nameError={duplicate && !attempt.hasAttempt ? t("workflow.worknodesPage.thisWorknodeNameAlreadyExists") : undefined} value={draft} skills={catalog.skills.data ?? []} mcpServers={catalog.mcp.data ?? []} models={catalog.models.data ?? []} runtimes={catalog.runtimes.data ?? []} capabilitiesLoading={catalog.skills.isPending || catalog.mcp.isPending} capabilitiesError={catalog.skills.isError || catalog.mcp.isError} onChange={patch => { if (disabled) return; document.setIn(["metadata", "name"], patch.name ?? draft.name); document.setIn(["spec"], specFromValues({ ...draft, ...patch })); props.onChange(document.toString({ lineWidth: 0 })); }} /></fieldset> : <label className="grid gap-2 text-xs">{t("marketCreate.fixSource")}<Textarea value={props.source} disabled={disabled} onChange={event => props.onChange(event.target.value)} /></label>}
    {Boolean(error) && <p role="alert" className="text-xs text-destructive">{formatError(error, "workflow.worknodesPage.worknodeRegistryOperationFailed")}</p>}
    <div className="flex justify-end gap-2 border-t border-border pt-4"><Button type="button" variant="outline" disabled={disabled} onClick={props.onCancel}>{t("common.cancel")}</Button><Button type="button" disabled={disabled || !valid} onClick={() => void save()}>{t(busy ? "common.saving" : "template.lifecycle.save")}</Button></div>
  </div>;
}
