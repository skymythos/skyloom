import { variableDraftIssues, resolveVariableDraft } from "../environment-variable-draft";
import type { MessageKey, MessageValues } from "../i18n";
import type { Capability, EnvironmentInput, RunEnvironment } from "./contract";
import { templateGaps } from "./flow-rules";

/** 保存前发现的问题。页面用 t(key, values) 显示。 */
export interface EnvironmentIssue {
  key: MessageKey;
  values?: MessageValues;
}

const VALUE_KEY = /^[A-Z][A-Z0-9_]{0,127}$/;

export function capabilityName(id: string, catalog: Capability[]) {
  return catalog.find((c) => c.id === id)?.name ?? id;
}

function keyIssue(key: string, seen: Set<string>, existing: Set<string>, value?: string): EnvironmentIssue | null {
  if (!key) return { key: "agents.environments.issue.keyRequired" };
  if (!VALUE_KEY.test(key)) return { key: "agents.environments.issue.keyFormat", values: { key } };
  if (seen.has(key)) return { key: "agents.environments.issue.keyDuplicate", values: { key } };
  if (!existing.has(key) && !value) return { key: "agents.environments.issue.valueRequired", values: { key } };
  return null;
}

function valueIssues(values: EnvironmentInput["values"], existing: Set<string>): EnvironmentIssue[] {
  const issues: EnvironmentIssue[] = [];
  const seen = new Set<string>();
  for (const { key, value } of values) {
    const issue = keyIssue(key, seen, existing, value);
    if (issue) issues.push(issue);
    seen.add(key);
  }
  return issues;
}

function assetIssues(input: EnvironmentInput, existing: RunEnvironment | null, catalog: Capability[]): EnvironmentIssue[] {
  return input.assetValues
    .filter((v) => !v.value && !existing?.assetValues.some((x) => x.capabilityId === v.capabilityId && x.key === v.key))
    .map((v): EnvironmentIssue => ({
      key: "agents.environments.issue.toolValueRequired",
      values: { name: capabilityName(v.capabilityId, catalog), key: v.key },
    }));
}

/** 保存前检查；空数组表示可以保存。existing 是已保存的环境，新建时为空。 */
export function environmentIssues(
  input: EnvironmentInput,
  existing: RunEnvironment | null,
  others: RunEnvironment[],
  catalog: Capability[],
): EnvironmentIssue[] {
  const issues: EnvironmentIssue[] = [];
  const name = input.name.trim();
  if (!name) issues.push({ key: "agents.environments.issue.nameRequired" });
  else if (others.some((e) => e.name === name)) issues.push({ key: "agents.environments.issue.nameTaken" });
  issues.push(
    ...(input.variables
      ? variableDraftIssues(input.variables, existing?.variables)
      : valueIssues(input.values, new Set(existing?.values.map((v) => v.key) ?? []))),
  );
  issues.push(...assetIssues(input, existing, catalog));
  return issues;
}

/** 一个编排在这个环境中满足的需求：环境变量键与资产配置项。 */
function satisfied(
  usage: RunEnvironment["usedBy"][number],
  env: Pick<RunEnvironment, "values" | "assetValues">,
  catalog: Capability[],
): string[] {
  const keys = usage.valueKeys.filter((k) => env.values.some((v) => v.key === k));
  const assets = usage.capabilities.flatMap((id) => {
    const capability = catalog.find((c) => c.id === id);
    if (!capability?.template) return [];
    const gaps = templateGaps(capability, env);
    return [
      ...capability.template.platformKeys.filter((k) => !gaps.platform.includes(k)),
      ...capability.template.ownKeys.filter((k) => !gaps.own.includes(k)).map((k) => `${capability.name}.${k}`),
    ];
  });
  return [...new Set([...keys, ...assets])];
}

/** 保存后会失去环境变量或资产配置的编排。 */
export function affectedFlows(env: RunEnvironment, input: EnvironmentInput, catalog: Capability[]) {
  const after = {
    values: (input.variables
      ? input.variables.filter((variable) => {
          const resolution = resolveVariableDraft(variable.key, input.variables!);
          return !resolution.missing.length && !resolution.cycle;
        })
      : input.values
    ).map((v) => ({ key: v.key, updatedAt: "" })),
    assetValues: input.assetValues.map((v) => ({ ...v, updatedAt: "" })),
  };
  return env.usedBy
    .map((u) => {
      const kept = new Set(satisfied(u, after, catalog));
      return { name: u.flowName, lost: satisfied(u, env, catalog).filter((x) => !kept.has(x)) };
    })
    .filter((u) => u.lost.length > 0);
}
