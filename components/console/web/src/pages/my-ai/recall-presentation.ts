import type { EmployeeRecallEvent, EmployeeRecallSelection, RecallEvidence, RecallExperienceSelection } from "../../lib/employee-recalls";
import type { Translator } from "../../lib/i18n";
import type { EvidenceVersion } from "../../store/colleague-store";
import type { RecallGraphEvent } from "../../components/employee/recall-graph-model";
import { cleanRecallQuery, type CleanedRecallQuery } from "./recall-query-clean";

export function recallSelectionKey(entry: EmployeeRecallSelection, index: number) {
  return `${entry.kind}:${entry.id}:r${entry.revision}:${index}`;
}

export function recallQueryMeta(query: string, t: Translator): CleanedRecallQuery {
  return cleanRecallQuery(query, t("employeeRecall.questionMissing"));
}

export function recallQuestion(query: string, t: Translator) {
  return recallQueryMeta(query, t).text;
}

export function recallSelectionTitle(entry: EmployeeRecallSelection, t: Translator) {
  if (entry.kind === "experience" && entry.sourceState === "unavailable") return t("recallGraph.restrictedExperience");
  return entry.title || t(entry.kind === "memory" ? "employeeRecall.memoryDialog" : "employeeRecall.experienceDialog");
}

/** 画布只接收允许展示的历史元数据；来源受限时不把冻结正文或标题交给节点。 */
export function recallGraphEvent(event: EmployeeRecallEvent, t: Translator): RecallGraphEvent {
  return { id: event.id, query: recallQuestion(event.query, t), selected: event.selected.map((entry, index) => {
    const node = { key: recallSelectionKey(entry, index), kind: entry.kind, title: recallSelectionTitle(entry, t) };
    if (entry.kind === "experience" && entry.sourceState === "unavailable") return { ...node, unavailable: true };
    return { ...node, revision: entry.revision,
      verification: entry.kind === "experience" ? entry.state === "counterexample" ? "counterexample" as const : entry.verification.state : undefined };
  }) };
}

export function recallSourceHref(source: RecallEvidence["source"]) {
  if (!source.workspaceId) return undefined;
  const workspace = encodeURIComponent(source.workspaceId);
  if (source.taskId) return `/w/${workspace}/tasks/${encodeURIComponent(source.taskId)}`;
  if (source.conversationId) return `/w/${workspace}/chat?conversation=${encodeURIComponent(source.conversationId)}`;
  return undefined;
}

/** 只用本次响应已鉴权的精确版本证据，不再查询当前经验；角色和执行结果分别显示。 */
export function recallSourceVersions(entry: RecallExperienceSelection, t: Translator): EvidenceVersion[] {
  return [{ revision: entry.revision, title: entry.title, content: entry.content, evidenceRefs: entry.sources.map(source => source.id),
    workRecords: entry.sources.map(source => ({
      id: source.id, goal: source.workId || source.id, status: source.outcome ?? "unknown", contribution: "",
      deliveredAt: source.capturedAt, href: recallSourceHref(source.source),
      details: [t(source.role === "validation" ? "employeeRecall.validationRole" : "employeeRecall.sourceRole"),
        t(source.testsExecuted === true ? "employeeRecall.testsExecuted" : source.testsExecuted === false ? "employeeRecall.testsNotExecuted" : "employeeRecall.testsUnknown"),
        ...recallSourceDetails(source.source, t), source.id],
    })),
  }];
}

function recallSourceDetails(source: RecallEvidence["source"], t: Translator) {
  return [
    ...(source.turnId ? [t("employeeRecall.sourceTurn", { id: source.turnId })] : []),
    ...(source.workNodeId ? [t("employeeRecall.sourceNode", { id: source.workNodeId })] : []),
    ...(source.attempt !== undefined ? [t("employeeRecall.sourceAttempt", { value: source.attempt })] : []),
    ...(source.generation !== undefined ? [t("employeeRecall.sourceGeneration", { value: source.generation })] : []),
    ...(source.taskSnapshotGeneration !== undefined ? [t("employeeRecall.sourceSnapshot", { value: source.taskSnapshotGeneration })] : []),
  ];
}
