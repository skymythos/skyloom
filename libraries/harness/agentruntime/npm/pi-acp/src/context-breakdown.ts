// 分类与 contracts/agentbot/v1 ContextUsageCategories 保持一致；新增分类需两侧同步。
// agents 与 messages 仅由 Claude 上报，Pi 估算不会产生。
export const CONTEXT_CATEGORIES = [
  "system_prompt",
  "rules",
  "skills",
  "agents",
  "tools",
  "mcp_tools",
  "messages",
  "user_messages",
  "assistant_messages",
  "tool_results",
  "summaries",
  "extension_messages",
  "other",
] as const;
export type ContextCategory = (typeof CONTEXT_CATEGORIES)[number];
export type ContextEstimate = Partial<Record<ContextCategory, number>>;
export interface ContextEstimateSnapshot {
  estimate: ContextEstimate;
  observedAt: string;
}
export interface ContextSegment {
  category: ContextCategory;
  tokens: number;
}

interface ToolShape {
  name: string;
  description?: string;
  parameters?: unknown;
}

// 与 Pi 压缩估算口径一致：字符数 / 4，图片按固定字符数计。
const IMAGE_CHARS = 4800;
const RULES = ["\n\n<project_context>", "</project_context>\n"] as const;
const SKILLS = [
  "\n\nThe following skills provide specialized instructions",
  "</available_skills>",
] as const;

export function estimateContext(input: {
  systemPrompt: string;
  tools: readonly ToolShape[];
  mcpToolNames: ReadonlySet<string>;
  messages: readonly unknown[];
}): ContextEstimate {
  const chars: Record<ContextCategory, number> = Object.fromEntries(
    CONTEXT_CATEGORIES.map((category) => [category, 0]),
  ) as Record<ContextCategory, number>;
  let prompt = input.systemPrompt;
  for (const [category, [start, end]] of [
    ["rules", RULES],
    ["skills", SKILLS],
  ] as const) {
    const [rest, section] = cut(prompt, start, end);
    prompt = rest;
    chars[category] += section.length;
  }
  chars.system_prompt += prompt.length;
  for (const tool of input.tools) {
    const size = JSON.stringify({
      name: tool.name,
      description: tool.description ?? "",
      parameters: tool.parameters ?? {},
    }).length;
    chars[input.mcpToolNames.has(tool.name) ? "mcp_tools" : "tools"] += size;
  }
  const skillReads = skillReadIds(input.messages);
  for (const message of input.messages) addMessageEstimate(chars, message, skillReads);
  const estimate: ContextEstimate = {};
  for (const category of CONTEXT_CATEGORIES)
    if (chars[category] > 0) estimate[category] = Math.ceil(chars[category] / 4);
  return estimate;
}

// Pi 将显式技能展开为 user 文本，并用 read 返回其他技能正文；这些正文
// 单独归入 Skills，不再同时计入用户消息/工具结果。
function addMessageEstimate(chars: Record<ContextCategory, number>, message: unknown, skillReads: Set<unknown>) {
  const value = message as Record<string, unknown> | null;
  const [category, size] = messageChars(message);
  if (!category) return;
  let skills = 0;
  if (value?.role === "user") skills = skillBlockChars(value.content);
  else if (value?.role === "toolResult" && skillReads.has(value.toolCallId)) skills = size;
  chars.skills += skills;
  chars[category] += size - skills;
}

function skillBlockChars(content: unknown): number {
  let size = 0;
  for (const text of textBlocks(content)) {
    for (const match of text.matchAll(/<skill\s+name="[^"]+"\s+location="[^"]+">\n[\s\S]*?\n<\/skill>/g)) size += match[0].length;
  }
  return size;
}

function textBlocks(content: unknown): string[] {
  if (typeof content === "string") return [content];
  if (!Array.isArray(content)) return [];
  return content.flatMap((block) => block?.type === "text" && typeof block.text === "string" ? [block.text] : []);
}

function skillReadIds(messages: readonly unknown[]): Set<unknown> {
  const ids = new Set<unknown>();
  for (const message of messages as Array<{ role?: string; content?: unknown }>) {
    if (message?.role !== "assistant" || !Array.isArray(message.content)) continue;
    for (const block of message.content) {
      if (block?.type === "toolCall" && block.name === "read" && /(?:^|\/)SKILL\.md$/i.test(block.arguments?.path ?? "")) ids.add(block.id);
    }
  }
  return ids;
}

// 按比例缩放估算值，使各段之和严格等于模型上报的真实占用。
export function scaleContextEstimate(
  estimate: ContextEstimate,
  used: number,
): ContextSegment[] | undefined {
  if (!Number.isSafeInteger(used) || used <= 0) return undefined;
  const entries = CONTEXT_CATEGORIES.flatMap((category) => {
    const value = estimate[category];
    return typeof value === "number" && Number.isFinite(value) && value > 0
      ? [{ category, value }]
      : [];
  });
  const total = entries.reduce((sum, entry) => sum + entry.value, 0);
  if (!entries.length || total <= 0) return undefined;
  const scaled = entries.map(({ category, value }) => {
    const exact = (value * used) / total;
    return { category, tokens: Math.floor(exact), fraction: exact % 1 };
  });
  let remainder = used - scaled.reduce((sum, entry) => sum + entry.tokens, 0);
  for (const entry of [...scaled].sort((a, b) => b.fraction - a.fraction)) {
    if (remainder <= 0) break;
    entry.tokens++;
    remainder--;
  }
  return scaled
    .filter((entry) => entry.tokens > 0)
    .map(({ category, tokens }) => ({ category, tokens }));
}

function cut(text: string, start: string, end: string): [string, string] {
  const from = text.indexOf(start);
  if (from < 0) return [text, ""];
  const until = text.indexOf(end, from + start.length);
  if (until < 0) return [text, ""];
  const to = until + end.length;
  return [text.slice(0, from) + text.slice(to), text.slice(from, to)];
}

function contentChars(content: unknown): number {
  if (typeof content === "string") return content.length;
  if (!Array.isArray(content)) return 0;
  let chars = 0;
  for (const block of content as Array<{ type?: string; text?: unknown }>) {
    if (block?.type === "text" && typeof block.text === "string")
      chars += block.text.length;
    else if (block?.type === "image") chars += IMAGE_CHARS;
  }
  return chars;
}

function messageChars(message: unknown): [ContextCategory | undefined, number] {
  const value = message as Record<string, unknown> | null;
  switch (value?.role) {
    case "user":
      return ["user_messages", contentChars(value.content)];
    case "assistant": {
      let chars = 0;
      const blocks = Array.isArray(value.content) ? value.content : [];
      for (const block of blocks as Array<Record<string, unknown>>) {
        if (block?.type === "text" && typeof block.text === "string")
          chars += block.text.length;
        else if (block?.type === "thinking" && typeof block.thinking === "string")
          chars += block.thinking.length;
        else if (block?.type === "toolCall")
          chars +=
            String(block.name ?? "").length +
            (JSON.stringify(block.arguments ?? {})?.length ?? 0);
      }
      return ["assistant_messages", chars];
    }
    case "toolResult":
      return ["tool_results", contentChars(value.content)];
    case "bashExecution":
      return [
        "tool_results",
        String(value.command ?? "").length + String(value.output ?? "").length,
      ];
    case "compactionSummary":
    case "branchSummary":
      return ["summaries", String(value.summary ?? "").length];
    case "custom":
      return ["extension_messages", contentChars(value.content)];
    default:
      return [undefined, 0];
  }
}
