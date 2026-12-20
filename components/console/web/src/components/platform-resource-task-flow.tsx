import { useRef, useState } from "react";
import { parseDocument } from "yaml";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { FlowDesignWorkbench } from "./flow-design-workbench";
import { Button } from "./ui/button";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";
import { getFlowDefinition, requestHTTP, type ArtifactDraftImportResult, type FlowDefinitionView } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { formatWorkflowFeedback, workflowFailure, type WorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { canManageWorkspaceResource } from "../lib/access";
import type { PlatformResourceFormProps } from "../lib/platform-resource-draft";
import { projectResourceSpec } from "./platform-resource-spec";
import { useResourceAttempt } from "./platform-resource-reconcile";
import { FlowCreationFields, readFields, setField } from "../pages/flow-create-page";

export function PlatformResourceTaskFlow(props: PlatformResourceFormProps) {
  const { t } = useI18n();
  const client = useQueryClient();
  const identity = useCurrentIdentity();
  const attempt = useResourceAttempt(props, identity.data?.userId);
  const [busy, setBusy] = useState(false);
  const [reading, setReading] = useState(false);
  const [error, setError] = useState<WorkflowFeedback>();
  const lock = useRef(false);
  const fields = readFields(props.source);
  const scope = props.scope === "public" ? "public" : "workspace_private";
  const disabled = !!props.disabled || busy || reading;
  const valid = Boolean(fields?.hasWorknodes && /^[a-z][a-z0-9-]*$/.test(fields.name.trim()) && fields.title.trim());
  const definition: FlowDefinitionView = { workspaceId: props.workspaceId, name: "new-flow", scope, releases: [], tags: {}, tagRevision: 0 };
  const update = (source: string) => { if (!disabled) { props.onChange(source); setError(undefined); } };
  const create = async () => {
    if (lock.current || disabled || !valid || !fields) return;
    lock.current = true; setBusy(true); props.onBusyChange(true); setError(undefined);
    let spec: unknown;
    const reconcile = () => attempt.reconcile(fields.name.trim(), scope, spec, () => getFlowDefinition(props.workspaceId, fields.name.trim()));
    const complete = (reconciled: boolean, missingDependencies?: string[]) => {
      attempt.clear();
      void client.invalidateQueries({ queryKey: ["flows", props.workspaceId] });
      props.onCreated({ resourceKind: "flow", resourceId: fields.name.trim(), receipt: { workspaceId: props.workspaceId, ...(reconciled ? { reconciled: true } : { missingDependencies }) } });
    };
    try {
      const yaml = setField(setField(props.source, ["metadata", "name"], fields.name.trim()), ["spec", "title"], fields.title.trim());
      spec = projectResourceSpec("flow", parseDocument(yaml).toJS({ maxAliasCount: 0 }).spec);
      if (attempt.hasAttempt && await reconcile()) { complete(true); return; }
      await attempt.record(fields.name.trim(), scope, spec);
      const result = await requestHTTP<ArtifactDraftImportResult<FlowDefinitionView>>("flow.importDraft", { workspaceId: props.workspaceId, yaml, expectedRevision: 0, scope });
      complete(false, result.missingDependencies);
    } catch (reason) {
      try { if (spec !== undefined && await reconcile()) { complete(true); return; } } catch { /* 保留原失败，不认领不匹配的定义 */ }
      setError(workflowFailure(reason, "workflow.flowsPage.unableToCreateFlowDraft"));
    }
    finally { lock.current = false; setBusy(false); props.onBusyChange(false); }
  };
  if (identity.isPending) return <p role="status">{t("common.loading")}</p>;
  if (identity.isError) return <Button type="button" onClick={() => void identity.refetch()}>{t("common.retry")}</Button>;
  if (!canManageWorkspaceResource(identity.data, props.workspaceId)) return <p role="alert">{t("workspaceSettings.denied")}</p>;
  return <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-4">
    {error && <p role="alert" className="text-xs text-destructive">{formatWorkflowFeedback(t, error)}</p>}
    <FlowCreationFields draft={{ yaml: props.source, scope }} fields={fields} busy={disabled} reading={reading} onField={(path, value) => update(setField(props.source, path, value))} onScope={value => props.onChange(props.source, value === "public" ? "public" : "workspace")} onImport={async file => { setReading(true); try { props.onChange(await file.text()); } finally { setReading(false); } }} />
    {!fields && <label className="grid gap-2 text-xs">{t("marketCreate.fixSource")}<Textarea value={props.source} disabled={disabled} onChange={event => update(event.target.value)} /></label>}
    {fields && <FlowDesignWorkbench workspaceId={props.workspaceId} definition={definition} editable={!disabled} yaml={props.source} onYAMLChange={update} onSave={async () => false} saving={busy} onReload={async () => undefined} autoSave={false} />}
    <div className="flex justify-end gap-2 border-t border-border pt-4"><Button type="button" variant="outline" disabled={disabled} onClick={props.onCancel}>{t("common.cancel")}</Button><Button type="button" disabled={disabled || !valid} onClick={() => void create()}>{t(busy ? "workflow.flowsPage.creating" : "workflow.flowsPage.createAndEdit")}</Button></div>
  </div>;
}
