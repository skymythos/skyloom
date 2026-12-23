/** 与正式 API 的 JSON 省略规则及 Flow 模板归一化保持一致；未知字段保留以便严格比较。 */
export function projectResourceSpec(kind: "flow" | "worknode", value: unknown): unknown {
  if (!value || typeof value !== "object" || Array.isArray(value)) return value;
  const result = structuredClone(value) as Record<string, unknown>;
  if (kind === "worknode") {
    for (const key of ["agentRuntime", "description"]) if (result[key] === "") delete result[key];
    for (const key of ["hooks", "environment", "caches"]) if (Array.isArray(result[key]) && !(result[key] as unknown[]).length) delete result[key];
    return result;
  }
  if (typeof result.title === "string") result.title = result.title.trim();
  if (typeof result.description === "string") { result.description = result.description.trim(); if (!result.description) delete result.description; }
  if (result.inputs && typeof result.inputs === "object" && !Array.isArray(result.inputs)) {
    result.inputs = Object.fromEntries(Object.entries(result.inputs).map(([key, input]) => [key.trim(), input && typeof input === "object" && !Array.isArray(input) ? { ...input, ...(typeof (input as Record<string, unknown>).type === "string" ? { type: ((input as Record<string, unknown>).type as string).trim() } : {}) } : input]));
    if (!Object.keys(result.inputs as object).length) delete result.inputs;
  }
  if (Array.isArray(result.worknodes)) result.worknodes = result.worknodes.map(normalizeFlowNode);
  if (result.policy && typeof result.policy === "object" && !Object.keys(result.policy).length) delete result.policy;
  return result;
}
function normalizeFlowNode(value: unknown): unknown {
  if (!value || typeof value !== "object" || Array.isArray(value)) return value;
  const node = { ...value } as Record<string, unknown>;
  if (!node.kind) node.kind = node.template ? "template" : "generated";
  if (node.kind === "inline" && !node.template) node.kind = "generated";
  if (node.template && typeof node.template === "object" && !Array.isArray(node.template)) {
    const template = { ...node.template } as Record<string, unknown>;
    if (template.version === undefined || typeof template.version === "string" && !template.version.trim()) template.version = "latest";
    node.template = template;
  }
  if (node.kind === "template" && node.template) for (const key of ["prompt", "model", "skills", "mcp", "agentRuntime", "hooks", "subagents", "attemptBudget", "interaction", "environment", "caches"]) delete node[key];
  if (node.model === undefined) node.model = "";
  if (node.outputs === undefined || Array.isArray(node.outputs) && !node.outputs.length) node.outputs = null;
  for (const key of ["dependsOn", "inputs", "skills", "mcp", "hooks", "subagents", "environment", "caches"]) if (Array.isArray(node[key]) && !(node[key] as unknown[]).length) delete node[key];
  for (const key of ["employeeId", "prompt", "agentRuntime"]) if (node[key] === "") delete node[key];
  if (node.promoteChanges === false) delete node.promoteChanges;
  if (node.outputContracts && typeof node.outputContracts === "object" && !Object.keys(node.outputContracts).length) delete node.outputContracts;
  return node;
}
