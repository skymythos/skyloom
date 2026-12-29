import { readToolPolicies } from "./employee/mcp-policies";
import { fallbackTranslator } from "./i18n";
import { translate, type Translator } from "./i18n";
import { colleagueCultivationApi } from "./colleague-cultivation-api";
import { LocalizedError } from "./i18n-errors";
import { object, text, number, list, strings, commandOptions } from "./colleague-wire";
import { mapFormation, mapFormationSource } from "./formation-projection";
import {
  employeesList, employeeGet, employeeCandidates, employeeWorkRecords,
  employeeExperience, employeeExperienceHistory, employeeCorrectExperience,
  employeeExcludeExperience, employeeHire, employeeSave,
  employeeRetire, employeeRestore, employeeSetAvatar, employeeDefinition, employeeCopy, employeeShare,
  employeeCreationPreview, employeeFeedbackSubmit, employeeFeedbackList,
} from "../api/generated/employee/employee";
import { employeeForm, employeeFormationGet, employeeFormationRetry, employeeLearningEvidence, employeeFormationSources, employeeFormationList, employeeFormationConfirm } from "../api/generated/employee-learning/employee-learning";
import { createRequestId } from "./request-id";
import type {
  ColleagueApi,
  ColleagueScope,
  Employee,
  EmployeeConfiguration,
  Experience,
  LearningOperation,
  EmployeeWorkRecord,
} from "../store/colleague-store";

function mapWorkRecord(raw: unknown, t: Translator): EmployeeWorkRecord {
  const v = object(raw);
  const workspaceId = text(v.workspaceId);
  const taskId = text(v.taskId);
  const conversationId = text(v.conversationId);
  const turnId = text(v.turnId);
  const evidenceId = text(v.evidenceId);
  // Task 证据的 conversationId/turnId 是 WorkNode Attempt 合成身份，不是聊天来源。
  const sourceChat = !taskId && conversationId ? {
    conversationId,
    turnId: turnId || undefined,
    messageId: text(v.sourceMessageId).trim() || undefined,
    workspaceId: workspaceId || undefined,
    title: text(v.sourceTitle).trim() || undefined,
    userName: text(v.sourceUserName).trim() || undefined,
  } : undefined;
  const taskHref = taskId ? `/w/${encodeURIComponent(workspaceId)}/tasks/${encodeURIComponent(taskId)}` : undefined;
  const href = sourceChat
    ? `/w/${encodeURIComponent(workspaceId)}/chat?${new URLSearchParams({ mode: "agent", conversation: sourceChat.conversationId, ...(sourceChat.messageId ? { message: sourceChat.messageId } : sourceChat.turnId ? { turn: sourceChat.turnId } : {}) })}`
    : taskHref;
  return {
    localized: currentT => mapWorkRecord(raw, currentT),
    id: evidenceId || `source:${JSON.stringify([workspaceId, taskId, conversationId, turnId, text(v.delegationId), text(v.workId)])}`,
    goal: text(v.title).trim() || t("employee.overview.workTitleUnavailable"),
    status: text(v.outcome),
    contribution: "",
    evidenceId: evidenceId || undefined,
    deliveredAt: text(v.updatedAt) || undefined,
    sourceChat,
    taskHref,
    href,
    details: taskId ? [`Task ${taskId}`, t("chat.colleagueApi.executionRecord", { value1: turnId })] : [`Turn ${turnId}`],
  };
}

function mapConfiguration(raw: unknown): EmployeeConfiguration {
 const value = object(raw);
 const model = value.defaultModel ? object(value.defaultModel) : undefined;
 return {
  mcpToolPolicies: readToolPolicies(value.mcpToolPolicies),
  responsibility: text(value.responsibility),
  instructions: text(value.instructions),
  capabilities: list(value.capabilities).map(raw => {
   const item = object(raw);
   const mode = text(item.credentialMode);
   return {
    kind: text(item.kind),
    name: text(item.name),
    version: text(item.version),
    digest: text(item.digest),
    assetId: text(item.assetId) || undefined,
    ...(mode === "workspace" || mode === "obo" || mode === "bot" ? { credentialMode: mode } : {}),
   };
  }),
  defaultModel: model ? { gatewayId: text(model.gatewayId), model: text(model.model) } : undefined,
  roles: strings(value.roles),
  ...(Array.isArray(value.knowledgeBaseIds) ? { knowledgeBaseIds: strings(value.knowledgeBaseIds) } : {}),
 };
}

export function mapEmployee(value: unknown, t: Translator = fallbackTranslator): Employee {
  const wire = object(value);
  const readiness = object(wire.readiness);
  const kind = text(wire.kind);
  const state = text(readiness.state);
  const lifecycle = text(wire.lifecycle);
  if (
    !["root", "professional"].includes(kind) ||
    !["active", "retired"].includes(lifecycle) ||
    !["ready", "preparing", "blocked", "unavailable"].includes(state)
  )
    throw new LocalizedError("chat.colleagueApi.employeeAPIStatusIsUnknownPleaseRefresh");
  return {
    localized: currentT => mapEmployee(value, currentT),
    id: text(wire.employeeId),
    ownerUserId: text(wire.ownerUserId),
    authoringWorkspaceId: text(wire.authoringWorkspaceId) || undefined,
    readOnly: wire.readOnly === true,
    avatarPreset: text(wire.avatarPreset) || undefined,
    agentAuthorUserId: text(wire.agentAuthorUserId) || undefined,
    shareAssetId: text(wire.shareAssetId) || undefined,
    sourceEmployeeId: text(wire.sourceEmployeeId) || undefined,
    canTrain: wire.canTrain === true,
    name: text(wire.displayName),
    kind: kind === "root" ? "root" : "specialist",
    responsibility: text(
      wire.responsibility,
      kind === "root" ? t("chat.colleagueApi.understandGoalsAndOrganizeDelivery") : t("chat.colleagueApi.theServerDoesNotProvideResponsibilities"),
    ),
    revision: number(wire.revision),
    lifecycle: lifecycle as Employee["lifecycle"],
    status:
      state === "blocked" ? "needs_capability" : (state as Employee["status"]),
    reasons: strings(readiness.reasons),
    templateId: text(wire.templateId) || undefined,
    configuration: wire.configuration ? mapConfiguration(wire.configuration) : undefined,
  };
}
function mapExperience(value: unknown, t: Translator = fallbackTranslator): Experience {
  const v = object(value);
  const state = text(v.state);
  const states: Record<string, Experience["status"]> = {
    active: "effective",
    candidate: "accumulating",
    counterexample: "counterexample",
    excluded: "excluded",
  };
  if (!states[state]) throw new LocalizedError("chat.colleagueApi.experienceAPIStatusIsUnknown");
  return {
    localized: currentT => mapExperience(value, currentT),
    id: text(v.id),
    employeeId: text(v.employeeId),
    title: text(v.title),
    content: typeof v.content === "string" ? v.content : undefined,
    revision: number(v.revision),
    kind: v.kind === "instruction" ? "instruction" : "accumulated",
    scope: text(v.projectId)
      ? t("chat.colleagueApi.project", { value1: text(v.projectId) })
      : text(v.workspaceId)
        ? t("chat.interface.workspaceId", { id: text(v.workspaceId) })
        : t("chat.colleagueApi.commonToMe"),
    executionScope: {
      workspaceId: text(v.workspaceId) || undefined,
      projectId: text(v.projectId) || undefined,
    },
    status: states[state],
    gaps: state === "candidate" ? [t("chat.colleagueApi.thereIsStillALackOfEvidence")] : [],
    evidenceRefs: strings(v.evidenceIds),
  };
}
async function rootEmployee(
  scope: ColleagueScope,
  signal?: AbortSignal,
  t: Translator = fallbackTranslator,
): Promise<string> {
  const result = await employeesList(
    { workspaceId: scope.workspaceId, kind: "root", page: 1, size: 1 },
    { signal },
  );
  const root = list(result.data)
    .map(value => mapEmployee(value, t))
    .find((employee) => employee.kind === "root");
  if (!root) throw new LocalizedError("chat.colleagueApi.myRootEmployeeHasNotBeenCreated");
  return root.id;
}
export async function listEmployeeCandidates(
  scope: ColleagueScope,
  signal: AbortSignal,
  audience?: { kind: string; id: string },
  t: Translator = fallbackTranslator,
): Promise<Employee[]> {
  return list(
    (await employeeCandidates({
      workspaceId: scope.workspaceId,
      audienceKind: audience?.kind,
      audienceId: audience?.id,
    }, { signal }))
      .data,
  ).map(value => mapEmployee(value, t));
}
export const colleagueApi: ColleagueApi = {
  ...colleagueCultivationApi,
  async definition(input, signal) {
    const response = await employeeDefinition({ workspaceId: input.workspaceId, employeeId: input.employeeId }, { signal });
    return response.data;
  },
  async save(input, t: Translator = fallbackTranslator) {
    return mapEmployee((await employeeSave({ employeeId: input.employeeId, expectedRevision: input.expectedRevision, displayName: input.displayName, configuration: input.configuration, workspaceId: input.workspaceId }, commandOptions(input.idempotencyKey))).data, t);
  },
  async copy(input, t: Translator = fallbackTranslator) {
    return mapEmployee((await employeeCopy({ sourceEmployeeId: input.sourceEmployeeId, displayName: input.displayName, workspaceId: input.workspaceId, ...(input.projectId ? { projectId: input.projectId } : {}) }, commandOptions(input.idempotencyKey))).data, t);
  },
  async share(input, t: Translator = fallbackTranslator) {
    const share = (await employeeShare({ employeeId: input.employeeId, expectedRevision: input.expectedRevision, scope: input.scope, workspaceId: input.workspaceId, ...(input.notes ? { notes: input.notes } : {}) }, commandOptions(input.idempotencyKey))).data;
    return { ...share, employee: mapEmployee(share.employee, t) };
  },
  async preview(input) {
    return (await employeeCreationPreview({ workspaceId: input.workspaceId, displayName: input.displayName, configuration: input.configuration, prompt: input.prompt })).data;
  },
  async submitFeedback(input) {
    return (await employeeFeedbackSubmit({ employeeId: input.employeeId, content: input.content, workspaceId: input.workspaceId, ...(input.workRecordId ? { workRecordId: input.workRecordId } : {}) }, commandOptions(input.idempotencyKey))).data;
  },
  async listFeedback(input, signal) {
    const response = await employeeFeedbackList({ employeeId: input.employeeId, workspaceId: input.workspaceId, page: input.page, size: input.size }, { signal });
    return { items: response.data, total: number(response.total), page: input.page, size: input.size };
  },
  async setAvatar(input) {
    await employeeSetAvatar({ employeeId: input.employeeId, expectedRevision: input.expectedRevision, avatarPreset: input.avatarPreset as Parameters<typeof employeeSetAvatar>[0]["avatarPreset"] }, commandOptions(input.idempotencyKey));
  },
  async retire(input) {
    await employeeRetire({ employeeId: input.employeeId, expectedRevision: input.expectedRevision }, commandOptions(input.idempotencyKey));
  },
  async restore(input) {
    await employeeRestore({ employeeId: input.employeeId, expectedRevision: input.expectedRevision }, commandOptions(input.idempotencyKey));
  },
  async list(input, signal, t: Translator = fallbackTranslator) {
    const response = await employeesList(
      { workspaceId: input.workspaceId, page: input.page, size: input.size, ...(input.kind ? { kind: input.kind } : {}) },
      { signal },
    );
    return {
      items: list(response.data).map(value => mapEmployee(value, t)),
      page: input.page,
      size: input.size,
      total: number(response.total),
    };
  },
  async get(input, signal, t: Translator = fallbackTranslator) {
    return mapEmployee(
      (
        await employeeGet(
          { workspaceId: input.workspaceId, employeeId: input.employeeId },
          { signal },
        )
      ).data, t
    );
  },
  async records(input, signal, t: Translator = fallbackTranslator) {
    const response = await employeeWorkRecords(
      {
        employeeId: input.employeeId,
        page: input.page,
        size: input.size,
      },
      { signal },
    );
    const unavailableSources = strings(object(response).unavailableSources);
    return {
      items: list(response.data).map(raw => mapWorkRecord(raw, t)),
      total: number(response.total),
      page: input.page,
      size: input.size,
      ...(unavailableSources.length ? { unavailableSources } : {}),
    };
  },
  async experience(input, signal, t: Translator = fallbackTranslator) {
    const response = object(
      (
        await employeeExperience(
          {
            workspaceId:
              input.scope === "workspace" || input.scope === "project"
                ? input.workspaceId
                : undefined,
            employeeId: input.employeeId,
            entryId: input.entryId,
            scope: input.scope === "all" ? undefined : input.scope,
            state: (
              {
                effective: "active",
                accumulating: "candidate",
                counterexample: "counterexample",
                excluded: "excluded",
              } as Record<string, string>
            )[input.status],
            cursor: input.cursor,
            size: input.size,
          },
          { signal },
        )
      ).data,
    );
    const unavailableSources = strings(response.unavailableSources);
    return {
      items: list(response.items).map(value => mapExperience(value, t)),
      nextCursor: text(response.nextCursor),
      ...(unavailableSources.length ? { unavailableSources } : {}),
    };
  },
  async history(input, signal, t: Translator = fallbackTranslator) {
    const [history, evidence] = await Promise.all([
      employeeExperienceHistory({employeeId: input.employeeId, entryId: input.entryId, cursor: input.cursor, size: 20}, {signal}),
      employeeLearningEvidence({employeeId:input.employeeId},{signal}),
    ]);
    return {
      items: history.data.items.map(item => ({revision:item.revision,title:item.event,content:item.content ?? undefined,evidenceRefs:[]})),
      nextCursor: history.data.nextCursor,
      currentSources: evidence.data.filter(item => item.employeeId===input.employeeId && (input.evidenceRefs ?? []).includes(item.id)).map(item => mapWorkRecord({...item.source,evidenceId:item.id,workId:item.workId,outcome:item.outcome,updatedAt:item.capturedAt},t)),
    };
  },
  async correct(input, t: Translator = fallbackTranslator) {
    return mapExperience(
      (
        await employeeCorrectExperience(
          {
            employeeId: input.employeeId,
            entryId: input.entryId,
            title: input.title ?? "",
            content: input.content,
            expectedRevision: input.expectedRevision,
            ...input.executionScope,
          },
          commandOptions(input.idempotencyKey),
        )
      ).data, t
    );
  },
  async exclude(input, t: Translator = fallbackTranslator) {
    return mapExperience(
      (
        await employeeExcludeExperience(
          {
            employeeId: input.employeeId,
            entryId: input.entryId,
            expectedRevision: input.expectedRevision,
            ...input.executionScope,
          },
          commandOptions(input.idempotencyKey),
        )
      ).data, t
    );
  },
  async form(input, t: Translator = fallbackTranslator) {
    const employeeId = input.employeeId ?? (await rootEmployee(input));
    return mapFormation(
      (
        await employeeForm(
          {
            employeeId,
            workspaceId: input.workspaceId,
            name: input.goal,
            intent: input.goal,
            requireConfirmation: input.requireConfirmation,
            training: input.training,
            expectedEmployeeRevision: input.expectedEmployeeRevision,
            experienceRefs: input.experienceRefs,
          },
          commandOptions(input.idempotencyKey),
        )
      ).data,
      input.workspaceId, t
    );
  },
  async formationSources(input, signal) {
    const result = object((await employeeFormationSources({ workspaceId: input.workspaceId, page: input.page, size: input.size }, { signal })).data);
    return { items: list(result.items).map(mapFormationSource), page: number(result.page), size: number(result.size), total: number(result.total) };
  },
  async formations(input, signal, t: Translator = fallbackTranslator) {
    const employeeId = input.employeeId ?? await rootEmployee(input, signal);
    const result = object((await employeeFormationList({ employeeId, workspaceId: input.workspaceId, page: input.page, size: input.size }, { signal })).data);
    return { items: list(result.items).map(value => mapFormation(value, input.workspaceId, t)), page: number(result.page), size: number(result.size), total: number(result.total) };
  },
  async confirmFormation(input, t: Translator = fallbackTranslator) {
    const employeeId = input.employeeId ?? await rootEmployee(input);
    const result = await employeeFormationConfirm({ employeeId, operationId: input.operationId, expectedRevision: input.expectedRevision }, commandOptions(input.idempotencyKey));
    return mapFormation(result.data, input.workspaceId, t);
  },
  async learning(input, signal, t: Translator = fallbackTranslator) {
    const employeeId = input.employeeId ?? (await rootEmployee(input, signal));
    return mapFormation(
      (
        await employeeFormationGet(
          { employeeId, operationId: input.operationId },
          { signal },
        )
      ).data,
      input.workspaceId, t
    );
  },
  async retry(input, t: Translator = fallbackTranslator) {
    const employeeId = input.employeeId ?? (await rootEmployee(input));
    return mapFormation(
      (
        await employeeFormationRetry(
          {
            employeeId,
            operationId: input.operationId,
            expectedRevision: input.expectedRevision,
          },
          commandOptions(input.idempotencyKey),
        )
      ).data,
      input.workspaceId, t
    );
  },
  async hire(input, t: Translator = fallbackTranslator) {
    const result = await employeeHire({ templateId: input.templateId, displayName: input.name, workspaceId: input.workspaceId }, commandOptions(input.idempotencyKey));
    return { employee: mapEmployee(result.data, t) };
  },
};
