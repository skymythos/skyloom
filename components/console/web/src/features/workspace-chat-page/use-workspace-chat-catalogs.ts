import { useMemo } from "react";
import { useConsoleStateQuery as useQuery } from "../../components/console-state-provider";
import type { ChatAgentMention, ChatSkillReference } from "../../components/chat-prompt-input";
import { useI18n } from "../../components/use-i18n";
import { listEmployeeCandidates } from "../../lib/colleague-api";
import { listCapabilities, listMarketplaceAssets } from "../../lib/http-api";
import { marketplaceSkillCandidate } from "../../lib/marketplace-skill-candidate";
import { platformAssistantMention } from "../../lib/platform-assistant-employee";
import { useSkybotCapabilities } from "../../lib/skybot-capabilities-api";
import type { Capability } from "../../lib/types";
import { colleagueQueryKey, type ColleagueScope } from "../../store/colleague-store";

const emptySkills: Capability[] = [];

export function useWorkspaceChatCatalogs({
  workspaceId,
  userId,
  identitySuccess,
  identityError,
  capabilitySelection,
  catalogDemandActive,
  skillReferences,
  hasSkillMessages,
  selectedMention,
  hasAgentMessages,
  employeeScope,
}: {
  workspaceId: string;
  userId?: string;
  identitySuccess: boolean;
  identityError: boolean;
  capabilitySelection: boolean;
  catalogDemandActive: boolean;
  skillReferences: ChatSkillReference[];
  hasSkillMessages: boolean;
  selectedMention?: ChatAgentMention;
  hasAgentMessages: boolean;
  employeeScope: ColleagueScope;
}) {
  const { t } = useI18n();
  const skillQueryEnabled = Boolean(workspaceId && capabilitySelection && (catalogDemandActive || skillReferences.length > 0 || hasSkillMessages));
  const publishedSkills = useQuery({
    queryKey: ["capabilities", workspaceId, "skill"],
    queryFn: () => listCapabilities({ workspaceId, kind: "skill" }),
    enabled: skillQueryEnabled,
    staleTime: 60_000,
  });
  const marketplaceSkills = useQuery({
    queryKey: ["skybot-marketplace-skills", workspaceId, userId],
    queryFn: async () => {
      const lists = await Promise.all(
        (["workspace", "public"] as const).map((scope) => listMarketplaceAssets({ kind: "skill", scope, workspaceId })),
      );
      return lists.flatMap((items) => items.flatMap(marketplaceSkillCandidate));
    },
    enabled: Boolean(userId) && skillQueryEnabled,
    retry: false,
    staleTime: 60_000,
  });
  const skillOptions = useMemo(
    () => [...new Map([...(publishedSkills.data ?? []), ...(marketplaceSkills.data ?? [])].map((skill) => [skill.id, skill])).values()],
    [marketplaceSkills.data, publishedSkills.data],
  );
  const installedCapabilities = useSkybotCapabilities(workspaceId, {
    enabled: Boolean(userId) && skillQueryEnabled,
  });
  const composerSkillOptions = useMemo(() => {
    if (!installedCapabilities.isSuccess) return emptySkills;
    const enabledSkillIds = new Set(
      installedCapabilities.data.items
        .filter((item) => item.kind === "skill" && item.enabled)
        .map((item) => item.id),
    );
    return skillOptions.filter((skill) => enabledSkillIds.has(skill.id));
  }, [installedCapabilities.isSuccess, installedCapabilities.data, skillOptions]);
  const enabledSkybotMCPIds = useMemo<ReadonlySet<string>>(() => {
    if (!installedCapabilities.isSuccess) return new Set<string>();
    return new Set(
      installedCapabilities.data.items
        .filter((item) => item.kind === "mcp" && item.enabled)
        .map((item) => item.id),
    );
  }, [installedCapabilities.isSuccess, installedCapabilities.data]);
  const skybotCapabilitiesLoading = installedCapabilities.isPending && installedCapabilities.fetchStatus === "fetching";

  const publishedAgents = useQuery({
    queryKey: ["chat-mention-agents", workspaceId],
    queryFn: async () => {
      const lists = await Promise.all(
        (["workspace", "public"] as const).map((scope) => listMarketplaceAssets({ scope, workspaceId, kind: "agent" })),
      );
      return [...new Map(lists.flatMap((items) => items ?? []).map((agent) => [agent.id, agent])).values()];
    },
    enabled: Boolean(workspaceId && capabilitySelection && (catalogDemandActive || Boolean(selectedMention) || hasAgentMessages)),
    staleTime: 60_000,
    retry: false,
  });
  const employeeCandidates = useQuery({
    queryKey: colleagueQueryKey(employeeScope, "chat-candidates"),
    queryFn: ({ signal }) => listEmployeeCandidates(employeeScope, signal),
    enabled: Boolean(workspaceId && capabilitySelection && identitySuccess && !identityError),
    retry: false,
    staleTime: 60_000,
  });
  const mentionAgents = useMemo<ChatAgentMention[]>(() => {
    const employees = identitySuccess && employeeCandidates.isSuccess ? employeeCandidates.data : [];
    const hiredAssets = new Set(employees.flatMap((employee) => [employee.templateId, employee.shareAssetId]).filter(Boolean));
    return [
      platformAssistantMention(t),
      ...employees.map((employee) => ({
        employeeId: employee.id,
        agentAssetId: employee.templateId ?? employee.shareAssetId ?? "",
        releaseVersion: "",
        displayName: employee.name,
        description: employee.responsibility,
        avatarPreset: employee.avatarPreset,
        scope: t("employee.catalog.alreadyHired"),
      })),
      ...(publishedAgents.isSuccess ? publishedAgents.data : []).flatMap((agent) => {
        if (agent.status !== "active" || !agent.latestVersion || hiredAssets.has(agent.id)) return [];
        const release = agent.releases.find((item) => item.version === agent.latestVersion);
        if (!release) return [];
        const content = release.content as { agentKind?: unknown; description?: unknown; avatarPreset?: unknown } | undefined;
        if (content?.agentKind !== "fusion_managed_role") return [];
        return [{
          agentAssetId: agent.id,
          releaseVersion: release.version,
          displayName: agent.displayName || agent.name,
          description: typeof content?.description === "string" ? content.description : "",
          avatarPreset: typeof content?.avatarPreset === "string" ? content.avatarPreset : undefined,
          visibility: agent.scope,
          scope: agent.scope === "workspace" ? t("chat.interface.workspace") : t("chat.workspaceChatPage.public"),
        }];
      }),
    ];
  }, [identitySuccess, employeeCandidates.data, employeeCandidates.isSuccess, publishedAgents.data, publishedAgents.isSuccess, t]);

  return {
    publishedSkills,
    marketplaceSkills,
    skillOptions,
    composerSkillOptions,
    enabledSkybotMCPIds,
    skybotCapabilitiesLoading,
    publishedAgents,
    employeeCandidates,
    mentionAgents,
  };
}
