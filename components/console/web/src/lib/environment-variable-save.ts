import { LocalizedError } from "./i18n-errors";
import {
  deleteEnvironmentVariable,
  listEnvironmentVariables,
  saveEnvironmentVariable,
  type EnvironmentVariable,
  type EnvironmentVariableDraft,
} from "./environment-config-api";
import { parseAllowedHostsInput, sameAllowedHosts, sameVariableBinding, variableDraftIssues } from "./environment-variable-draft";

/** 部分写入只携带安全投影，调用方可保留草稿并更新自己已完成写入的revision。 */
export class EnvironmentVariableSaveError extends Error {
  constructor(
    readonly variables: EnvironmentVariable[],
    readonly written: EnvironmentVariable[],
    cause: unknown,
  ) {
    super("environment.bindings.partialSave", { cause });
    this.name = "EnvironmentVariableSaveError";
  }
}
export async function saveEnvironmentVariableDrafts(
  environmentId: string,
  drafts: EnvironmentVariableDraft[],
  current: EnvironmentVariable[],
  onWritten?: (variable: EnvironmentVariable) => void,
): Promise<EnvironmentVariable[]> {
  const issues = variableDraftIssues(drafts, current);
  if (issues.length) throw new LocalizedError(issues[0].key, issues[0].values);
  let variables = [...current];
  const written: EnvironmentVariable[] = [];
  try {
    // 验证全部草稿后再删除和写入，非法引用不能触发部分变更。
    for (const variable of current.filter((variable) => !drafts.some((draft) => draft.key === variable.key))) {
      await deleteEnvironmentVariable({ environmentId, key: variable.key, expectedRevision: variable.revision });
      variables = variables.filter((item) => item.key !== variable.key);
    }
    for (const draft of drafts) {
      const previous = current.find((variable) => variable.key === draft.key);
      const allowedHosts = draft.secret ? parseAllowedHostsInput(draft.allowedHostsText) : [];
      if (
        previous &&
        previous.secret === draft.secret &&
        sameVariableBinding(previous.binding, draft.binding) &&
        sameAllowedHosts(previous.allowedHosts, allowedHosts)
      )
        continue;
      if (draft.binding.kind !== "literal") continue;
      const saved = await saveEnvironmentVariable({
        environmentId,
        key: draft.key,
        binding: draft.binding,
        secret: draft.secret,
        ...(allowedHosts.length > 0 ? { allowedHosts } : {}),
        expectedRevision: draft.revision,
      });
      written.push(saved);
      onWritten?.(saved);
      variables = [...variables.filter((variable) => variable.key !== saved.key), saved];
    }
    return await listEnvironmentVariables(environmentId);
  } catch (error) {
    throw new EnvironmentVariableSaveError(variables, written, error);
  }
}
