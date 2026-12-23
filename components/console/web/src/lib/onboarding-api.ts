import { requestHTTP } from "./http-api";
import type { OnboardingRequirements } from "../api/generated/models";
import { getOnboardingState, onboardingKey, type OnboardingState } from "./auth-api";
export { getOnboardingState, onboardingKey, type OnboardingState };

export type OnboardingAction = "complete-setup" | "complete-tour" | "dismiss-tour";
export async function getOnboardingRequirements(): Promise<OnboardingRequirements> {
  const requirements = await requestHTTP<OnboardingRequirements>("account.onboarding.requirements", {});
  // 缺字段或旧服务不能被当成明确禁用；只有服务端返回 false 才跳过 Embedding。
  if (typeof requirements?.embeddingRequired !== "boolean") throw new Error("onboarding_requirements_unavailable");
  return requirements;
}
export const saveOnboardingState = (action: OnboardingAction, expectedRevision: number) =>
  requestHTTP<OnboardingState>("account.onboarding.save", { action, expectedRevision });
export const getHiddenOnboardingConnectors = (workspaceId: string) =>
  requestHTTP<{ ids: string[] }>("account.onboarding.hiddenConnectors", { workspaceId });
