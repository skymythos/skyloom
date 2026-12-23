const modelBrands = [
  ["openai", /^(?:gpt-[0-9]|chatgpt-|o[1-9](?:-|$)|codex(?:-|$))/],
  ["claude", /^(?:anthropic\.)?claude(?:-|$)/],
  ["gemini", /^gemini(?:-|[0-9]|$)/],
  ["deepseek", /^deepseek(?:-|$)/],
  ["qwen", /^(?:qwen|qwq|qvq)(?:-|[0-9]|$)/],
  ["kimi", /^(?:kimi|moonshot)(?:-|$)/],
  ["zai", /^(?:glm|chatglm)(?:-|[0-9]|$)/],
  ["mistral", /^(?:mistral|mixtral|magistral|codestral|devstral|ministral|pixtral)(?:-|$)/],
  ["grok", /^grok(?:-|$)/],
  ["minimax", /^minimax(?:-|$)/],
] as const;

const brandLabels = {
  openai: "OpenAI", claude: "Claude", gemini: "Gemini", deepseek: "DeepSeek", qwen: "Qwen",
  kimi: "Kimi", zai: "Z.ai / GLM", mistral: "Mistral", grok: "Grok", minimax: "MiniMax",
};

export const modelIconBrandOptions = modelBrands.map(([value]) => ({ value, label: brandLabels[value] }));

// 只推导展示图标，不参与协议或能力判断；未知 ID 不按网关、适配器或显示别名猜品牌。
export function modelBrand(modelId?: string) {
  const name = modelId?.trim().toLowerCase().split("/").at(-1) ?? "";
  return modelBrands.find(([, pattern]) => pattern.test(name))?.[0];
}

// 人工覆盖仅接受本地图标集合；未知的新品牌值退回自动识别，generic 可显式关闭品牌识别。
export function resolveModelIconBrand(modelId?: string, iconBrand?: string) {
  if (iconBrand === "generic") return undefined;
  return modelBrands.find(([brand]) => brand === iconBrand)?.[0] ?? modelBrand(modelId);
}
