import { useEffect, useLayoutEffect, useMemo, useState } from "react";
import { useI18n } from "../../components/use-i18n";
import { agentMentionToken } from "../../lib/prompt-agent-mention";
import type { Capability } from "../../lib/types";
import {
  descriptionFor,
  maximumSkillReferences,
  type ChatAgentMention,
  type ChatCapabilityCandidate,
  type ChatSkillReference,
  type MentionCandidate,
  mentionContext,
  savedSkillContent,
  type SlashCandidate,
  slashContext,
} from "./types";

interface CandidateStateInput {
  value: string;
  caret: number;
  isComposing: boolean;
  composingCurrent: boolean;
  catalogSelection: boolean;
  disabled: boolean;
  canClean: boolean;
  loading: boolean;
  failed: boolean;
  skills: Capability[];
  skillsDisabled: boolean;
  skillReferences: ChatSkillReference[];
  capabilityCandidates: ChatCapabilityCandidate[];
  agents: ChatAgentMention[];
  mention?: ChatAgentMention;
  hasSelectMention: boolean;
  hasCatalogOpenChange: boolean;
  prediction?: string;
  onCatalogOpenChange?: (open: boolean) => void;
  popupId: string;
}

/**
 * Derives slash-command, mention, and picker candidate lists plus active selection state.
 */
export function useChatPromptCandidates(input: CandidateStateInput) {
  const {
    value,
    caret,
    isComposing,
    composingCurrent,
    catalogSelection,
    disabled,
    canClean,
    loading,
    failed,
    skills,
    skillsDisabled,
    skillReferences,
    capabilityCandidates,
    agents,
    mention,
    hasSelectMention,
    hasCatalogOpenChange,
    prediction,
    onCatalogOpenChange,
    popupId,
  } = input;

  const { t } = useI18n();
  const [activeCandidateId, setActiveCandidateId] = useState("");
  const [activeDescendant, setActiveDescendant] = useState<string>();
  const [dismissed, setDismissed] = useState(false);
  const [skillPickerOpen, setSkillPickerOpen] = useState(false);
  const [pickerCategory, setPickerCategory] = useState<"skill" | "mcp" | "agent" | null>(null);
  const [skillQuery, setSkillQuery] = useState("");
  const [activePickerCandidateId, setActivePickerCandidateId] = useState("");

  const context = catalogSelection && !composingCurrent ? slashContext(value, caret) : undefined;
  const selectedMentionToken = mention && agentMentionToken(value, mention);
  const mentionSearch =
    catalogSelection &&
    !composingCurrent &&
    !(selectedMentionToken && caret > selectedMentionToken.start && caret <= selectedMentionToken.end)
      ? mentionContext(value, caret)
      : undefined;

  const skillCandidates = useMemo(() => {
    const selected = new Set(skillReferences.map((reference) => reference.capabilityId));
    const items: Extract<SlashCandidate, { kind: "skill" }>[] = [];
    for (const skill of skills) {
      const label = skill.draft?.displayName || skill.displayName || skill.name;
      const scope = t(skill.scope === "public" ? "catalog.marketplacePage.public" : "catalog.marketplacePage.workspace");
      const release = savedSkillContent(skill);
      if (!release) {
        const unavailableDescription = t("chat.chatPromptInput.skillReleaseUnavailable");
        items.push({
          kind: "skill",
          id: `${skill.id}:unavailable`,
          label,
          description: unavailableDescription,
          scope,
          searchText: `Skill ${skill.name} ${label} ${unavailableDescription}`,
          selected: false,
          reference: { capabilityId: skill.id, releaseVersion: "" },
          disabled: true,
        });
        continue;
      }
      const description = descriptionFor(release.manifest.raw, skill.owner);
      items.push({
        kind: "skill",
        id: `${skill.id}:${release.version}`,
        label,
        description,
        scope,
        searchText: `Skill ${skill.name} ${label} ${description}`,
        selected: selected.has(skill.id),
        reference: { capabilityId: skill.id, releaseVersion: release.version },
        disabled: skillsDisabled || (skillReferences.length >= maximumSkillReferences && !selected.has(skill.id)),
      });
    }
    return items;
  }, [skillReferences, skills, skillsDisabled, t]);

  const candidates = useMemo(() => {
    if (!context) return [];
    const query = context.query.trim().toLocaleLowerCase();
    const matches = (text: string) => !query || text.toLocaleLowerCase().includes(query);
    const items: SlashCandidate[] = [];
    if (
      canClean &&
      !context.skillAlias &&
      !context.mcpAlias &&
      value.trim() === `/${context.query.trim()}` &&
      matches(t("chat.chatPromptInput.cleanClearCurrentContext"))
    ) {
      items.push({
        kind: "clean",
        id: "clean",
        label: "/clean",
        description: t("chat.chatPromptInput.cleanUpTheCurrentContextExecuteAfter"),
      });
    }
    for (const candidate of [...skillCandidates, ...capabilityCandidates]) {
      if (context.skillAlias && candidate.kind !== "skill") continue;
      if (context.mcpAlias && candidate.kind !== "mcp") continue;
      if (matches(candidate.searchText)) items.push(candidate);
    }
    return items;
  }, [canClean, context, skillCandidates, capabilityCandidates, value, t]);

  const mentionCandidates = useMemo(() => {
    if (!mentionSearch || selectedMentionToken || !hasSelectMention) return [];
    const query = mentionSearch.query.trim().toLocaleLowerCase();
    return agents
      .map((agent) => ({
        ...agent,
        id: agent.employeeId ? `employee:${agent.employeeId}` : `${agent.agentAssetId}:${agent.sessionId ?? "new"}`,
        searchText: `${agent.displayName} ${agent.description} ${agent.scope}`,
      }))
      .filter((agent) => !query || agent.searchText.toLocaleLowerCase().includes(query));
  }, [agents, selectedMentionToken, mentionSearch, hasSelectMention]);

  const open = Boolean((context || mentionSearch) && !/^\/side(?:\s|$)/.test(value.trim()) && !disabled && !dismissed && !skillPickerOpen);
  const visiblePrediction = !disabled && !value && !open && !skillPickerOpen && !isComposing ? prediction : undefined;

  const pickerCandidates = useMemo(() => {
    const query = skillQuery.trim().toLocaleLowerCase();
    const all = [...skillCandidates, ...capabilityCandidates];
    const scoped = hasCatalogOpenChange ? (pickerCategory ? all.filter((candidate) => candidate.kind === pickerCategory) : []) : all;
    return scoped.filter((candidate) => !query || candidate.searchText.toLocaleLowerCase().includes(query));
  }, [skillCandidates, capabilityCandidates, skillQuery, hasCatalogOpenChange, pickerCategory]);

  useEffect(() => {
    onCatalogOpenChange?.(open || skillPickerOpen);
  }, [open, skillPickerOpen, onCatalogOpenChange]);

  const enabledCandidates = candidates.filter((candidate) =>
    candidate.kind === "clean" ? !loading && !failed : !candidate.disabled && (candidate.kind !== "skill" || (!loading && !failed)),
  );
  const enabledMentionCandidates = mentionCandidates.filter((candidate) => !candidate.disabled);
  const activeCandidate = enabledCandidates.find((candidate) => candidate.id === activeCandidateId) ?? enabledCandidates[0];
  const enabledPickerCandidates = pickerCandidates.filter(
    (candidate) => !candidate.disabled && (candidate.kind !== "skill" || (!loading && !failed)),
  );
  const activePickerCandidate =
    enabledPickerCandidates.find((candidate) => candidate.id === activePickerCandidateId) ?? enabledPickerCandidates[0];
  const inlineCandidates = mentionSearch ? enabledMentionCandidates : enabledCandidates;
  const activeInlineCandidate = inlineCandidates.find((candidate) => candidate.id === activeCandidateId) ?? inlineCandidates[0];

  useEffect(() => {
    if (activeCandidateId !== activeInlineCandidate?.id) setActiveCandidateId(activeInlineCandidate?.id ?? "");
  }, [activeCandidateId, activeInlineCandidate]);
  useLayoutEffect(() => {
    if (activePickerCandidateId !== activePickerCandidate?.id) setActivePickerCandidateId(activePickerCandidate?.id ?? "");
  }, [activePickerCandidate, activePickerCandidateId]);
  useLayoutEffect(() => {
    const candidate = activeInlineCandidate;
    if (!open || !candidate) {
      setActiveDescendant(undefined);
      return;
    }
    const syncActiveDescendant = () => {
      const option = Array.from(document.getElementById(popupId)?.querySelectorAll<HTMLElement>("[role='option']") ?? []).find(
        (item) => item.dataset.value === candidate.id,
      );
      if (!option) return false;
      setActiveDescendant(option.id);
      option.scrollIntoView?.({ block: "nearest" });
      return true;
    };
    if (syncActiveDescendant()) return;
    const observer = new MutationObserver(() => {
      if (syncActiveDescendant()) observer.disconnect();
    });
    observer.observe(document.body, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [activeInlineCandidate, open, popupId]);

  useEffect(() => {
    if (!skillPickerOpen) {
      setPickerCategory(null);
      setSkillQuery("");
    }
  }, [skillPickerOpen]);

  return {
    context,
    mentionSearch,
    candidates,
    mentionCandidates,
    enabledCandidates,
    enabledMentionCandidates,
    activeCandidate,
    activeCandidateId,
    setActiveCandidateId,
    activeInlineCandidate,
    activeDescendant,
    open,
    visiblePrediction,
    dismissed,
    setDismissed,
    skillPickerOpen,
    setSkillPickerOpen,
    pickerCategory,
    setPickerCategory,
    skillQuery,
    setSkillQuery,
    pickerCandidates,
    enabledPickerCandidates,
    activePickerCandidate,
    setActivePickerCandidateId,
  };
}

export function nextCandidateId<T extends { id: string }>(items: T[], currentId: string | undefined, step: 1 | -1): string {
  const index = items.findIndex((item) => item.id === currentId);
  return items[(index + step + items.length) % items.length].id;
}
