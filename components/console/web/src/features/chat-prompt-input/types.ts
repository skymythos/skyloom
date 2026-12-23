import type { ReactNode, Ref } from "react";
import type { Capability } from "../../lib/types";
import type { PromptCapabilityReference } from "../../lib/prompt-capability-reference";

export interface ChatSkillReference {
  capabilityId: string;
  releaseVersion: string;
}

export interface ChatAgentMention {
  employeeId?: string;
  agentAssetId: string;
  releaseVersion: string;
  displayName: string;
  description: string;
  scope: string;
  visibility?: "workspace" | "public";
  avatarPreset?: string;
  sessionId?: string;
  disabled?: boolean;
  restriction?: string;
}

export interface ChatCapabilityCandidate {
  kind: "mcp" | "agent";
  id: string;
  label: string;
  description: string;
  scope: string;
  searchText: string;
  selected?: boolean;
  disabled?: boolean;
  reference?: PromptCapabilityReference;
  onSelect: (isCurrent?: () => boolean) => boolean | Promise<boolean>;
}

export interface ChatPromptInputHandle {
  focus: () => void;
  readonly value: string;
}

export interface ChatPromptInputProps {
  id?: string;
  value: string;
  onChange: (value: string) => void;
  onSubmit: () => void;
  skills: Capability[];
  skillsDisabled?: boolean;
  capabilityCandidates?: ChatCapabilityCandidate[];
  catalogHeader?: ReactNode;
  catalogFooter?: ReactNode;
  onCatalogOpenChange?: (open: boolean) => void;
  loading: boolean;
  failed: boolean;
  skillReferences: ChatSkillReference[];
  onAddSkill: (reference: ChatSkillReference) => void;
  ariaLabel: string;
  disabled?: boolean;
  inputRef?: Ref<ChatPromptInputHandle>;
  inlineReferences?: PromptCapabilityReference[];
  onRemoveInlineReferences?: (keys: string[]) => void;
  onRestoreInlineReferences?: (keys: string[]) => void;
  placeholder?: string;
  prediction?: string;
  onDismissPrediction?: () => void;
  canClean: boolean;
  catalogSelection?: boolean;
  /** 外部添加入口递增，打开同一能力目录的搜索面板。 */
  openSkillPicker?: number;
  agents?: ChatAgentMention[];
  agentsLoading?: boolean;
  agentsFailed?: boolean;
  onRetryAgents?: () => void;
  mention?: ChatAgentMention;
  onSelectMention?: (mention: ChatAgentMention) => void;
  onRemoveMention?: () => void;
  onUploadFiles?: (files: File[]) => void;
}

export type SlashContext = {
  start: number;
  end: number;
  query: string;
  skillAlias: boolean;
  mcpAlias?: boolean;
};

export type SlashCandidate =
  | { kind: "clean"; id: "clean"; label: string; description: string }
  | {
      kind: "skill";
      id: string;
      label: string;
      description: string;
      scope: string;
      searchText: string;
      selected?: boolean;
      disabled?: boolean;
      reference: ChatSkillReference;
    }
  | ChatCapabilityCandidate;

export type MentionContext = { start: number; end: number; query: string };
export type MentionCandidate = ChatAgentMention & { id: string; searchText: string };

export const maximumSkillReferences = 8;

export function descriptionFor(manifest: string, fallback: string) {
  const match = manifest.match(/^description:\s*["']?(.+?)["']?\s*$/m);
  return match?.[1]?.trim() || fallback;
}

export function slashContext(value: string, caret: number): SlashContext | undefined {
  const prefix = value.slice(0, caret);
  const alias = prefix.match(/(^|\s)\/(skill|mcp)(?:\s+([^\s/]*))?$/i);
  if (alias) {
    const start = prefix.length - alias[0].length + alias[1].length;
    const tag = alias[2].toLowerCase();
    return { start, end: caret, query: alias[3] ?? "", skillAlias: tag === "skill", mcpAlias: tag === "mcp" };
  }
  const match = prefix.match(/(^|\s)\/([^\s/]*)$/);
  if (!match) return undefined;
  const start = prefix.length - match[0].length + match[1].length;
  return { start, end: caret, query: match[2], skillAlias: false };
}

export function mentionContext(value: string, caret: number): MentionContext | undefined {
  const prefix = value.slice(0, caret);
  const match = prefix.match(/(^|\s)@([^\s@]*)$/);
  if (!match) return undefined;
  const start = prefix.length - match[0].length + match[1].length;
  return { start, end: caret, query: match[2] };
}

export function savedSkillContent(skill: Capability) {
  return skill.releases.find((release) => release.version === skill.tags.latest && !release.yankedAt);
}
