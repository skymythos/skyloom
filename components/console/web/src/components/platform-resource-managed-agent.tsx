import { useEffect, useState, type FormEvent } from "react";
import type { AutopilotManagedAgent } from "../api/generated/models";
import { useSaveManagedAgent } from "../lib/autopilot/queries";
import {
  applyManagedAgentCandidate,
  parseManagedAgentProposalSource,
  serializeManagedAgentDraftSource,
} from "../lib/autopilot/managed-agent-draft";
import type { PlatformResourceFormProps } from "../lib/platform-resource-draft";
import { describeError } from "../lib/query-feedback";
import { useAgentCapabilityCatalog } from "../pages/agent-capability-data";
import { ManagedAgentStepDefine, normalizeMcpBindingsForCatalog } from "./fusion-agents/managed-agent-step-define";
import { Button } from "./ui/button";
import { SaveButton } from "./ui/save-button";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";

function emptyPlatformManagedAgent(workspaceId: string): AutopilotManagedAgent {
  const now = new Date().toISOString();
  return {
    id: "",
    workspaceId,
    slug: "",
    name: "",
    responsibility: "",
    sourceMode: "direct",
    employeeRefId: "",
    model: "",
    instructions: "",
    environmentId: "",
    revision: 0,
    hasDraftChanges: true,
    skills: [],
    mcpBindings: [],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: true, imEnabled: false, imVersionMode: "follow_latest", imBindings: [] },
    createdAt: now,
    updatedAt: now,
  };
}

/** 在对话侧栏或联动子草稿容器内编辑并保存 Managed Agent 候选。 */
export function PlatformResourceManagedAgent(props: PlatformResourceFormProps) {
  const { t } = useI18n();
  const parsed = parseManagedAgentProposalSource(props.source);
  const saveMutation = useSaveManagedAgent(props.workspaceId);
  const capabilityCatalog = useAgentCapabilityCatalog(props.workspaceId);
  const [validationError, setValidationError] = useState("");
  const [draft, setDraft] = useState<AutopilotManagedAgent>(() => {
    const base = emptyPlatformManagedAgent(props.workspaceId);
    const next = parsed ? applyManagedAgentCandidate(base, parsed) : base;
    return { ...next, sourceMode: "direct" };
  });

  useEffect(() => {
    if (!parsed) return;
    setDraft((prev) => ({ ...applyManagedAgentCandidate(prev, parsed), sourceMode: "direct" }));
  }, [props.revision, props.source]);

  if (!parsed) {
    return (
      <label className="grid gap-2 text-xs">
        {t("marketCreate.fixSource")}
        <Textarea
          value={props.source}
          disabled={props.disabled}
          onChange={(event) => props.onChange(event.target.value)}
        />
      </label>
    );
  }

  const busy = Boolean(props.disabled) || saveMutation.isPending;

  const handlePatch = (patch: Partial<AutopilotManagedAgent>) => {
    setValidationError("");
    const next = { ...draft, ...patch };
    setDraft(next);
    props.onChange(serializeManagedAgentDraftSource(next));
  };

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    const cleanName = draft.name.trim();
    if (!cleanName) {
      setValidationError(t("autopilot.editor.validationMissing"));
      return;
    }
    props.onBusyChange(true);
    saveMutation.mutate(
      {
        agent: {
          ...draft,
          sourceMode: "direct",
          workspaceId: props.workspaceId,
          name: cleanName,
          slug: draft.slug.trim(),
          employeeRefId: draft.employeeRefId?.trim(),
          responsibility: draft.responsibility?.trim(),
          model: draft.model?.trim(),
          instructions: draft.instructions?.trim(),
          mcpBindings: normalizeMcpBindingsForCatalog(draft.mcpBindings, capabilityCatalog.data ?? []),
        },
        expectedRevision: 0,
      },
      {
        onSuccess: (saved) => {
          props.onCreated({
            resourceKind: "managed_agent",
            resourceId: saved.id,
            receipt: { workspaceId: props.workspaceId, revision: saved.revision },
          });
        },
        onSettled: () => props.onBusyChange(false),
      },
    );
  };

  return (
    <form onSubmit={handleSubmit} className="grid min-w-0 gap-4">
      <fieldset disabled={busy} className="grid min-w-0 gap-4">
        <ManagedAgentStepDefine workspaceId={props.workspaceId} draft={draft} onPatch={handlePatch} />
      </fieldset>
      {(validationError || saveMutation.isError) && (
        <p role="alert" className="text-xs text-destructive">
          {validationError || describeError(saveMutation.error, { t }).message}
        </p>
      )}
      <div className="flex justify-end gap-2 border-t border-border pt-4">
        <Button type="button" variant="outline" disabled={busy} onClick={props.onCancel}>
          {t("common.cancel")}
        </Button>
        <SaveButton pending={saveMutation.isPending} disabled={busy}>
          {t("resourceCreation.confirmCreateManagedAgent")}
        </SaveButton>
      </div>
    </form>
  );
}
