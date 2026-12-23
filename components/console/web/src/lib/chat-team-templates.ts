import { fallbackTranslator } from "./i18n";
import { translate, type Translator } from "./i18n";
import { LocalizedError } from "./i18n-errors";
import { readFusionManagedRole } from "../pages/fusion-managed-role-schema";
import type {
  MarketplaceAsset,
  RoleAgentConversationState,
  RoleAgentRecommendation,
  RoleAgentSession,
} from "./types";

export type ChatTeamTemplateID =
  | "feature-development"
  | "defect-repair"
  | "code-review"
  | "research-analysis";

interface ChatTeamTemplateRole {
  id: string;
  label: string;
  /** 仅供缺少角色字段的旧定义过渡使用。 */
  identities: readonly string[];
  reason: string;
}

interface ChatTeamTemplate {
  id: ChatTeamTemplateID;
  label: string;
  description: string;
  roles: readonly ChatTeamTemplateRole[];
}

export interface AvailableChatTeamMember {
  status: "available";
  role: ChatTeamTemplateRole;
  assetId: string;
  releaseVersion: string;
  displayName: string;
}

interface UnavailableChatTeamMember {
  status: "unavailable";
  role: ChatTeamTemplateRole;
  reason: "no_matching_available_managed_role";
}

interface ChatTeamCandidateChoice {
  status: "choice_required";
  role: ChatTeamTemplateRole;
  candidates: AvailableChatTeamMember[];
}

type ChatTeamTemplateMember =
  | AvailableChatTeamMember
  | UnavailableChatTeamMember
  | ChatTeamCandidateChoice;

export interface ChatTeamTemplateResolution {
  template: ChatTeamTemplate;
  members: readonly ChatTeamTemplateMember[];
  candidates: Readonly<Record<string, AvailableChatTeamMember[]>>;
}

const roles = (t: Translator = fallbackTranslator) => ({
  architect: {
    id: "architect",
    label: t("chat.chatTeamTemplates.architect"),
    identities: ["architect", "fusion-architect"],
    reason: t("chat.chatTeamTemplates.responsibleForClarifyingBoundariesDesigningImplementationPaths"),
  },
  developer: {
    id: "developer",
    label: t("chat.chatTeamTemplates.developmentEngineer"),
    identities: ["developer", "fusion-developer"],
    reason: t("chat.chatTeamTemplates.responsibleForImplementingChangesAndReportingReviewable"),
  },
  reviewer: {
    id: "reviewer",
    label: t("chat.chatTeamTemplates.codeReviewer"),
    identities: ["reviewer", "code-reviewer", "fusion-code-reviewer"],
    reason: t("chat.chatTeamTemplates.responsibleForIndependentReviewForRiskCorrectness"),
  },
  tester: {
    id: "tester",
    label: t("chat.chatTeamTemplates.testEngineer"),
    identities: ["tester", "qa-engineer", "fusion-qa-engineer"],
    reason: t("chat.chatTeamTemplates.responsibleForDevelopingRegressionScopePerformingValidation"),
  },
  investigator: {
    id: "investigator",
    label: t("chat.chatTeamTemplates.troubleshootingEngineer"),
    identities: ["investigator", "debugger", "incident-investigator"],
    reason: t("chat.chatTeamTemplates.responsibleForTracingTheActualCallChain"),
  },
  researcher: {
    id: "researcher",
    label: t("chat.chatTeamTemplates.researchAnalyst"),
    identities: ["researcher", "analyst", "research-analyst"],
    reason: t("chat.chatTeamTemplates.responsibleForGatheringSourcesComparingOptionsAnd"),
  },
} as const satisfies Record<string, ChatTeamTemplateRole>);

const CHAT_TEAM_TEMPLATES = (t: Translator = fallbackTranslator): readonly ChatTeamTemplate[] => ([
  {
    id: "feature-development",
    label: t("chat.chatTeamTemplates.featureDevelopment"),
    description: t("chat.chatTeamTemplates.designImplementReviewAndValidateAClear"),
    roles: [roles(t).architect, roles(t).developer, roles(t).reviewer, roles(t).tester],
  },
  {
    id: "defect-repair",
    label: t("chat.chatTeamTemplates.bugFixes"),
    description: t("chat.chatTeamTemplates.confirmTheRootCauseFirstThenComplete"),
    roles: [roles(t).investigator, roles(t).developer, roles(t).tester],
  },
  {
    id: "code-review",
    label: t("chat.chatTeamTemplates.codeReview"),
    description: t("chat.chatTeamTemplates.examineChangesForRisksAndOtasksFrom"),
    roles: [roles(t).reviewer],
  },
  {
    id: "research-analysis",
    label: t("chat.chatTeamTemplates.researchAndAnalysis"),
    description: t("chat.chatTeamTemplates.collectTrustedSourcesCompareOptionsAndOutput"),
    roles: [roles(t).researcher, roles(t).reviewer],
  },
] as const);

export function chatTeamCandidateKey(member: Pick<AvailableChatTeamMember, "assetId">): string {
  return member.assetId;
}

export function resolveChatTeamTemplate(
  templateID: ChatTeamTemplateID,
  assets: readonly MarketplaceAsset[],
  choices: Readonly<Record<string, string>> = {}, t: Translator = fallbackTranslator
): ChatTeamTemplateResolution {
  const template = CHAT_TEAM_TEMPLATES(t).find((item) => item.id === templateID);
  if (!template) throw new LocalizedError("chat.chatTeamTemplates.unknownCollaborationTemplate", { value1: templateID });
  const candidates: Record<string, AvailableChatTeamMember[]> = {};
  const members = template.roles.map((role): ChatTeamTemplateMember => {
    const matches = [...new Map(assets.filter(candidate => isMatchingSavedManagedRole(candidate, role))
      .map(asset => [asset.id, asset])).values()]
      .map((asset): AvailableChatTeamMember => ({ status: "available", role, assetId: asset.id, releaseVersion: asset.latestVersion!, displayName: asset.displayName }))
      .sort((a, b) => a.displayName.localeCompare(b.displayName) || a.assetId.localeCompare(b.assetId));
    candidates[role.id] = matches;
    if (!matches.length) return { status: "unavailable", role, reason: "no_matching_available_managed_role" };
    const choice = choices[role.id];
    const chosen = matches.find(member => chatTeamCandidateKey(member) === choice || choice?.startsWith(`${member.assetId}@`));
    if (chosen) return chosen;
    // 选择过的资源消失时必须重新选择，不能悄悄换成另一个身份。
    if (matches.length === 1 && choices[role.id] === undefined) return matches[0];
    return { status: "choice_required", role, candidates: matches };
  });
  return { template, members, candidates };
}

function isMatchingSavedManagedRole(asset: MarketplaceAsset, role: ChatTeamTemplateRole): boolean {
  if (asset.kind !== "agent" || asset.status !== "active" || !asset.latestVersion) return false;
  const release = asset.releases.find(item => item.version === asset.latestVersion);
  const managed = readFusionManagedRole(release?.content);
  if (!managed) return false;
  // 角色匹配与运行绑定使用同一保存快照；未完成草稿不覆盖当前可运行身份。
  if (managed.roles !== undefined) return managed.roles.some(id => id === role.id);
  return role.identities.includes(asset.name);
}

/** 同一资源快照可承担多个角色，实际仅加入一个成员并保留全部分工。 */
export function coalesceChatTeamMembers(members: readonly AvailableChatTeamMember[]): AvailableChatTeamMember[] {
  const grouped = new Map<string, AvailableChatTeamMember>();
  for (const member of members) {
    const key = memberKey(member);
    const previous = grouped.get(key);
    grouped.set(key, previous ? { ...previous, role: { ...previous.role, reason: `${previous.role.reason}\n${member.role.reason}` } } : member);
  }
  return [...grouped.values()];
}

export interface ChatTeamStartAPI {
  recommend(
    assetId: string,
    releaseVersion: string,
    reason: string,
    idempotencyKey: string,
  ): Promise<RoleAgentRecommendation>;
  decide(
    recommendation: RoleAgentRecommendation,
  ): Promise<{ recommendation: RoleAgentRecommendation; session?: RoleAgentSession }>;
  getState(): Promise<RoleAgentConversationState>;
  newIdempotencyKey(): string;
}

interface ChatTeamStartAttempt {
  idempotencyKey: string;
  recommendation?: RoleAgentRecommendation;
  confirmed?: RoleAgentSession;
}

export interface ChatTeamStartState {
  attempts: Map<string, ChatTeamStartAttempt>;
}

export function createChatTeamStartState(): ChatTeamStartState {
  return { attempts: new Map() };
}

export interface ChatTeamStartResult {
  canSend: boolean;
  confirmed: readonly RoleAgentSession[];
  pending: readonly AvailableChatTeamMember[];
  failed: readonly AvailableChatTeamMember[];
}

/**
 * Starts only members explicitly selected by the user. It is intentionally
 * separate from chat.send: a failed recommendation or confirmation leaves the
 * message unsent and preserves completed members for a later retry.
 */
export async function createChatTeamStart(
  selection: readonly AvailableChatTeamMember[],
  state: ChatTeamStartState,
  api: ChatTeamStartAPI,
): Promise<ChatTeamStartResult> {
  const selected = coalesceChatTeamMembers(selection);
  const failed: AvailableChatTeamMember[] = [];
  const pending: AvailableChatTeamMember[] = [];

  for (const member of selected) {
    const key = memberKey(member);
    const attempt = state.attempts.get(key) ?? { idempotencyKey: api.newIdempotencyKey() };
    state.attempts.set(key, attempt);
    if (attempt.confirmed) {
      // A prior successful attempt is only reusable while the authoritative
      // conversation state still contains the same live session.
      try {
        const latest = await api.getState();
        const session = latest.sessions.find((item) => item.id === attempt.confirmed?.id);
        if (session && session.recommendationId === attempt.recommendation?.id && session.status !== "left") {
          attempt.confirmed = session;
          continue;
        }
      } catch {
        // Do not assume a locally cached session remains joined when the
        // state request is unavailable; block sending until it can be checked.
      }
      attempt.confirmed = undefined;
    }
    if (!attempt.recommendation) {
      try {
        attempt.recommendation = await api.recommend(
          member.assetId,
          member.releaseVersion,
          member.role.reason,
          attempt.idempotencyKey,
        );
      } catch {
        failed.push(member);
        continue;
      }
    }
    pending.push(member);
  }

  for (const member of pending) {
    const attempt = state.attempts.get(memberKey(member));
    if (!attempt?.recommendation || attempt.confirmed) continue;
    try {
      const response = await api.decide(attempt.recommendation);
      if (
        response.recommendation.status !== "confirmed" ||
        !response.session ||
        response.session.status === "left" ||
        response.session.recommendationId !== attempt.recommendation.id
      ) throw new LocalizedError("chat.chatTeamTemplates.roleMembershipConfirmationDidNotReturnA");
      attempt.recommendation = response.recommendation;
      attempt.confirmed = response.session;
    } catch {
      // Confirmation might have reached the service just before a network
      // failure. Read authoritative state before keeping it pending.
      try {
        const latest = await api.getState();
        const recommendation = latest.recommendations.find(
          (item) => item.id === attempt.recommendation?.id,
        );
        const session = latest.sessions.find(
          (item) => item.recommendationId === attempt.recommendation?.id && item.status !== "left",
        );
        if (recommendation?.status === "confirmed" && session) {
          attempt.recommendation = recommendation;
          attempt.confirmed = session;
          continue;
        }
      } catch {
        // Keep the original recommendation and revision for a safe retry.
      }
      failed.push(member);
    }
  }

  const confirmed = selected.flatMap((member) => {
    const session = state.attempts.get(memberKey(member))?.confirmed;
    return session ? [session] : [];
  });
  const unresolved = selected.filter((member) => !state.attempts.get(memberKey(member))?.confirmed);
  return { canSend: unresolved.length === 0, confirmed, pending: unresolved, failed };
}

function memberKey(member: AvailableChatTeamMember): string {
  return `${member.assetId}\u0000${member.releaseVersion}`;
}
