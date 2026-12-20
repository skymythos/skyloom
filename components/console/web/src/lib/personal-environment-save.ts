import { isCancelledError } from "@tanstack/react-query";
import { saveEnvironmentVariable, type EnvironmentVariable, type EnvironmentVariableDraft } from "./environment-config-api";
import { sameVariableBinding, variableDraftIssues } from "./environment-variable-draft";
import { EnvironmentVariableSaveError } from "./environment-variable-save";
import { LocalizedError } from "./i18n-errors";

export function personalVariableChanged(draft: EnvironmentVariableDraft, current?: EnvironmentVariable) {
  return !current || draft.secret !== current.secret || !sameVariableBinding(draft.binding, current.binding);
}

function validatePersonalVariableValues(drafts: EnvironmentVariableDraft[], current: EnvironmentVariable[]) {
  const issues = variableDraftIssues(drafts, current);
  if (issues.length) throw new LocalizedError(issues[0].key, issues[0].values);
  for (const draft of drafts) {
    const retained = draft.revision > 0 && draft.savedValueAvailable !== false;
    if (draft.binding.kind === "literal" && !(retained && draft.binding.value === undefined) && !draft.binding.value?.trim())
      throw new LocalizedError("personalEnvironment.valueRequired", { key: draft.key });
  }
}

/** 只写明确提交的变量，绝不以当前 MCP 的子集删除其它值；部分结果只携带服务端安全投影。 */
export async function savePersonalEnvironmentVariables(
  environmentId: string,
  drafts: EnvironmentVariableDraft[],
  current: EnvironmentVariable[],
  guard: () => void = () => undefined,
  onWritten?: (variable: EnvironmentVariable) => void,
): Promise<EnvironmentVariable[]> {
  validatePersonalVariableValues(drafts, current);
  let variables = [...current];
  const written: EnvironmentVariable[] = [];
  try {
    for (const draft of drafts) {
      guard();
      if (!personalVariableChanged(draft, current.find(variable => variable.key === draft.key)) || draft.binding.kind !== "literal") continue;
      const saved = await saveEnvironmentVariable({ environmentId, key: draft.key, binding: draft.binding, secret: draft.secret, expectedRevision: draft.revision });
      guard();
      written.push(saved);
      variables = [...variables.filter(variable => variable.key !== saved.key), saved];
      onWritten?.(saved);
    }
    return variables;
  } catch (error) {
    if (isCancelledError(error)) throw error;
    throw new EnvironmentVariableSaveError(variables, written, error);
  }
}
