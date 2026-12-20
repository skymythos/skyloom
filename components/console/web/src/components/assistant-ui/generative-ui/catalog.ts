import { UI_ARTIFACT_LIMITS, type GenerativeUiDiagnosticCode } from "./contract";

/**
 * 组件目录 V1 的纯数据合同。
 *
 * 目录只登记本文件列出的领域组件：不反射全部 TDesign 导出，也不把任意 props
 * 透传给 DOM。每个组件显式校验枚举、文本、资源身份与兄弟 key，未知 prop 直接
 * 判定快照不合法（完整合法快照才允许挂载）。
 */
export const CATALOG_COMPONENT_NAMES = [
  "Stack",
  "Row",
  "Summary",
  "Metric",
  "Status",
  "KeyValue",
  "ResourceList",
  "Comparison",
  "Evidence",
  "Timeline",
  "Progress",
] as const;

export type CatalogComponentName = (typeof CATALOG_COMPONENT_NAMES)[number];

export type CatalogPropValidation =
  | { ok: true; props: Record<string, unknown> }
  | { ok: false; code: GenerativeUiDiagnosticCode; detail: string };

class CatalogPropError extends Error {
  constructor(
    readonly detail: string,
    readonly code: GenerativeUiDiagnosticCode = "invalid_props",
  ) {
    super(detail);
  }
}

type PropBag = {
  path: string;
  values: Record<string, unknown>;
  used: Set<string>;
};

const ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;
const STABLE_KEY_PATTERN = /^[A-Za-z][A-Za-z0-9._:-]{0,127}$/;
const UNSAFE_SCHEME = /^(?:javascript|data|vbscript|file):/i;

function fail(message: string): never {
  throw new CatalogPropError(message);
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

function byteLength(text: string): number {
  return new TextEncoder().encode(text).length;
}

function readBag(value: unknown, path: string): PropBag {
  if (value === undefined) return { path, values: {}, used: new Set() };
  if (!isPlainObject(value)) fail(`${path} must be an object`);
  const keys = Object.keys(value);
  if (keys.length > UI_ARTIFACT_LIMITS.maxPropsPerNode) fail(`${path} has too many props`);
  for (const key of keys) {
    if (key === "__proto__" || key === "constructor" || key === "prototype") fail(`${path} has unsafe prop name`);
  }
  return { path, values: value, used: new Set() };
}

/** 资源引用只接受宿主可解析的稳定 ID，不接受任意 URL 或内部路径。 */
function resourceRef(value: unknown, where: string): string {
  if (typeof value !== "string" || !ID_PATTERN.test(value) || UNSAFE_SCHEME.test(value) || value.includes("://")) {
    fail(`${where} must be a stable resource id`);
  }
  return value;
}

/** 稳定 key 禁止位置索引、随机串或文本 hash：必须是语义化标识，且不能是长 hex 摘要。 */
function stableKey(value: unknown, where: string): string {
  if (typeof value !== "string" || !STABLE_KEY_PATTERN.test(value)) fail(`${where} must be a stable key`);
  if (/^\d+$/.test(value) || /^[0-9a-f]{16,}$/i.test(value)) fail(`${where} cannot be an index or content hash`);
  return value;
}

function text(value: unknown, where: string, maxBytes: number, required = false): string | undefined {
  if (value === undefined) {
    if (required) fail(`${where} is required`);
    return undefined;
  }
  if (typeof value !== "string") fail(`${where} must be a string`);
  if (value.includes("\u0000")) fail(`${where} contains a control character`);
  if (byteLength(value) > maxBytes) throw new CatalogPropError(`${where} is too large`, "text_too_large");
  return value;
}

function numberValue(value: unknown, where: string, min: number, max: number, required = false): number | undefined {
  if (value === undefined) {
    if (required) fail(`${where} is required`);
    return undefined;
  }
  if (typeof value !== "number" || !Number.isFinite(value) || value < min || value > max) fail(`${where} is out of range`);
  return value;
}

function enumValue<T extends string>(value: unknown, where: string, allowed: readonly T[], required = false): T | undefined {
  if (value === undefined) {
    if (required) fail(`${where} is required`);
    return undefined;
  }
  if (typeof value !== "string" || !(allowed as readonly string[]).includes(value)) fail(`${where} is not an allowed value`);
  return value as T;
}

function arrayValue(value: unknown, where: string, maxItems: number, required = false): unknown[] {
  if (value === undefined) {
    if (required) fail(`${where} is required`);
    return [];
  }
  if (!Array.isArray(value)) fail(`${where} must be an array`);
  if (value.length > maxItems) fail(`${where} has too many entries`);
  return value;
}

function takeProp(bag: PropBag, key: string): unknown {
  bag.used.add(key);
  return bag.values[key];
}

function entryBag(value: unknown, where: string): PropBag {
  if (!isPlainObject(value)) fail(`${where} must be an object`);
  return readBag(value, where);
}

function finishBag(bag: PropBag) {
  for (const key of Object.keys(bag.values)) {
    if (!bag.used.has(key)) fail(`${bag.path} has unknown prop "${key}"`);
  }
}

function gapProp(bag: PropBag): "none" | "small" | "medium" | "large" | undefined {
  return enumValue(takeProp(bag, "gap"), `${bag.path}.gap`, ["none", "small", "medium", "large"] as const);
}

type PropValidator = (value: unknown, path: string) => Record<string, unknown>;

const validateStack: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const direction = enumValue(takeProp(bag, "direction"), `${path}.direction`, ["row", "column"] as const);
  const gap = gapProp(bag);
  finishBag(bag);
  return { ...(direction !== undefined ? { direction } : {}), ...(gap !== undefined ? { gap } : {}) };
};

const validateRow: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const gap = gapProp(bag);
  finishBag(bag);
  return { ...(gap !== undefined ? { gap } : {}) };
};

const validateSummary: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const title = text(takeProp(bag, "title"), `${path}.title`, 2 * 1024, true)!;
  const body = text(takeProp(bag, "text"), `${path}.text`, UI_ARTIFACT_LIMITS.maxTextBytes, true)!;
  finishBag(bag);
  return { title, text: body };
};

const METRIC_TONES = ["neutral", "positive", "warning", "negative"] as const;

const validateMetric: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const label = text(takeProp(bag, "label"), `${path}.label`, 1024, true)!;
  const rawValue = takeProp(bag, "value");
  const numeric = typeof rawValue === "number" ? numberValue(rawValue, `${path}.value`, -1e15, 1e15, true) : undefined;
  const textual = typeof rawValue === "string" ? text(rawValue, `${path}.value`, 2048, true) : undefined;
  if (numeric === undefined && textual === undefined) fail(`${path}.value must be a string or finite number`);
  const unit = text(takeProp(bag, "unit"), `${path}.unit`, 64);
  const tone = enumValue(takeProp(bag, "tone"), `${path}.tone`, METRIC_TONES);
  finishBag(bag);
  return {
    label,
    value: numeric ?? textual,
    ...(unit !== undefined ? { unit } : {}),
    ...(tone !== undefined ? { tone } : { tone: "neutral" }),
  };
};

const STATUS_TONES = ["neutral", "info", "success", "warning", "danger", "unknown"] as const;

const validateStatus: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const label = text(takeProp(bag, "label"), `${path}.label`, 1024, true)!;
  const tone = enumValue(takeProp(bag, "tone"), `${path}.tone`, STATUS_TONES);
  finishBag(bag);
  return { label, ...(tone !== undefined ? { tone } : { tone: "neutral" }) };
};

const validateKeyValue: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const rawItems = arrayValue(takeProp(bag, "items"), `${path}.items`, 32, true);
  const items = rawItems.map((item, index) => {
    const itemPath = `${path}.items[${index}]`;
    const itemBag = entryBag(item, itemPath);
    const key = stableKey(takeProp(itemBag, "key"), `${itemPath}.key`);
    const label = text(takeProp(itemBag, "label"), `${itemPath}.label`, 1024, true)!;
    const content = text(takeProp(itemBag, "value"), `${itemPath}.value`, 4096, true)!;
    const span = numberValue(takeProp(itemBag, "span"), `${itemPath}.span`, 1, 4);
    finishBag(itemBag);
    return { key, label, value: content, ...(span !== undefined ? { span } : {}) };
  });
  const seen = new Set<string>();
  for (const item of items) {
    if (seen.has(item.key)) fail(`${path}.items has duplicate key`);
    seen.add(item.key);
  }
  finishBag(bag);
  return { items };
};

const validateResourceList: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const rawItems = arrayValue(takeProp(bag, "items"), `${path}.items`, 64, true);
  const items = rawItems.map((item, index) => {
    const itemPath = `${path}.items[${index}]`;
    const itemBag = entryBag(item, itemPath);
    const id = resourceRef(takeProp(itemBag, "id"), `${itemPath}.id`);
    const type = text(takeProp(itemBag, "type"), `${itemPath}.type`, 64, true)!;
    const label = text(takeProp(itemBag, "label"), `${itemPath}.label`, 1024, true)!;
    const description = text(takeProp(itemBag, "description"), `${itemPath}.description`, 2048);
    finishBag(itemBag);
    return { id, type, label, ...(description !== undefined ? { description } : {}) };
  });
  const seen = new Set<string>();
  for (const item of items) {
    if (seen.has(item.id)) fail(`${path}.items has duplicate resource id`);
    seen.add(item.id);
  }
  finishBag(bag);
  return { items };
};

const validateComparison: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const title = text(takeProp(bag, "title"), `${path}.title`, 2 * 1024);
  const rawColumns = arrayValue(takeProp(bag, "columns"), `${path}.columns`, 8, true);
  const columns = rawColumns.map((column, index) => {
    const columnPath = `${path}.columns[${index}]`;
    const columnBag = entryBag(column, columnPath);
    const id = resourceRef(takeProp(columnBag, "id"), `${columnPath}.id`);
    const columnTitle = text(takeProp(columnBag, "title"), `${columnPath}.title`, 1024, true)!;
    finishBag(columnBag);
    return { id, title: columnTitle };
  });
  const columnIds = new Set<string>();
  for (const column of columns) {
    if (columnIds.has(column.id)) fail(`${path}.columns has duplicate id`);
    columnIds.add(column.id);
  }
  const rawRows = arrayValue(takeProp(bag, "rows"), `${path}.rows`, 64, true);
  const rows = rawRows.map((row, index) => {
    const rowPath = `${path}.rows[${index}]`;
    const rowBag = entryBag(row, rowPath);
    const id = resourceRef(takeProp(rowBag, "id"), `${rowPath}.id`);
    const rawCells = arrayValue(takeProp(rowBag, "cells"), `${rowPath}.cells`, 8, true);
    if (rawCells.length !== columns.length) fail(`${rowPath}.cells length must match columns`);
    const cells = rawCells.map((cell, cellIndex) => text(cell, `${rowPath}.cells[${cellIndex}]`, 4096, true)!);
    finishBag(rowBag);
    return { id, cells };
  });
  const rowIds = new Set<string>();
  for (const row of rows) {
    if (rowIds.has(row.id)) fail(`${path}.rows has duplicate id`);
    rowIds.add(row.id);
  }
  finishBag(bag);
  return { columns, rows, ...(title !== undefined ? { title } : {}) };
};

const validateEvidence: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const rawItems = arrayValue(takeProp(bag, "items"), `${path}.items`, 32, true);
  const items = rawItems.map((item, index) => {
    const itemPath = `${path}.items[${index}]`;
    const itemBag = entryBag(item, itemPath);
    const id = resourceRef(takeProp(itemBag, "id"), `${itemPath}.id`);
    const label = text(takeProp(itemBag, "label"), `${itemPath}.label`, 1024, true)!;
    const note = text(takeProp(itemBag, "note"), `${itemPath}.note`, 2048);
    finishBag(itemBag);
    return { id, label, ...(note !== undefined ? { note } : {}) };
  });
  finishBag(bag);
  return { items };
};

const TIMELINE_STATES = ["pending", "running", "done", "failed", "unknown"] as const;

const validateTimeline: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const title = text(takeProp(bag, "title"), `${path}.title`, 2 * 1024);
  const rawSteps = arrayValue(takeProp(bag, "steps"), `${path}.steps`, 32, true);
  const steps = rawSteps.map((step, index) => {
    const stepPath = `${path}.steps[${index}]`;
    const stepBag = entryBag(step, stepPath);
    const id = stableKey(takeProp(stepBag, "id"), `${stepPath}.id`);
    const label = text(takeProp(stepBag, "label"), `${stepPath}.label`, 1024, true)!;
    const description = text(takeProp(stepBag, "description"), `${stepPath}.description`, 2048);
    const status = enumValue(takeProp(stepBag, "status"), `${stepPath}.status`, TIMELINE_STATES);
    finishBag(stepBag);
    return { id, label, ...(description !== undefined ? { description } : {}), ...(status !== undefined ? { status } : { status: "unknown" }) };
  });
  finishBag(bag);
  return { steps, ...(title !== undefined ? { title } : {}) };
};

const validateProgress: PropValidator = (value, path) => {
  const bag = readBag(value, path);
  const label = text(takeProp(bag, "label"), `${path}.label`, 1024);
  const percentage = numberValue(takeProp(bag, "value"), `${path}.value`, 0, 100, true)!;
  const status = enumValue(takeProp(bag, "status"), `${path}.status`, TIMELINE_STATES);
  finishBag(bag);
  return { value: percentage, ...(label !== undefined ? { label } : {}), ...(status !== undefined ? { status } : { status: "unknown" }) };
};

const CATALOG_VALIDATORS: Record<CatalogComponentName, PropValidator> = {
  Stack: validateStack,
  Row: validateRow,
  Summary: validateSummary,
  Metric: validateMetric,
  Status: validateStatus,
  KeyValue: validateKeyValue,
  ResourceList: validateResourceList,
  Comparison: validateComparison,
  Evidence: validateEvidence,
  Timeline: validateTimeline,
  Progress: validateProgress,
};

export function isCatalogComponentName(name: string): name is CatalogComponentName {
  return (CATALOG_COMPONENT_NAMES as readonly string[]).includes(name);
}

/**
 * 校验并规范化一个组件节点的 props。未知 prop、错误枚举、超长文本或不安全资源
 * 引用都会让整个快照不合法；返回值只含目录声明的字段，可直接传给目录组件。
 */
export function validateCatalogProps(name: string, value: unknown, path: string): CatalogPropValidation {
  if (!isCatalogComponentName(name)) {
    return { ok: false, code: "unknown_component", detail: `${path} has unknown component` };
  }
  try {
    return { ok: true, props: CATALOG_VALIDATORS[name](value, `${path}.props`) };
  } catch (error) {
    if (error instanceof CatalogPropError) return { ok: false, code: error.code, detail: error.detail };
    throw error;
  }
}
