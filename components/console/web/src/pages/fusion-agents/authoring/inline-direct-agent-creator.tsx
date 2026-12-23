import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { AutopilotManagedAgent } from "../../../api/generated/models";
import {
  autopilotAgentsPublish,
  autopilotAgentsPublishPreview,
  autopilotAgentsSave,
} from "../../../api/generated/autopilot/autopilot";
import type { ManagedAgentReference } from "../../../lib/fusion-agents/contract";
import { listManagedRoleModels } from "../../../lib/http-api";
import { formatPublishBlocker } from "../../../components/fusion-agents/publication/publish-blockers";
import { describeError } from "../../../lib/query-feedback";
import { createRequestId } from "../../../lib/request-id";
import { PageFormField, PageFormGrid } from "../../../components/product/page";
import { Button } from "../../../components/ui/button";
import { Input } from "../../../components/ui/input";
import { SelectControl } from "../../../components/ui/select";
import { useI18n } from "../../../components/use-i18n";

function buildDirectExecutorPayload(workspaceId: string, name: string, model: string): AutopilotManagedAgent {
  const now = new Date().toISOString();
  return {
    id: "",
    workspaceId,
    slug: "",
    name,
    responsibility: "",
    sourceMode: "direct",
    employeeRefId: "",
    model,
    instructions: "",
    environmentId: "",
    revision: 0,
    hasDraftChanges: true,
    skills: [],
    mcpBindings: [],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: false, imEnabled: false, imVersionMode: "follow_latest", imBindings: [] },
    createdAt: now,
    updatedAt: now,
  };
}

function modelRefValue(ref?: { gatewayId: string; model: string }): string {
  return ref ? `${ref.gatewayId}::${ref.model}` : "";
}

/** 轻量内联创建器：选模型后一键保存、预览并发布通用指令执行器 v1，并回填自动化步骤绑定。 */
export function InlineDirectAgentCreator({
  workspaceId,
  stepName,
  currentRef,
  currentAgentName,
  onSelect,
}: {
  workspaceId: string;
  stepName?: string;
  currentRef?: ManagedAgentReference;
  currentAgentName?: string;
  onSelect: (ref: ManagedAgentReference, agentName: string) => void;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const modelsQuery = useQuery({
    queryKey: ["managed-role-default-models", workspaceId],
    queryFn: () => listManagedRoleModels(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const [selectedModel, setSelectedModel] = useState("");
  const [nameInput, setNameInput] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<unknown>(null);
  const [previewBlockers, setPreviewBlockers] = useState<string[]>([]);
  const [draftRef, setDraftRef] = useState<{ id: string; revision: number } | null>(null);

  const modelOptions = (modelsQuery.data?.models ?? []).map((item) => ({
    value: modelRefValue(item.modelRef),
    label: `${item.displayName} · ${item.modelRef.gatewayId}`,
  }));
  const defaultValue = modelRefValue(modelsQuery.data?.defaultModelRef);
  const activeModel = selectedModel || (modelOptions.some((o) => o.value === defaultValue) ? defaultValue : modelOptions[0]?.value ?? "");
  const fallbackName = stepName?.trim() || t("automation.managedAgent.directExecutorDefaultName");

  const handleCreate = async () => {
    if (!activeModel || submitting) return;
    setSubmitting(true);
    setSubmitError(null);
    setPreviewBlockers([]);
    const resolvedName = nameInput.trim() || fallbackName;
    try {
      const payload = buildDirectExecutorPayload(workspaceId, resolvedName, activeModel);
      const saved = await autopilotAgentsSave({
        workspaceId,
        expectedRevision: draftRef?.revision ?? 0,
        agent: draftRef ? { ...payload, id: draftRef.id, revision: draftRef.revision } : payload,
      });
      setDraftRef({ id: saved.data.id, revision: saved.data.revision });
      const preview = await autopilotAgentsPublishPreview(saved.data.id, { workspaceId });
      if (!preview.data.automationAvailable || preview.data.blockers.length > 0) {
        setPreviewBlockers(preview.data.blockers.length ? preview.data.blockers : ["unavailable"]);
        return;
      }
      const version = await autopilotAgentsPublish(
        saved.data.id,
        { workspaceId, expectedDraftRevision: preview.data.draftRevision, previewDigest: preview.data.previewDigest },
        { headers: { "Idempotency-Key": createRequestId() } },
      );
      setDraftRef(null);
      void queryClient.invalidateQueries({ queryKey: ["autopilot", workspaceId, "published"] });
      void queryClient.invalidateQueries({ queryKey: ["autopilot", workspaceId, "agents"] });
      void queryClient.invalidateQueries({ queryKey: ["autopilot", "published-agents"] });
      onSelect({ agentId: version.data.agentId, version: version.data.version }, version.data.snapshot.name || resolvedName);
    } catch (error) {
      setSubmitError(error);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="grid gap-3 rounded-lg border border-border bg-muted/20 p-3" data-slot="inline-direct-agent-creator">
      <p className="text-xs text-muted-foreground">{t("automation.managedAgent.directHint")}</p>
      {currentRef && (
        <p className="text-xs font-medium text-foreground">
          {t("automation.managedAgent.versionLabel", { name: currentAgentName || currentRef.agentId, version: currentRef.version })}
        </p>
      )}
      <PageFormGrid columns={2}>
        <PageFormField label={t("automation.managedAgent.directModel")}>
          <SelectControl
            ariaLabel={t("automation.managedAgent.directModel")}
            placeholder={t("employee.platform.editor.modelPlaceholder")}
            value={activeModel}
            options={modelOptions}
            disabled={modelsQuery.isPending || submitting || !modelOptions.length}
            onChange={setSelectedModel}
          />
        </PageFormField>
        <PageFormField label={t("automation.managedAgent.directExecutorName")} htmlFor="direct-executor-name">
          <Input
            id="direct-executor-name"
            value={nameInput}
            placeholder={fallbackName}
            disabled={submitting}
            onChange={(event) => setNameInput(event.target.value)}
          />
        </PageFormField>
      </PageFormGrid>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" size="sm" disabled={!activeModel || submitting} onClick={() => void handleCreate()}>
          {t(submitting ? "automation.managedAgent.directCreating" : currentRef ? "automation.managedAgent.directRebindAction" : "automation.managedAgent.directCreateAction")}
        </Button>
        {modelsQuery.isError && (
          <Button type="button" size="sm" variant="ghost" onClick={() => void modelsQuery.refetch()}>
            {t("common.retry")}
          </Button>
        )}
      </div>
      {modelsQuery.isError && <p role="alert" className="text-xs text-destructive">{describeError(modelsQuery.error, { t }).message}</p>}
      {previewBlockers.length > 0 && (
        <div role="alert" className="grid gap-1 text-xs text-destructive">
          {previewBlockers.map((blocker) => <p key={blocker}>{formatPublishBlocker(t, blocker)}</p>)}
        </div>
      )}
      {Boolean(submitError) && <p role="alert" className="text-xs text-destructive">{describeError(submitError, { t }).message}</p>}
    </div>
  );
}
