import { useCallback, useRef, useState, type Dispatch, type SetStateAction } from "react";
import type { ComposerSelection } from "../lib/composer-types";
import { promptReferenceKey } from "../lib/prompt-capability-reference";
import type { ChatSkillReference } from "./chat-prompt-input";

export interface ChatCapabilityDraft {
  skills: ChatSkillReference[];
  mcp?: ComposerSelection["mcpSelection"];
}

export interface ChatCapabilityDraftStore {
  capabilityDrafts: Record<string, ChatCapabilityDraft>;
  setCapabilityDrafts: Dispatch<SetStateAction<Record<string, ChatCapabilityDraft>>>;
}

const emptyDraft: ChatCapabilityDraft = { skills: [] };

function updateDraft(
  drafts: Record<string, ChatCapabilityDraft>,
  key: string,
  update: (draft: ChatCapabilityDraft) => ChatCapabilityDraft,
) {
  const next = update(drafts[key] ?? emptyDraft);
  if (next.skills.length || next.mcp) return { ...drafts, [key]: next };
  if (!(key in drafts)) return drafts;
  const remaining = { ...drafts };
  delete remaining[key];
  return remaining;
}

interface ApprovedCapabilities {
  key: string;
  skills: Map<string, ChatSkillReference>;
  mcp: Map<string, NonNullable<ComposerSelection["mcpSelection"]>>;
}

function restoreApproved(previous: ChatCapabilityDraft, keys: string[], approved: ApprovedCapabilities) {
  const next = { ...previous, skills: [...previous.skills] };
  for (const identity of keys) {
    const skill = approved.skills.get(identity);
    if (skill && !next.skills.some(item => item.capabilityId === skill.capabilityId)) next.skills.push(skill);
    const mcp = approved.mcp.get(identity);
    if (mcp && (!next.mcp || next.mcp.environmentId === mcp.environmentId)) {
      const selected = next.mcp?.artifacts ?? [];
      if (!selected.some(item => item.id === mcp.artifacts[0].id)) next.mcp = { ...mcp, artifacts: [...selected, ...mcp.artifacts] };
    }
  }
  return next;
}

/** 与正文共用完整草稿 key；切换作用域立即隔离，生命周期由外部 Store 或当前挂载决定。 */
export function useChatCapabilityDraft(key: string, store?: ChatCapabilityDraftStore) {
  const [localDrafts, setLocalDrafts] = useState<Record<string, ChatCapabilityDraft>>({});
  const drafts = store?.capabilityDrafts ?? localDrafts;
  const setDrafts = store?.setCapabilityDrafts ?? setLocalDrafts;
  const draft = drafts[key] ?? emptyDraft;
  const history = useRef<ApprovedCapabilities>({ key, skills: new Map(), mcp: new Map() });
  if (history.current.key !== key) history.current = { key, skills: new Map(), mcp: new Map() };
  for (const skill of draft.skills) history.current.skills.set(promptReferenceKey({ kind: "skill", id: skill.capabilityId, version: skill.releaseVersion }), skill);
  for (const item of draft.mcp?.artifacts ?? []) history.current.mcp.set(promptReferenceKey({ kind: "mcp", id: item.id, version: item.version }), { ...draft.mcp!, artifacts: [item] });

  const setSkills = useCallback<Dispatch<SetStateAction<ChatSkillReference[]>>>((value) => {
    setDrafts(current => updateDraft(current, key, previous => ({
      ...previous,
      skills: typeof value === "function" ? value(previous.skills) : value,
    })));
  }, [key, setDrafts]);
  const setMCP = useCallback<Dispatch<SetStateAction<ComposerSelection["mcpSelection"]>>>((value) => {
    setDrafts(current => updateDraft(current, key, previous => ({
      ...previous,
      mcp: typeof value === "function" ? value(previous.mcp) : value,
    })));
  }, [key, setDrafts]);
  const restore = useCallback((keys: string[]) => {
    if (history.current.key !== key) return;
    const approved = history.current;
    setDrafts(current => updateDraft(current, key, previous => restoreApproved(previous, keys, approved)));
  }, [key, setDrafts]);
  const move = useCallback((target: string) => {
    setDrafts(current => {
      const source = current[key];
      if (key === target || !source) return current;
      const existing = current[target] ?? emptyDraft;
      const skills = [...existing.skills];
      for (const skill of source.skills) if (!skills.some(item => item.capabilityId === skill.capabilityId)) skills.push(skill);
      let mcp = existing.mcp ?? source.mcp;
      if (existing.mcp && source.mcp?.environmentId === existing.mcp.environmentId) {
        const artifacts = [...existing.mcp.artifacts];
        for (const artifact of source.mcp.artifacts) if (!artifacts.some(item => item.id === artifact.id)) artifacts.push(artifact);
        mcp = { ...existing.mcp, artifacts };
      }
      const next = { ...current, [target]: { skills, mcp } };
      const skillConflict = source.skills.some(skill => existing.skills.some(item => item.capabilityId === skill.capabilityId && item.releaseVersion !== skill.releaseVersion));
      // 目标已有其他版本或 MCP 环境时不覆盖，保留来源草稿供返回原目标时继续。
      if (!skillConflict && (!source.mcp || !existing.mcp || source.mcp.environmentId === existing.mcp.environmentId)) delete next[key];
      return next;
    });
  }, [key, setDrafts]);
  return { skills: draft.skills, mcp: draft.mcp, setSkills, setMCP, restore, move };
}
