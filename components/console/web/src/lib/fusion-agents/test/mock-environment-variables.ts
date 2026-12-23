import type { EnvironmentInput, RunEnvironment } from "../contract";
import type { EnvironmentVariable } from "../../environment-config-api";
import { resolveVariableDraft } from "../../environment-variable-draft";
export function mockEnvironmentVariables(environment: RunEnvironment): RunEnvironment {
  return {
    ...environment,
    variables:
      environment.variables ??
      environment.values.map((variable) => ({
        key: variable.key,
        binding: { kind: "literal" },
        secret: true,
        revision: 1,
        configured: true,
        updatedAt: variable.updatedAt,
        resolution: { status: "resolved", secret: true, missingKeys: [] },
      })),
  };
}
export function mockTypedEnvironmentValues(input: EnvironmentInput, previous?: RunEnvironment) {
  if (!input.variables) return {};
  const variables: EnvironmentVariable[] = input.variables.map((variable) => {
    const resolved = resolveVariableDraft(variable.key, input.variables!);
    return {
      key: variable.key,
      binding:
        variable.binding.kind === "envRef"
          ? { ...variable.binding }
          : { kind: "literal", ...(!variable.secret ? { value: variable.binding.value } : {}) },
      secret: variable.secret,
      configured: true,
      revision: (previous?.variables?.find((item) => item.key === variable.key)?.revision ?? 0) + 1,
      updatedAt: "刚刚",
      resolution: {
        status: resolved.cycle ? "cycle" : resolved.missing.length ? "missing" : "resolved",
        secret: resolved.secret,
        missingKeys: resolved.missing,
      },
    };
  });
  return {
    variables,
    values: variables
      .filter((variable) => variable.resolution.status === "resolved")
      .map((variable) => ({ key: variable.key, updatedAt: "刚刚" })),
    ...(input.capabilities ? {capabilitiesConfigured:true,availableCapabilities:input.capabilities.map(capability=>({...capability,name:capability.ref,digest:"a".repeat(64)}))} : {}),
  };
}
