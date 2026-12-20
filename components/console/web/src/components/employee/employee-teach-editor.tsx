import { useQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { Link, useLocation, useParams } from "react-router-dom";
import type { ReactNode } from "react";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { CapabilityPicker } from "../capabilities/capability-picker";
import { SelectControl } from "../ui/select";
import { Textarea } from "../ui/textarea";
import { ModelIcon } from "../model-icon";
import { PageFormField, PageFormGrid, PageSection } from "../product/page";
import { listManagedRoleModels } from "../../lib/http-api";
import type { ModelRef } from "../../lib/types";
import { useAgentCapabilityCatalog } from "../../pages/agent-capability-data";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";

export interface EmployeeTeachValue {
  name: string;
  responsibility: string;
  instructions: string;
  capabilities: FusionManagedCapabilityRef[];
  model?: ModelRef;
}

const modelKey = (model?: ModelRef) => model ? JSON.stringify([model.gatewayId, model.model]) : "";

/** 服务端投影的能力引用转成共享编辑器使用的强类型引用。 */
export function teachCapabilities(refs: Array<{ kind: string; name: string; version: string; digest: string; assetId?: string }>): FusionManagedCapabilityRef[] {
  return refs.flatMap(ref => ref.kind === "skill" || ref.kind === "mcp" ? [{ ...ref, kind: ref.kind }] : []);
}

/** 创建与详情共用：名称、职责、角色 Prompt、Skills 与模型；Skill 只做引用选择。 */
export function EmployeeTeachEditor({
  value,
  onChange,
  workspaceId,
  showIdentity = true,
  showModelGateway = false,
  readOnly = false,
  disabled = false,
  skillsReadOnly = readOnly,
  stretchPrompt = false,
  renderSections,
  footer,
}: {
  value: EmployeeTeachValue;
  onChange: (patch: Partial<EmployeeTeachValue>) => void;
  workspaceId: string;
  showIdentity?: boolean;
  showModelGateway?: boolean;
  readOnly?: boolean;
  disabled?: boolean;
  skillsReadOnly?: boolean;
  stretchPrompt?: boolean;
  renderSections?: (fields: { prompt: ReactNode; model: ReactNode; skills: ReactNode }) => ReactNode;
  footer?: ReactNode;
}) {
  const { t } = useI18n();
  const models = useQuery({ queryKey: ["managed-role-default-models", workspaceId], queryFn: () => listManagedRoleModels(workspaceId), enabled: Boolean(workspaceId), retry: false });
  const catalog = useAgentCapabilityCatalog(workspaceId);
  const modelOptions = (models.data?.models ?? []).map(item => ({ value: modelKey(item.modelRef), label: showModelGateway ? `${item.displayName} · ${item.modelRef.gatewayId}` : item.displayName, icon: <ModelIcon modelId={item.modelId} iconBrand={item.iconBrand} /> }));
  const { workspaceId: routeWorkspaceId = workspaceId } = useParams();
  const location = useLocation();
  const returnTo = `${location.pathname}${location.search}`;
  const prompt = (
    <PageFormField label={t("employee.platform.editor.prompt")} htmlFor="employee-teach-prompt" hint={t("employee.platform.editor.promptHint")} className={stretchPrompt ? "flex min-h-64 flex-1 flex-col" : undefined}>
      <Textarea id="employee-teach-prompt" rows={14} className={stretchPrompt ? "h-auto min-h-0 flex-1 resize-none" : "h-auto"} disabled={readOnly || disabled} value={value.instructions} placeholder={t("employee.platform.editor.promptPlaceholder")} onChange={event => onChange({ instructions: event.target.value })} />
    </PageFormField>
  );
  const skills = (
    <PageSection variant="plain" title={t("employee.platform.editor.skills")} actions={
      <Button variant="outline" size="sm" asChild>
        <Link to={`/w/${encodeURIComponent(routeWorkspaceId)}/marketplace?type=skill&returnTo=${encodeURIComponent(returnTo)}`}><Plus aria-hidden="true" />{t("employee.platform.editor.writeSkill")}</Link>
      </Button>
    }>
      <CapabilityPicker
        kinds={["skill"]}
        value={value.capabilities}
        options={catalog.data ?? []}
        loading={catalog.isPending}
        failed={catalog.isError}
        onRetry={() => void catalog.refetch()}
        disabled={skillsReadOnly || disabled}
        onChange={capabilities => onChange({ capabilities })}
      />
    </PageSection>
  );
  const model = (
    <PageSection variant="plain" title={t("employee.platform.editor.model")}>
      <SelectControl ariaLabel={t("employee.platform.editor.model")} placeholder={t("employee.platform.editor.modelPlaceholder")} value={modelKey(value.model)} options={modelOptions} disabled={readOnly || disabled || models.isPending || !modelOptions.length} triggerClassName="w-full" onChange={next => onChange({ model: models.data?.models.find(item => modelKey(item.modelRef) === next)?.modelRef })} />
      {models.isPending && <p role="status" className="mt-3 text-xs text-muted-foreground">{t("employee.platform.editor.modelsLoading")}</p>}
      {models.isError && <div className="mt-3 flex items-center gap-2"><p role="alert" className="text-xs text-destructive">{t("employee.platform.editor.modelsFailed")}</p><Button variant="ghost" size="sm" onClick={() => void models.refetch()}>{t("employee.platform.editor.retry")}</Button></div>}
    </PageSection>
  );
  return <div className={stretchPrompt ? "flex h-full min-h-full flex-col gap-6 [&>*]:shrink-0" : "grid gap-8"} data-slot="employee-teach-editor">
    {showIdentity && <PageFormGrid>
      <PageFormField label={t("employee.platform.editor.name")} htmlFor="employee-teach-name"><Input id="employee-teach-name" disabled={readOnly || disabled} value={value.name} placeholder={t("employee.platform.editor.namePlaceholder")} onChange={event => onChange({ name: event.target.value })} /></PageFormField>
      <PageFormField label={t("employee.platform.editor.responsibility")} htmlFor="employee-teach-responsibility"><Input id="employee-teach-responsibility" disabled={readOnly || disabled} value={value.responsibility} placeholder={t("employee.platform.editor.responsibilityPlaceholder")} onChange={event => onChange({ responsibility: event.target.value })} /></PageFormField>
    </PageFormGrid>}
    {renderSections ? renderSections({ prompt, model, skills }) : <>{prompt}{skills}{model}</>}
    {footer}
  </div>;
}
