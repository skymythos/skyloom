import { LocalizedError } from "./i18n-errors";
import { isAlias, parseAllDocuments, stringify } from "yaml";

type YAMLNode = { contents?: unknown; items?: unknown[]; key?: unknown; value?: unknown };

/**
 * Parses one Agent definition from YAML or the legacy JSON representation.
 * The result is deliberately untyped: callers apply their own artifact schema.
 */
export function parseAgentDefinition(text: string, options: { allowArray?: boolean } = {}): unknown {
  const documents = parseAllDocuments(text, {
    strict: true,
    uniqueKeys: true,
  });
  if (documents.length !== 1) {
    throw new LocalizedError("agent.agentDefinitionFormat.theAgentDefinitionMustBeASingleYamlOr");
  }
  const [document] = documents;
  if (document.errors.length) {
    throw new LocalizedError("agent.validation.invalidYaml", {}, { cause: document.errors[0] });
  }
  if (hasAlias(document.contents)) {
    throw new LocalizedError("agent.agentDefinitionFormat.yamlAliasesAreNotSupportedInAgentDefinitions");
  }
  const value = document.toJS({ maxAliasCount: 0 });
  if (!isPlainRecord(value) && !(options.allowArray && Array.isArray(value))) {
    throw new LocalizedError("agent.agentDefinitionFormat.theAgentDefinitionMustBeAnObjectAndCannot");
  }
  rejectNonFiniteNumber(value);
  return value;
}

/** Formats an Agent definition as human-editable YAML. */
export function stringifyAgentDefinition(value: unknown): string {
  if (!isPlainRecord(value)) {
    throw new LocalizedError("agent.agentDefinitionFormat.theAgentDefinitionMustBeAnObjectAndCannot");
  }
  rejectNonFiniteNumber(value);
  return stringify(value, { indent: 2, lineWidth: 0 });
}

function hasAlias(value: unknown): boolean {
  if (isAlias(value)) return true;
  if (!value || typeof value !== "object") return false;
  const node = value as YAMLNode;
  return hasAlias(node.contents) || hasAlias(node.key) || hasAlias(node.value) || Boolean(node.items?.some(hasAlias));
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

function rejectNonFiniteNumber(value: unknown): void {
  if (value === null) return;
  if (typeof value === "number" && !Number.isFinite(value)) {
    throw new LocalizedError("agent.agentDefinitionFormat.nanAndInfinityAreNotSupportedInAgentDefinitions");
  }
  if (Array.isArray(value)) {
    value.forEach(rejectNonFiniteNumber);
    return;
  }
  if (typeof value === "object") {
    Object.values(value as Record<string, unknown>).forEach(rejectNonFiniteNumber);
  }
}
