import type { ChatSkillReference } from "../components/chat-prompt-input";
import type { ComposerSelection } from "./composer-types";

export interface PromptCapabilityReference {
  kind: "skill" | "mcp";
  id: string;
  version: string;
  label: string;
}
export interface PromptCapabilityToken {
  reference: PromptCapabilityReference;
  source: string;
  start: number;
  end: number;
}
export const promptReferenceKey = (ref: Pick<PromptCapabilityReference, "kind" | "id" | "version">) => JSON.stringify([ref.kind, ref.id, ref.version]);

/** 正文保存稳定身份和版本；执行授权仍由请求中的结构化引用与服务端解析负责。 */
const referencePath = (value: string) => encodeURIComponent(value).replace(/[()]/g, char => `%${char.charCodeAt(0).toString(16).toUpperCase()}`);

export function formatPromptReference(ref: PromptCapabilityReference) {
  const label = ref.label.replace(/[\r\n]/g, " ").replace(/([\\[\]])/g, "\\$1");
  return `[${label}](fusion-capability://${ref.kind}/${referencePath(ref.id)}/${referencePath(ref.version)})`;
}

export function parsePromptReferences(value: string): PromptCapabilityToken[] {
  const pattern = /\[((?:\\.|[^\]\\])*)\]\(fusion-capability:\/\/(skill|mcp)\/([^/\s)]+)\/([^/\s)]+)\)/g;
  const tokens: PromptCapabilityToken[] = [];
  for (const match of value.matchAll(pattern)) {
    try {
      tokens.push({ source: match[0], start: match.index, end: match.index + match[0].length,
        reference: { kind: match[2] === "skill" ? "skill" : "mcp", id: decodeURIComponent(match[3]), version: decodeURIComponent(match[4]), label: match[1].replace(/\\([\\[\]])/g, "$1") } });
    } catch { /* 无效编码按普通文字保留，不生成引用。 */ }
  }
  return tokens;
}

/** 发送时同步取正文与草稿快照的交集，不依赖 Effect 的清理时序。 */
export function promptSelections(value: string, skills: ChatSkillReference[], mcp: ComposerSelection["mcpSelection"]) {
  const keys = new Set(parsePromptReferences(value).map(token => promptReferenceKey(token.reference)));
  return {
    skills: skills.filter(ref => keys.has(promptReferenceKey({ kind: "skill", id: ref.capabilityId, version: ref.releaseVersion }))),
    mcp: mcp && { ...mcp, artifacts: mcp.artifacts.filter(ref => keys.has(promptReferenceKey({ kind: "mcp", id: ref.id, version: ref.version }))) },
  };
}
