import type { ChatAgentMention } from "../components/chat-prompt-input";

export const agentMentionKey = (mention: ChatAgentMention) => JSON.stringify([mention.employeeId, mention.agentAssetId, mention.releaseVersion, mention.sessionId]);
export const formatAgentMention = (mention: ChatAgentMention) => `@${mention.displayName.replace(/[\r\n]/g, " ")}`;

export function agentMentionToken(value: string, mention: ChatAgentMention) {
  const source = formatAgentMention(mention);
  const start = value.indexOf(source);
  if (start >= 0) return { start, end: start + source.length, source };
}
