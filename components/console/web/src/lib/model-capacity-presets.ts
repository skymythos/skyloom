/** 根据模型 ID 前缀与家族惯例推导建议的上下文窗口与最大输出上限（仅作快捷填充建议）。 */
export interface ModelCapacitySuggestion {
  label: string;
  contextWindowTokens: number;
  maxOutputTokens: number;
}

const MODEL_CAPACITY_RULES: readonly {
  match: RegExp;
  contextWindowTokens: number;
  maxOutputTokens: number;
}[] = [
  { match: /^claude-/i, contextWindowTokens: 200_000, maxOutputTokens: 32_768 },
  { match: /^(?:gpt-5|o3|o4)/i, contextWindowTokens: 200_000, maxOutputTokens: 65_536 },
  { match: /^gpt-4\.1/i, contextWindowTokens: 1_000_000, maxOutputTokens: 32_768 },
  { match: /^gpt-4o/i, contextWindowTokens: 128_000, maxOutputTokens: 16_384 },
  { match: /^gemini-(?:1\.5|2\.|3\.)/i, contextWindowTokens: 1_000_000, maxOutputTokens: 65_536 },
  { match: /^deepseek/i, contextWindowTokens: 128_000, maxOutputTokens: 32_768 },
  { match: /^(?:qwen|glm|kimi|moonshot)/i, contextWindowTokens: 128_000, maxOutputTokens: 16_384 },
];

function formatTokenCount(tokens: number): string {
  if (tokens >= 1_000_000 && tokens % 1_000_000 === 0) return `${tokens / 1_000_000}M`;
  if (tokens % 1000 === 0) return `${tokens / 1000}K`;
  if (tokens % 1024 === 0) return `${tokens / 1024}K`;
  return `${Math.round(tokens / 1000)}K`;
}

/** 从常见模型名称剥离 provider/ 命名空间前缀后推导推荐容量；未知模型返回 null。 */
export function inferModelCapacitySuggestion(modelId: string): ModelCapacitySuggestion | null {
  const normalized = modelId.trim().split("/").pop() ?? "";
  if (!normalized) return null;
  for (const rule of MODEL_CAPACITY_RULES) {
    if (rule.match.test(normalized)) {
      return {
        label: `${formatTokenCount(rule.contextWindowTokens)} / ${formatTokenCount(rule.maxOutputTokens)}`,
        contextWindowTokens: rule.contextWindowTokens,
        maxOutputTokens: rule.maxOutputTokens,
      };
    }
  }
  return null;
}
