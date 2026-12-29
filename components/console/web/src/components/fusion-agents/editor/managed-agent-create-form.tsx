import { lazy, Suspense, type FormEvent, type ReactNode } from "react";
import { CheckCircle2, ExternalLink, LoaderCircle, Plus, Rocket } from "lucide-react";
import { Link } from "react-router-dom";
import type { AutopilotManagedAgent } from "../../../api/generated/models";
import type { managedAutomationLink } from "../../../lib/autopilot/managed-agent-links";
import type { useManagedAgentResourceSync } from "../../../pages/fusion-agents/authoring/managed-agent-resource-sync";
import { AgentAvatarIcon } from "../../agent-avatar-icon";
import { PageFormField, PageFormGrid, PageSection } from "../../product/page";
import { LinkedResourceDraftsBar, ResourceCandidateReviewBanner } from "../../resource-creation-stage-two-bars";
import { Badge } from "../../ui/badge";
import { Button } from "../../ui/button";
import { Input } from "../../ui/input";
import { SaveButton } from "../../ui/save-button";
import { Textarea } from "../../ui/textarea";
import { useI18n } from "../../use-i18n";

const LazyPlatformResourceForm = lazy(() =>
  import("../../platform-resource-form").then((module) => ({ default: module.PlatformResourceForm })),
);

export function emptyManagedAgentDraft(workspaceId: string, initialEmployeeId?: string | null): AutopilotManagedAgent {
  const now = new Date().toISOString();
  const empId = initialEmployeeId?.trim() ?? "";
  return {
    id: "",
    workspaceId,
    slug: "",
    name: "",
    responsibility: "",
    sourceMode: empId ? "employee" : "direct",
    employeeRefId: empId,
    model: "",
    instructions: "",
    environmentId: "",
    revision: 0,
    hasDraftChanges: true,
    skills: [],
    mcpBindings: [],
    triggers: [],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: false, imEnabled: false, imVersionMode: "follow_latest", imBindings: [] },
    createdAt: now,
    updatedAt: now,
  };
}

export interface ManagedAgentEmployeeOption {
  id: string;
  name: string;
  responsibility?: string;
}

export function ManagedAgentCreateScaffold({
  workspaceId,
  draft,
  employees,
  employeesPending,
  automation,
  creation,
  busy,
  savePending,
  previewPending,
  feedback,
  onPatch,
  onSubmit,
  onSaveAndPreview,
}: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  employees: readonly ManagedAgentEmployeeOption[];
  employeesPending: boolean;
  automation: ReturnType<typeof managedAutomationLink>;
  creation: ReturnType<typeof useManagedAgentResourceSync>;
  busy: boolean;
  savePending: boolean;
  previewPending: boolean;
  feedback: ReactNode;
  onPatch: (next: Partial<AutopilotManagedAgent>) => void;
  onSubmit: (event: FormEvent) => void;
  onSaveAndPreview: () => void;
}) {
  const { t } = useI18n();
  const { resourceSession, selectedChildDraft, conflictCandidate } = creation;

  return (
    <>
      {resourceSession?.active && resourceSession.childDrafts.length ? (
        <LinkedResourceDraftsBar
          primaryKind="managed_agent"
          primaryTitle={draft.name.trim() || undefined}
          primaryDraft={resourceSession.primaryDraft}
          childDrafts={resourceSession.childDrafts}
          selectedDraftId={resourceSession.selectedDraftId}
          onSelectDraft={resourceSession.setSelectedDraftId}
        />
      ) : null}

      {conflictCandidate && !selectedChildDraft && (
        <ResourceCandidateReviewBanner
          currentContent={creation.draftSnapshot}
          candidateContent={conflictCandidate.source}
          disabled={busy}
          onKeep={creation.keepManualDraft}
          onAdopt={creation.adoptConflictCandidate}
        />
      )}

      {selectedChildDraft && resourceSession ? (
        <Suspense
          fallback={
            <p role="status" className="flex items-center gap-2 text-xs text-muted-foreground">
              <LoaderCircle aria-hidden="true" className="size-4 animate-spin" />
              {t("common.loading")}
            </p>
          }
        >
          <LazyPlatformResourceForm
            key={selectedChildDraft.draftId}
            workspaceId={workspaceId}
            draftId={selectedChildDraft.draftId}
            kind={selectedChildDraft.resourceKind}
            source={selectedChildDraft.source}
            scope={selectedChildDraft.scope}
            revision={selectedChildDraft.revision}
            disabled={resourceSession.controller.busy.includes(selectedChildDraft.draftId)}
            onChange={(source, scope) => resourceSession.controller.store.edit(selectedChildDraft.draftId, source, scope)}
            onCreated={(result) => resourceSession.controller.created(selectedChildDraft.draftId, result)}
            onBusyChange={(childBusy) => resourceSession.controller.store.busy(selectedChildDraft.draftId, childBusy)}
            onCancel={() => resourceSession.setSelectedDraftId("primary")}
          />
        </Suspense>
      ) : (
        <ManagedAgentCreateForm
          workspaceId={workspaceId}
          draft={draft}
          employees={employees}
          employeesPending={employeesPending}
          automationFlow={Boolean(automation)}
          busy={busy}
          savePending={savePending}
          previewPending={previewPending}
          feedback={feedback}
          onPatch={onPatch}
          onSubmit={onSubmit}
          onSaveAndPreview={onSaveAndPreview}
        />
      )}
    </>
  );
}

export function ManagedAgentCreateForm({
  workspaceId,
  draft,
  employees,
  employeesPending,
  automationFlow,
  busy,
  savePending,
  previewPending,
  feedback,
  onPatch,
  onSubmit,
  onSaveAndPreview,
}: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  employees: readonly ManagedAgentEmployeeOption[];
  employeesPending: boolean;
  automationFlow: boolean;
  busy: boolean;
  savePending: boolean;
  previewPending: boolean;
  feedback: ReactNode;
  onPatch: (next: Partial<AutopilotManagedAgent>) => void;
  onSubmit: (event: FormEvent) => void;
  onSaveAndPreview: () => void;
}) {
  const { t } = useI18n();
  const selectedEmployee = employees.find((item) => item.id === draft.employeeRefId);

  const selectEmployee = (emp: ManagedAgentEmployeeOption) => {
    const previousAutoName = selectedEmployee?.name ?? "";
    const shouldSyncName = !draft.name.trim() || draft.name.trim() === previousAutoName;
    const previousAutoResp = selectedEmployee?.responsibility ?? "";
    const shouldSyncResp = !draft.responsibility?.trim() || draft.responsibility?.trim() === previousAutoResp;
    onPatch({
      sourceMode: "employee",
      employeeRefId: emp.id,
      ...(shouldSyncName ? { name: emp.name } : {}),
      ...(shouldSyncResp && emp.responsibility ? { responsibility: emp.responsibility } : {}),
    });
  };

  return (
    <form id="managed-agent-form" onSubmit={onSubmit} className="grid gap-6">
      <PageSection
        title={t("autopilot.create.employeeLabel")}
        actions={
          <Link
            to={`/w/${encodeURIComponent(workspaceId)}/my-ai/agents/new?method=form`}
            className="inline-flex items-center gap-1 text-xs font-medium text-console-action hover:underline"
          >
            <Plus className="size-3.5" aria-hidden="true" />
            <span>{t("autopilot.create.newEmployeeLink")}</span>
          </Link>
        }
      >
        <div className="grid gap-4">
          {employees.length > 0 && (
            <div
              role="radiogroup"
              aria-label={t("autopilot.create.employeeLabel")}
              className="grid gap-2.5 @xl:grid-cols-2"
              data-slot="managed-employee-picker"
            >
              {employees.map((emp) => {
                const selected = draft.employeeRefId === emp.id;
                return (
                  <Button
                    key={emp.id}
                    type="button"
                    variant="outline"
                    role="radio"
                    aria-checked={selected}
                    disabled={busy}
                    onClick={() => selectEmployee(emp)}
                    className={`h-auto w-full items-start justify-start gap-3 whitespace-normal p-3 text-left font-normal ${
                      selected
                        ? "border-console-action bg-surface-selected hover:bg-surface-selected"
                        : "border-border bg-background hover:border-border-strong hover:bg-surface-hover"
                    }`}
                  >
                    <AgentAvatarIcon size={24} className="mt-0.5 shrink-0" />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate text-sm font-medium text-foreground">@{emp.name}</span>
                        {selected && (
                          <Badge tone="info">
                            <CheckCircle2 className="mr-1 size-3" aria-hidden="true" />
                            {t("autopilot.create.selectedBadge")}
                          </Badge>
                        )}
                      </div>
                      {emp.responsibility && (
                        <p className="mt-1 line-clamp-2 text-xs leading-5 text-muted-foreground">{emp.responsibility}</p>
                      )}
                    </div>
                  </Button>
                );
              })}
            </div>
          )}

          {!employeesPending && employees.length === 0 && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-subtle px-3.5 py-2.5 text-xs text-muted-foreground">
              <span>{t("autopilot.create.employeeEmpty")}</span>
              <Link
                to={`/w/${encodeURIComponent(workspaceId)}/my-ai/agents/new?method=form`}
                className="inline-flex items-center gap-1 font-medium text-console-action hover:underline"
              >
                <span>{t("autopilot.create.goEmployees")}</span>
                <ExternalLink className="size-3" aria-hidden="true" />
              </Link>
            </div>
          )}

          {selectedEmployee && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface-subtle px-3.5 py-2 text-xs">
              <span className="text-muted-foreground">{t("managedDetail.liveSyncHint")}</span>
              <Link
                to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=employees&employee=${encodeURIComponent(selectedEmployee.id)}`}
                className="inline-flex items-center gap-1 font-medium text-console-action hover:underline"
              >
                <span>{t("managedDetail.editEmployee")}</span>
                <ExternalLink className="size-3" aria-hidden="true" />
              </Link>
            </div>
          )}

          <PageFormGrid>
            <PageFormField label={t("autopilot.editor.name")} htmlFor="ma-name">
              <Input
                id="ma-name"
                value={draft.name}
                placeholder={t("autopilot.editor.namePlaceholder")}
                onChange={(e) => onPatch({ name: e.target.value })}
              />
            </PageFormField>
            <PageFormField label={t("autopilot.editor.responsibility")} htmlFor="ma-responsibility">
              <Textarea
                id="ma-responsibility"
                rows={1}
                value={draft.responsibility ?? ""}
                placeholder={t("autopilot.editor.responsibilityPlaceholder")}
                onChange={(e) => onPatch({ responsibility: e.target.value })}
              />
            </PageFormField>
          </PageFormGrid>
        </div>
      </PageSection>

      {feedback}

      <div className="flex flex-wrap items-center justify-end gap-2">
        {automationFlow ? (
          <>
            <SaveButton form="managed-agent-form" variant="outline" pending={savePending} disabled={busy}>
              {t("autopilot.editor.saveDraft")}
            </SaveButton>
            <Button type="button" disabled={busy} onClick={onSaveAndPreview}>
              <Rocket className="size-4" aria-hidden="true" />
              {previewPending ? t("common.loading") : t("autopilot.publish.preview")}
            </Button>
          </>
        ) : (
          <SaveButton form="managed-agent-form" pending={savePending} disabled={busy}>
            {t("autopilot.create.submit")}
          </SaveButton>
        )}
      </div>
    </form>
  );
}
