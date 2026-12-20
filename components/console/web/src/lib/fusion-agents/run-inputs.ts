import type { FieldSpec } from "./contract";
import type { MessageKey, MessageValues } from "../i18n";
import { classifyError } from "../query-feedback";

export type RunInputs = Record<string, unknown>;
export type InputRows = Record<string, string>;
export type InputIssue = { key: MessageKey; values?: MessageValues };
export type InputValidation = { values: RunInputs; errors: Map<string, InputIssue>; issue?: InputIssue };

export function inputRows(fields: FieldSpec[], values: RunInputs = {}): InputRows {
  return Object.fromEntries(fields.filter(({ name }) => Object.hasOwn(values, name)).map(({ name }) => {
    const value = values[name];
    return [name, typeof value === "string" ? value : JSON.stringify(value)];
  }));
}

function object(value: unknown): value is RunInputs {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function parse(text: string): unknown {
  return JSON.parse(text, (_key, value: unknown) => {
    if (typeof value === "number" && !Number.isFinite(value)) throw new Error("non-finite number");
    return value;
  });
}

function matchesType(type: FieldSpec["type"], value: unknown) {
  switch (type) {
    case "object": return object(value);
    case "file[]": return Array.isArray(value) && value.every(object);
    case "string[]": return Array.isArray(value) && value.every((item) => typeof item === "string");
    default: return typeof value === type;
  }
}

function validateInputs(fields: FieldSpec[], values: RunInputs): InputValidation {
  const errors = new Map<string, InputIssue>();
  for (const field of fields) {
    const present = Object.hasOwn(values, field.name);
    if (field.required && !present) errors.set(field.name, { key: "automation.run.required", values: { name: field.name } });
    else if (present && !matchesType(field.type, values[field.name])) errors.set(field.name, { key: "automation.run.type", values: { name: field.name, type: field.type } });
  }
  const unknown = Object.keys(values).filter((name) => !fields.some((field) => field.name === name));
  const issue: InputIssue | undefined = unknown.length ? { key: "automation.run.unknown", values: { names: unknown.join(", ") } } : undefined;
  if (new TextEncoder().encode(JSON.stringify(values)).length > 65536) return { values, errors, issue: { key: "automation.run.tooLarge" } };
  return { values, errors, issue };
}

export function jsonInputs(fields: FieldSpec[], raw: string): InputValidation {
  try {
    const value = parse(raw);
    return object(value) ? validateInputs(fields, value) : { values: {}, errors: new Map(), issue: { key: "automation.run.objectRequired" } };
  } catch {
    return { values: {}, errors: new Map(), issue: { key: "automation.run.jsonInvalid" } };
  }
}

export function tableInputs(fields: FieldSpec[], rows: InputRows): InputValidation {
  const values = Object.fromEntries(fields.flatMap(({ name, type }): [string, unknown][] => {
    if (!Object.hasOwn(rows, name)) return [];
    const value = rows[name];
    if (type === "string") return [[name, value]];
    if (!value.trim()) return [];
    try { return [[name, parse(value)]]; } catch { return [[name, value]]; }
  }));
  return validateInputs(fields, values);
}

export function validInputs(validation: InputValidation): boolean {
  return !validation.issue && validation.errors.size === 0;
}

/** 结果不确定时保留同一请求；明确拒绝的请求可以修改输入后重发。 */
export function rejectedRunRequest(error: unknown): boolean {
  return ["invalid", "unauthorized", "forbidden", "notFound", "conflict"].includes(classifyError(error));
}
