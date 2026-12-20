import { Dialog } from "../../components/ui/dialog";
import { Badge } from "../../components/ui/badge";
import { Disclosure } from "../../components/ui/disclosure";
import { ResourceActionLink } from "../../components/resource-actions";
import { ExperienceWorkSources } from "../../components/employee/experience-work-sources";
import { useI18n } from "../../components/use-i18n";
import type { EmployeeRecallEvent, EmployeeRecallSelection, RecallExperienceSelection } from "../../lib/employee-recalls";
import { recallQueryMeta, recallSelectionKey, recallSelectionTitle, recallSourceVersions } from "./recall-presentation";

export function RecallInspector({ event, selected, onClose }: { event: EmployeeRecallEvent; selected: EmployeeRecallSelection | "all"; onClose: () => void }) {
  const { t } = useI18n();
  const entries = selected === "all" ? event.selected : [selected];
  const queryMeta = recallQueryMeta(event.query, t);
  const title = selected === "all" ? "employeeRecall.dialog" : selected.kind === "memory" ? "employeeRecall.memoryDialog" : "employeeRecall.experienceDialog";
  return <Dialog open title={t(title)} onClose={onClose}>
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-2">
        <p className="min-w-0 flex-1 break-words text-sm leading-6">{t("employeeRecall.question", { query: queryMeta.text })}</p>
        {queryMeta.hasPageContext && (
          <Badge tone="info">
            {queryMeta.pageTitle ? t("employeeRecall.pageContextBadge", { page: queryMeta.pageTitle }) : t("employeeRecall.pageContextAttached")}
          </Badge>
        )}
      </div>
      {entries.map((entry, index) => <RecallSnapshot key={recallSelectionKey(entry, index)} entry={entry} workspaceId={event.workspaceId} onNavigate={onClose} />)}
      {!entries.length && <p className="text-sm text-muted-foreground">{t("employeeRecall.noSelection")}</p>}
      <p className="text-xs leading-5 text-muted-foreground">{t("employeeRecall.revisionSnapshot")}</p>
      <ResourceActionLink to={`/w/${encodeURIComponent(event.workspaceId)}/chat?conversation=${encodeURIComponent(event.conversationId)}`}>{t("employeeRecall.querySource")}</ResourceActionLink>
    </div>
  </Dialog>;
}

function RecallSnapshot({ entry, workspaceId, onNavigate }: { entry: EmployeeRecallSelection; workspaceId: string; onNavigate: () => void }) {
  const { t } = useI18n();
  const unavailable = entry.kind === "experience" && entry.sourceState === "unavailable";
  if (unavailable) return <article aria-label={t("recallGraph.restrictedExperience")} className="space-y-3 rounded-xl border border-border p-4">
    <h3 className="text-sm font-semibold">{t("recallGraph.restrictedExperience")}</h3><p className="text-sm leading-6 text-muted-foreground">{t("employeeRecall.sourceUnavailable")}</p>
  </article>;
  const reason = entry.reason === "scope_active" ? t("employeeRecall.scopeActive") : entry.reason === "explicit_method" ? t("employeeRecall.explicitMethod") : entry.reason;
  return <article aria-label={recallSelectionTitle(entry, t)} className="space-y-3 rounded-xl border border-border p-4">
    <div className="flex items-start justify-between gap-2"><h3 className="break-words text-sm font-semibold">{recallSelectionTitle(entry, t)}</h3><Badge tone="muted">{t("recallGraph.revision", { revision: String(entry.revision) })}</Badge></div>
    <p className="text-xs text-muted-foreground">{t(entry.kind === "memory" ? "recallGraph.memory" : "recallGraph.experience")}</p>
    {entry.kind === "experience" && <ExperienceVerification entry={entry} />}
    <div><h4 className="mb-1 text-xs font-semibold">{t("employeeRecall.reason")}</h4><p className="break-words text-sm leading-6">{reason || t("employeeRecall.reasonMissing")}</p></div>
    {entry.kind === "experience" && entry.sourceState === "not_recorded" ? <p className="text-sm text-muted-foreground">{t("employeeRecall.sourceMissing")}</p> : <div><h4 className="mb-1 text-xs font-semibold">{t(entry.kind === "memory" ? "employeeRecall.content" : "employeeRecall.conclusion")}</h4><p className="whitespace-pre-wrap break-words text-sm leading-6">{entry.content || t("employeeRecall.bodyMissing")}</p></div>}
    {entry.kind === "experience" && entry.sourceState === "available" && <Disclosure title={t("employeeRecall.sources", { count: entry.sources.length })}><ExperienceWorkSources versions={recallSourceVersions(entry, t)} /></Disclosure>}
    {entry.kind === "memory" && (
      <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
        {entry.source && <p className="min-w-0 break-words text-xs text-muted-foreground">{[entry.source.kind, entry.source.label, entry.source.uri].filter(value => typeof value === "string").join(" · ")}</p>}
        <ResourceActionLink
          to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot&tab=memory&memoryId=${encodeURIComponent(entry.id)}`}
          onClick={onNavigate}
        >
          {t("employeeRecall.viewCurrentMemory")}
        </ResourceActionLink>
      </div>
    )}
  </article>;
}

function ExperienceVerification({ entry }: { entry: RecallExperienceSelection }) {
  const { t } = useI18n();
  const state = entry.state === "counterexample" ? "counterexample" : entry.verification.state;
  const text = state === "validated" ? "recallGraph.validated" : state === "pending" ? "recallGraph.pending" : state === "instruction" ? "recallGraph.instruction" : state === "counterexample" ? "recallGraph.counterexample" : "recallGraph.notRecorded";
  const description = entry.verification.state === "validated" ? t("employeeRecall.validation", { count: entry.verification.validationWorkIds?.length ?? 0 }) : t(entry.verification.state === "instruction" ? "employeeRecall.instruction" : "employeeRecall.noValidation");
  return <div className="space-y-2"><Badge tone={state === "validated" ? "success" : state === "counterexample" ? "warning" : "muted"}>{t(text)}</Badge><p className="text-xs leading-5 text-muted-foreground">{description}</p></div>;
}
