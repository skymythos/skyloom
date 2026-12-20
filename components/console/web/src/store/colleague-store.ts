import type { MemoryPage } from "../lib/types";
import type { EmployeeConfiguration, EmployeeCreationPreview } from "../api/generated/models";
import type { EmployeeCultivationApi } from "../lib/employee-cultivation";
import type { EmployeeSourceChat } from "../components/employee/employee-source-chat-link";
export type { EmployeeConfiguration, EmployeeCreationPreview };
import { formatTranslatedError } from "../lib/i18n-errors";
import { fallbackTranslator, type Translator } from "../lib/i18n";
/** 员工页面只消费授权投影；后端 receipt 才能确认员工和形成成果。 */
export interface Employee {
  ownerUserId?: string;
  authoringWorkspaceId?: string;
  readOnly?: boolean;
  localized?: (t: Translator) => Partial<Employee>;
  id: string;
  name: string;
  kind: "root" | "specialist";
  avatarPreset?: string;
  agentAuthorUserId?: string;
  shareAssetId?: string;
  sourceEmployeeId?: string;
  canTrain?: boolean;
  responsibility: string;
  revision: number;
  lifecycle: "active" | "retired";
  status: "ready" | "preparing" | "needs_capability" | "unavailable";
  reasons: string[];
  configuration?: EmployeeConfiguration;
  templateId?: string;
}
export interface EmployeeDefinition {
 employeeId: string;
 displayName: string;
 configuration: EmployeeConfiguration;
}
interface EmployeeShareResult {
  employee: Employee;
  assetId: string;
  releaseId: string;
  version: string;
}
export interface EmployeeFeedback {
  id: string;
  employeeId: string;
  sourceEmployeeId?: string;
  authorUserId: string;
  workspaceId?: string;
  content: string;
  workRecordId?: string;
  createdAt: string;
}
export interface Experience {
  localized?: (t: Translator) => Partial<Experience>;
  id: string;
  employeeId: string;
  title: string;
  content?: string;
  revision: number;
  kind: "instruction" | "accumulated";
  scope: string;
  status: "effective" | "accumulating" | "counterexample" | "excluded";
  executionScope?: { workspaceId?: string; projectId?: string };
  gaps: string[];
  evidenceRefs: string[];
  skillRelease?: { assetId: string; version: string };
}
export interface EmployeeWorkRecord {
  localized?: (t: Translator) => Partial<EmployeeWorkRecord>;
  id: string;
  evidenceId?: string;
  goal: string;
  status: string;
  contribution: string;
  deliveredAt?: string;
  href?: string;
  details: string[];
  taskHref?: string;
  sourceChat?: EmployeeSourceChat;
}
export interface LearningOperation {
  training?: boolean;
  localized?: (t: Translator) => Partial<LearningOperation>;
  id: string;
  employeeId?: string;
  revision: number;
  goal: string;
  stage: string;
  stageCode?: string;
  status:
    | "pending"
    | "running"
    | "waiting_source"
    | "needs_validation"
    | "awaiting_confirmation"
    | "partial"
    | "completed"
    | "failed";
  coverage: string;
  phase?: "analysis" | "creation";
  plan?: {
    name: string;
    responsibility: string;
    skills: Array<{ name: string; description: string; sourceKeys: string[] }>;
  };
  sourceDetails?: FormationSource[];
  sources?: Array<{ label: string; href: string }>;
  errors: string[];
  outputs: Array<{
    kind: "skill" | "role" | "employee";
    label: string;
    href?: string;
  }>;
  retryable: boolean;
}
export interface FormationSource {
  employeeId: string;
  entryId: string;
  revision: number;
  employeeName: string;
  title: string;
  content: string;
  kind: "instruction" | "method";
  state: "active" | "candidate" | "counterexample" | "excluded";
  workspaceId?: string;
  projectId?: string;
  evidenceIds: string[];
  available: boolean;
  unavailableReason?: string;
}
export interface EvidenceVersion {
  localized?: (t: Translator) => Partial<EvidenceVersion>;
  revision: number;
  title: string;
  content?: string;
  evidenceRefs: string[];
  evidenceLinks?: Array<{ label: string; href: string }>;
  workRecords?: EmployeeWorkRecord[];
  reason?: string;
}
export interface Page<T> {
  items: T[];
  page: number;
  size: number;
  total: number;
  unavailableSources?: string[];
}
export interface ColleagueScope {
  ownerId: string;
  workspaceId: string;
}
export interface ColleagueApi extends EmployeeCultivationApi {
  definition?(input: ColleagueScope & { employeeId: string }, signal: AbortSignal): Promise<EmployeeDefinition>;
  save(input: ColleagueScope & { employeeId?: string; expectedRevision: number; displayName: string; configuration: EmployeeConfiguration; idempotencyKey: string }): Promise<Employee>;
  copy?(input: ColleagueScope & { sourceEmployeeId: string; displayName: string; projectId?: string; idempotencyKey: string }): Promise<Employee>;
  share?(input: ColleagueScope & { employeeId: string; expectedRevision: number; scope: "workspace" | "public"; notes?: string; idempotencyKey: string }): Promise<EmployeeShareResult>;
  preview?(input: { workspaceId: string; displayName: string; configuration: EmployeeConfiguration; prompt: string }): Promise<EmployeeCreationPreview>;
  submitFeedback?(input: ColleagueScope & { employeeId: string; content: string; workRecordId?: string; idempotencyKey: string }): Promise<EmployeeFeedback>;
  listFeedback?(input: ColleagueScope & { employeeId: string; page: number; size: number }, signal: AbortSignal): Promise<Page<EmployeeFeedback>>;
  setAvatar?(input: { employeeId: string; expectedRevision: number; avatarPreset: string; idempotencyKey: string }): Promise<void>;
  retire(input: { employeeId: string; expectedRevision: number; idempotencyKey: string }): Promise<void>;
  restore(input: { employeeId: string; expectedRevision: number; idempotencyKey: string }): Promise<void>;
  list(
    input: ColleagueScope & { page: number; size: number; kind?: "root" | "professional" },
    signal: AbortSignal,
  ): Promise<Page<Employee>>;
  get(
    input: ColleagueScope & { employeeId: string },
    signal: AbortSignal,
  ): Promise<Employee>;
  records(
    input: ColleagueScope & { employeeId: string; page: number; size: number },
    signal: AbortSignal,
  ): Promise<Page<EmployeeWorkRecord>>;
  experience(
    input: ColleagueScope & {
      employeeId: string;
      cursor?: string;
      entryId?: string;
      size: number;
      scope: string;
      status: string;
    },
    signal: AbortSignal,
  ): Promise<MemoryPage<Experience>>;
  history(
    input: ColleagueScope & { employeeId: string; entryId: string; cursor?: string; evidenceRefs?: string[] },
    signal: AbortSignal,
  ): Promise<MemoryPage<EvidenceVersion> & { currentSources: EmployeeWorkRecord[] }>;
  correct(
    input: ColleagueScope & {
      employeeId: string;
      entryId: string;
      expectedRevision: number;
      content: string;
      title?: string;
      executionScope?: { workspaceId?: string; projectId?: string };
      scope: string;
      idempotencyKey: string;
    },
  ): Promise<Experience>;
  exclude(
    input: ColleagueScope & {
      employeeId: string;
      entryId: string;
      executionScope?: { workspaceId?: string; projectId?: string };
      expectedRevision: number;
      idempotencyKey: string;
    },
  ): Promise<Experience>;
  form(
    input: ColleagueScope & {
      goal: string;
      employeeId?: string;
      idempotencyKey: string;
      requireConfirmation?: boolean;
      training?: boolean;
      expectedEmployeeRevision?: number;
      experienceRefs?: Pick<FormationSource, "employeeId" | "entryId" | "revision">[];
    },
  ): Promise<LearningOperation>;
  formationSources?(
    input: ColleagueScope & { page: number; size: number },
    signal: AbortSignal,
  ): Promise<Page<FormationSource>>;
  formations?(
    input: ColleagueScope & { employeeId?: string; page: number; size: number },
    signal: AbortSignal,
  ): Promise<Page<LearningOperation>>;
  confirmFormation?(
    input: ColleagueScope & { employeeId?: string; operationId: string; expectedRevision: number; idempotencyKey: string },
  ): Promise<LearningOperation>;
  learning(
    input: ColleagueScope & { operationId: string; employeeId?: string },
    signal: AbortSignal,
  ): Promise<LearningOperation>;
  retry(
    input: ColleagueScope & {
      operationId: string;
      employeeId?: string;
      expectedRevision: number;
      idempotencyKey: string;
    },
  ): Promise<LearningOperation>;
  hire(
    input: ColleagueScope & {
      templateId: string;
      name?: string;
      idempotencyKey: string;
    },
  ): Promise<{ employee: Employee; operation?: LearningOperation }>;
}
export const colleagueQueryKey = (scope: ColleagueScope, ...parts: unknown[]) =>
  ["colleagues", scope.ownerId, scope.workspaceId, ...parts] as const;
export function colleagueFailure(error: unknown, t: Translator = fallbackTranslator): string {
  if (
    typeof error === "object" &&
    error !== null &&
    "status" in error &&
    error.status === 409 &&
    (!("code" in error) || typeof error.code !== "string" || /revision|conflict/.test(error.code))
  )
    return t("chat.colleagueStore.thisRecordHasBeenUpdatedYourInput");
  return formatTranslatedError(t, error, "chat.colleagueStore.failedToReadPleaseTryAgain");
}
