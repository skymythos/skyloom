import { fallbackTranslator } from "./i18n";
import { translate, type Translator } from "./i18n";
import { LocalizedError } from "./i18n-errors";
import type { FormationSource, LearningOperation } from "../store/colleague-store";
import { object, text, number, list, strings, type Wire } from "./colleague-wire";

const invalidPreview = () => new LocalizedError("chat.colleagueApi.theEmployeeAPIReturnedAnInvalidObject");

export function mapFormationSource(value: unknown): FormationSource {
  const v = object(value);
  if (!["instruction", "method"].includes(text(v.kind)) || !["active", "candidate", "counterexample", "excluded"].includes(text(v.state)) || typeof v.available !== "boolean") throw invalidPreview();
  const employeeId = text(v.employeeId), entryId = text(v.entryId), revision = number(v.revision);
  if (!employeeId || !entryId || !revision) throw invalidPreview();
  return {
    employeeId, entryId, revision, employeeName: text(v.employeeName), title: text(v.title), content: text(v.content),
    kind: v.kind as FormationSource["kind"], state: v.state as FormationSource["state"],
    workspaceId: text(v.workspaceId) || undefined, projectId: text(v.projectId) || undefined,
    evidenceIds: strings(v.evidenceIds), available: v.available, unavailableReason: text(v.unavailableReason) || undefined,
  };
}

function formationPlan(value: unknown, sources: FormationSource[]): LearningOperation["plan"] {
  if (value == null) return undefined;
  const plan = object(value);
  const byKey = new Map(sources.map(source => [`${source.employeeId}/${source.entryId}`, source]));
  const skills = list(plan.methodGroups).map(group => {
    const sourceKeys = strings(group);
    const selected = sourceKeys.map(key => byKey.get(key));
    if (!sourceKeys.length || selected.some(source => !source)) throw invalidPreview();
    return {
      name: selected[0]!.title,
      description: [...new Set(selected.map(source => source!.content))].join("\n\n"),
      sourceKeys,
    };
  });
  return { name: text(plan.name), responsibility: text(plan.responsibility), skills };
}

const statuses: Record<string, LearningOperation["status"]> = {
  needs_validation: "needs_validation", queued: "pending", processing: "running", preparing: "pending",
  skill: "running", role: "running", employee: "running", partial: "partial", completed: "completed",
  failed: "failed", waiting_source: "waiting_source", awaiting_confirmation: "awaiting_confirmation",
};
function formationStage(v: Wire, t: Translator) {
  const stages: Record<string, string> = {
    scanning: t("formationFlow.scanning"), planning: t("formationFlow.planning"), skills: t("formationFlow.skills"),
    role: t("formationFlow.role"), employee: t("formationFlow.employee"), awaiting_confirmation: t("formationFlow.awaitingConfirmation"),
    needs_validation: t("chat.colleagueApi.waitingForEvidenceOfRealWorkAdoption"), queued: t("chat.colleagueApi.joinedTheTeam"),
    processing: t("chat.colleagueApi.analysisAndFormation"), preparing: t("chat.colleagueApi.prepareEvidence"),
    skill: t("chat.colleagueApi.organizeSkills"), partial: t("chat.colleagueApi.keepExistingResults"),
    completed: t("chat.colleagueApi.formationIsComplete"), failed: t("chat.colleagueApi.formationFailed"), waiting_source: t("chat.colleagueApi.waitingForSource"),
  };
  const state = text(v.state);
  if (text(v.stage) === "awaiting_publication") return t("resourceLifecycle.trainingNotSavedStage");
  return ["completed", "failed", "partial", "needs_validation", "awaiting_confirmation"].includes(state) ? stages[state] : stages[text(v.stage)] ?? stages[state];
}
function formationOutputs(v: Wire, workspaceId: string, t: Translator): LearningOperation["outputs"] {
  const outputs: LearningOperation["outputs"] = list(v.artifacts).map(raw => {
    const artifact = object(raw), kind = text(artifact.kind);
    if (kind !== "skill" && kind !== "role") throw new LocalizedError("chat.colleagueApi.invalidCultureProductType");
    return {
      kind, label: text(artifact.name),
      href: `/w/${encodeURIComponent(workspaceId)}/${kind === "skill" ? "marketplace/skills" : "my-ai/agents"}/${encodeURIComponent(text(artifact.id))}`,
    };
  });
  if (v.formedEmployeeId) outputs.push({
    kind: "employee", label: v.employeeConfigured === true ? t("chat.colleagueApi.viewTrainedEmployees") : t("chat.colleagueApi.viewEmployeesUnderDevelopment"),
    href: `/w/${encodeURIComponent(workspaceId)}/my-ai?employee=${encodeURIComponent(text(v.formedEmployeeId))}`,
  });
  return outputs;
}
function formationSources(v: Wire, sources: FormationSource[], workspaceId: string, t: Translator) {
  return list(v.experienceRefs).map(raw => {
    const ref = object(raw);
    const source = sources.find(item => item.employeeId === ref.employeeId && item.entryId === ref.entryId);
    return {
      label: source ? `${source.employeeName} · ${source.title} · ${t("formationFlow.sourceVersion", { revision: source.revision })}` : `${text(ref.employeeId)} / ${text(ref.entryId)} · ${t("formationFlow.sourceVersion", { revision: number(ref.revision) })}`,
      href: `/w/${encodeURIComponent(text(ref.workspaceId, workspaceId) || workspaceId)}/my-ai?employee=${encodeURIComponent(text(ref.employeeId))}&tab=memory`,
    };
  });
}
function formationFailure(code: string, t: Translator): string {
  return ({
    "learning.personal_credential_required": t("errors.personalModelCredentialRequired"),
    "learning.multiple_responsibilities": t("chat.colleagueApi.theGoalIncludesAVarietyOfIndependent"),
    "learning.application_evidence_required": t("chat.colleagueApi.itIsAlsoNecessaryToActuallyAdopt"),
    "learning.dependency_failed": t("chat.colleagueApi.theFormationIsNotCompletedYetExisting"),
    "learning.training_conflict": t("employee.workbench.trainingConflict"),
    "learning.training_forbidden": t("employee.workbench.trainingForbidden"),
    "learning.source_changed": t("formationFlow.sourceChanged"),
    "learning.source_unavailable": t("formationFlow.sourceUnavailable"),
  } as Record<string, string>)[code] ?? code;
}

export function mapFormation(value: unknown, workspaceId: string, t: Translator = fallbackTranslator): LearningOperation {
  const v = object(value), request = object(v.request), state = text(v.state);
  if (text(request.workspaceId) && text(request.workspaceId) !== workspaceId) throw new LocalizedError("formationFlow.workspaceMismatch");
  if (!statuses[state]) throw new LocalizedError("chat.colleagueApi.theTrainingStageIsNotSupportedYet", { value1: state });
  const coverage = v.coverage ? object(v.coverage) : undefined;
  const sourceDetails = list(v.sourceDetails).map(mapFormationSource);
  const intent = text(request.intent);
  return {
    localized: currentT => mapFormation(value, workspaceId, currentT),
    training: request.training === true,
    id: text(v.id), employeeId: text(v.employeeId), revision: number(v.revision),
    goal: (intent && intent !== "employee" ? intent : text(request.name)) || t("chat.colleagueApi.cultivatedFromExperience"),
    stage: formationStage(v, t), stageCode: text(v.stage) || undefined, status: statuses[state],
    phase: request.requireConfirmation === true && v.confirmed !== true ? "analysis" : "creation",
    plan: v.plan && sourceDetails.length ? formationPlan(v.plan, sourceDetails) : undefined,
    sourceDetails,
    coverage: request.requireConfirmation === true ? t("formationFlow.selectedCoverage", { count: sourceDetails.length }) : coverage ? t("chat.colleagueApi.itemsHaveBeenScannedAndItemsHave", { value1: number(coverage.sourcesScanned), value2: number(coverage.sourcesCaptured), value3: coverage.scanComplete === true ? t("chat.colleagueApi.scanCompleted") : t("chat.colleagueApi.scanInProgress") }) : t("chat.colleagueApi.theServerDoesNotProvideCoverageStatistics"),
    sources: formationSources(v, sourceDetails, workspaceId, t),
    errors: [
      ...(text(v.failureCode) ? [formationFailure(text(v.failureCode), t)] : []),
      ...(coverage ? strings(coverage.unavailable).map(reason => t("chat.colleagueApi.sourceNotAccessible", { value1: reason })) : []),
    ],
    outputs: formationOutputs(v, workspaceId, t),
    retryable: !["learning.multiple_responsibilities", "learning.training_conflict", "learning.training_forbidden"].includes(text(v.failureCode)) && ["partial", "failed", "needs_validation"].includes(state),
  };
}
