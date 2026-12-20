import type { GenerativeUINode, GenerativeUISpec } from "@assistant-ui/react";
import {
  FUSION_UI_CATALOG_VERSION,
  FUSION_UI_SCHEMA_VERSION,
  UI_ARTIFACT_LIMITS,
  createDiagnostic,
  type GenerativeUiDiagnostic,
  type GenerativeUiDiagnosticCode,
  type UiArtifactBinding,
  type UiArtifactView,
  type UiRenderView,
} from "./contract";
import { validateCatalogProps } from "./catalog";

/**
 * 生成式 UI 的纯校验层：Envelope 版本、载荷上限、组件目录、稳定 key 与 revision。
 *
 * 关键约束：
 * - 只有完整合法快照才返回 ok；半截 JSON、超限、未知组件、非法 props 都返回失败码。
 * - source / artifactId / contentRevision 一律取自宿主 binding；候选里的同名字段只
 *   用于记录协议诊断，绝不参与权限或版本判断。
 */

export type ArtifactValidation =
  | { ok: true; view: UiRenderView; diagnostics: GenerativeUiDiagnostic[] }
  | { ok: false; code: GenerativeUiDiagnosticCode; detail?: string; summary?: string; diagnostics: GenerativeUiDiagnostic[] };

type Frame = {
  path: string;
  nodeCount: number;
};

class SpecError extends Error {
  constructor(
    readonly code: GenerativeUiDiagnosticCode,
    readonly detail: string,
  ) {
    super(detail);
  }
}

export function utf8ByteLength(value: string): number {
  return new TextEncoder().encode(value).length;
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return false;
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

/** 确定性序列化，供同 revision 内容冲突判断使用；不用于生成节点 key。 */
export function stableStringify(value: unknown): string {
  if (value === null || typeof value === "number" || typeof value === "boolean") return JSON.stringify(value);
  if (typeof value === "string") return JSON.stringify(value);
  if (Array.isArray(value)) return `[${value.map((entry) => stableStringify(entry)).join(",")}]`;
  if (isPlainObject(value)) {
    const keys = Object.keys(value).sort();
    return `{${keys.map((key) => `${JSON.stringify(key)}:${stableStringify(value[key])}`).join(",")}}`;
  }
  // 已校验的 spec 只包含 JSON 值；其他类型直接抛出，避免把不可序列化值当成内容。
  throw new Error("stableStringify received a non-JSON value");
}

/** 32 位 FNV-1a；内容摘要用于 revision 冲突检测，不是节点稳定 key。 */
export function contentDigest(value: unknown): string {
  const text = stableStringify(value);
  let hash = 0x811c9dc5;
  for (let index = 0; index < text.length; index += 1) {
    hash ^= text.charCodeAt(index);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash.toString(16).padStart(8, "0");
}

const NODE_KEYS = new Set(["component", "key", "props", "children"]);

function validateNode(node: unknown, depth: number, path: string, frame: Frame, siblingKeys: Set<string>): GenerativeUINode {
  frame.nodeCount += 1;
  if (frame.nodeCount > UI_ARTIFACT_LIMITS.maxNodes) throw new SpecError("too_many_nodes", `${path} exceeds node limit`);
  if (depth > UI_ARTIFACT_LIMITS.maxDepth) throw new SpecError("too_deep", `${path} exceeds depth limit`);

  if (typeof node === "string") {
    if (utf8ByteLength(node) > UI_ARTIFACT_LIMITS.maxTextBytes) throw new SpecError("text_too_large", `${path} text is too large`);
    return node;
  }
  if (typeof node === "number") {
    if (!Number.isFinite(node)) throw new SpecError("invalid_node", `${path} number is not finite`);
    return node;
  }
  if (Array.isArray(node)) return validateNodeList(node, depth, path, frame, siblingKeys);
  if (!isPlainObject(node)) throw new SpecError("invalid_node", `${path} must be a node`);

  for (const key of Object.keys(node)) {
    if (!NODE_KEYS.has(key)) throw new SpecError("invalid_node", `${path} has unknown field`);
  }
  if (typeof node.component !== "string" || node.component.length === 0) throw new SpecError("invalid_node", `${path}.component is required`);
  if (typeof node.key !== "string" || node.key.length === 0) throw new SpecError("missing_key", `${path}.key is required`);
  if (node.key.length > UI_ARTIFACT_LIMITS.maxIdLength) throw new SpecError("invalid_key", `${path}.key is too long`);
  if (/^\d+$/.test(node.key)) throw new SpecError("invalid_key", `${path}.key cannot be a positional index`);
  if (/^[0-9a-f]{16,}$/i.test(node.key)) throw new SpecError("invalid_key", `${path}.key cannot be a content hash`);
  if (!/^[A-Za-z][A-Za-z0-9._:-]*$/.test(node.key)) throw new SpecError("invalid_key", `${path}.key is not a stable identifier`);
  if (siblingKeys.has(node.key)) throw new SpecError("duplicate_key", `${path} duplicates a sibling key`);
  siblingKeys.add(node.key);

  const props = validateCatalogProps(node.component, node.props, path);
  if (!props.ok) throw new SpecError(props.code, props.detail);

  const children: GenerativeUINode[] = node.children === undefined
    ? []
    : Array.isArray(node.children)
      ? [...validateNodeList(node.children, depth + 1, `${path}.children`, frame, new Set<string>())]
      : [validateNode(node.children, depth + 1, `${path}.children`, frame, new Set<string>())];

  return {
    component: node.component,
    key: node.key,
    ...(Object.keys(props.props).length > 0 ? { props: props.props } : {}),
    ...(children.length > 0 ? { children } : {}),
  };
}

function validateNodeList(nodes: readonly unknown[], depth: number, path: string, frame: Frame, siblingKeys: Set<string>): readonly GenerativeUINode[] {
  frame.nodeCount += 1;
  if (frame.nodeCount > UI_ARTIFACT_LIMITS.maxNodes) throw new SpecError("too_many_nodes", `${path} exceeds node limit`);
  if (depth > UI_ARTIFACT_LIMITS.maxDepth) throw new SpecError("too_deep", `${path} exceeds depth limit`);
  return nodes.map((node, index) => validateNode(node, depth, `${path}[${index}]`, frame, siblingKeys));
}

/** 校验组件树本身（原生 generative-ui Part 与 Envelope.spec 共用）。 */
export function validateSpecTree(spec: unknown): { ok: true; spec: GenerativeUISpec } | { ok: false; code: GenerativeUiDiagnosticCode; detail: string } {
  try {
    if (!isPlainObject(spec)) throw new SpecError("invalid_node", "spec must be an object");
    for (const key of Object.keys(spec)) {
      if (key !== "root") throw new SpecError("invalid_node", "spec has unknown field");
    }
    if (spec.root === undefined) throw new SpecError("invalid_node", "spec.root is required");
    const frame: Frame = { path: "spec", nodeCount: 0 };
    const root = Array.isArray(spec.root)
      ? validateNodeList(spec.root, 0, "spec.root", frame, new Set<string>())
      : validateNode(spec.root, 0, "spec.root", frame, new Set<string>());
    return { ok: true, spec: { root } };
  } catch (error) {
    if (error instanceof SpecError) return { ok: false, code: error.code, detail: error.detail };
    throw error;
  }
}

function parseCandidate(candidate: unknown): { ok: true; value: unknown } | { ok: false; code: GenerativeUiDiagnosticCode; detail: string } {
  if (typeof candidate === "string") {
    if (utf8ByteLength(candidate) > UI_ARTIFACT_LIMITS.maxPayloadBytes) {
      return { ok: false, code: "payload_too_large", detail: "candidate string exceeds payload limit" };
    }
    try {
      return { ok: true, value: JSON.parse(candidate) };
    } catch {
      // 半截 JSON 不挂载组件树，也不把截断内容当成摘要。
      return { ok: false, code: "invalid_json", detail: "candidate is not complete JSON" };
    }
  }
  return { ok: true, value: candidate };
}

function checkPayload(candidate: unknown): { ok: true } | { ok: false; code: GenerativeUiDiagnosticCode; detail: string } {
  let serialized: string;
  try {
    serialized = stableStringify(candidate);
  } catch {
    return { ok: false, code: "invalid_candidate", detail: "candidate is not JSON" };
  }
  if (utf8ByteLength(serialized) > UI_ARTIFACT_LIMITS.maxPayloadBytes) {
    return { ok: false, code: "payload_too_large", detail: "candidate exceeds payload limit" };
  }
  return { ok: true };
}

function readSummary(candidate: Record<string, unknown>): string | undefined {
  if (typeof candidate.summary !== "string") return undefined;
  if (utf8ByteLength(candidate.summary) > UI_ARTIFACT_LIMITS.maxSummaryBytes) return undefined;
  return candidate.summary;
}

/** 候选自报 source / artifactId / revision 只记录协议诊断；真正生效的永远是宿主绑定值。 */
function selfReportedDiagnostics(candidate: Record<string, unknown>, binding: UiArtifactBinding): GenerativeUiDiagnostic[] {
  const diagnostics: GenerativeUiDiagnostic[] = [];
  const source = isPlainObject(candidate.source) ? candidate.source : undefined;
  const sourceKeys = source ? [...new Set([...Object.keys(source), ...Object.keys(binding.source)])] : [];
  const sourceDiffers = sourceKeys.some((key) => source?.[key] !== binding.source[key as keyof typeof binding.source]);
  const artifactDiffers = candidate.artifactId !== undefined && candidate.artifactId !== binding.artifactId;
  if (artifactDiffers || sourceDiffers) {
    diagnostics.push(createDiagnostic("invalid_candidate", binding, "candidate self-reported identity ignored"));
  }
  if (candidate.contentRevision !== undefined && candidate.contentRevision !== binding.contentRevision) {
    diagnostics.push(createDiagnostic("invalid_candidate", binding, "candidate self-reported revision ignored"));
  }
  return diagnostics;
}

export type ArtifactMode = "envelope" | "native" | "persisted";

/**
 * 校验一个待展示候选。
 *
 * - `envelope`：候选必须显式声明 `schemaVersion: "fusion.ui/1"` 与
 *   `catalogVersion: "fusion.console/1"`，并使用宿主绑定的 contentRevision。
 * - `native`：候选来自 assistant-ui 原生 `generative-ui` Part，只有 spec；
 *   revision 仍仅由宿主提供，没有就按无 revision 的投影渲染。
 */
export function validateArtifactCandidate(candidate: unknown, binding: UiArtifactBinding, mode: ArtifactMode): ArtifactValidation {
  const parsed = parseCandidate(candidate);
  if (!parsed.ok) return { ok: false, code: parsed.code, detail: parsed.detail, diagnostics: [createDiagnostic(parsed.code, binding, parsed.detail)] };
  const payload = checkPayload(parsed.value);
  if (!payload.ok) return { ok: false, code: payload.code, detail: payload.detail, diagnostics: [createDiagnostic(payload.code, binding, payload.detail)] };
  if (!isPlainObject(parsed.value)) {
    return { ok: false, code: "invalid_candidate", detail: "candidate must be an object", diagnostics: [createDiagnostic("invalid_candidate", binding)] };
  }

  const record = parsed.value;
  const diagnostics: GenerativeUiDiagnostic[] = [];
  let summary = "";

  // 宿主绑定身份必须完整：缺失 scope/workspace/message 或 artifactId 越界时拒绝挂载。
  if (
    typeof binding.artifactId !== "string" || binding.artifactId.trim().length === 0 || binding.artifactId.length > UI_ARTIFACT_LIMITS.maxIdLength
    || typeof binding.source?.scopeKey !== "string" || binding.source.scopeKey.trim().length === 0
    || typeof binding.source?.workspaceId !== "string" || binding.source.workspaceId.trim().length === 0
    || typeof binding.source?.messageId !== "string" || binding.source.messageId.trim().length === 0
  ) {
    const detail = "host-bound artifact identity is incomplete";
    return { ok: false, code: "invalid_candidate", detail, diagnostics: [createDiagnostic("invalid_candidate", binding, detail)] };
  }

  if (mode !== "native") {
    // 版本不匹配时仍可展示候选摘要；摘要只是纯文本，不构成对 schema 的接受。
    summary = readSummary(record) ?? "";
    if (record.schemaVersion !== FUSION_UI_SCHEMA_VERSION) {
      const detail = "unsupported schema version";
      return { ok: false, code: "unsupported_schema", detail, summary, diagnostics: [createDiagnostic("unsupported_schema", binding, detail)] };
    }
    if (record.catalogVersion !== FUSION_UI_CATALOG_VERSION) {
      const detail = "unsupported catalog version";
      return { ok: false, code: "unsupported_catalog", detail, summary, diagnostics: [createDiagnostic("unsupported_catalog", binding, detail)] };
    }
    if (mode === "envelope" && (!Number.isSafeInteger(binding.contentRevision) || (binding.contentRevision ?? -1) < 0)) {
      const detail = "envelope requires a host-bound content revision";
      return { ok: false, code: "unbound_content_revision", detail, summary, diagnostics: [createDiagnostic("unbound_content_revision", binding, detail)] };
    }
    diagnostics.push(...selfReportedDiagnostics(record, binding));
  }

  const spec = validateSpecTree(record.spec);
  if (!spec.ok) {
    return { ok: false, code: spec.code, detail: spec.detail, summary, diagnostics: [...diagnostics, createDiagnostic(spec.code, binding, spec.detail)] };
  }

  const view: UiRenderView = {
    schemaVersion: FUSION_UI_SCHEMA_VERSION,
    artifactId: binding.artifactId,
    source: binding.source,
    catalogVersion: FUSION_UI_CATALOG_VERSION,
    ...(binding.contentRevision !== undefined ? { contentRevision: binding.contentRevision } : {}),
    summary,
    spec: spec.spec,
  };
  return { ok: true, view, diagnostics };
}

export function artifactDigest(view: { summary: string; spec: GenerativeUISpec }): string {
  return contentDigest({ summary: view.summary, spec: view.spec });
}

export type ArtifactRevisionState = {
  view: UiRenderView;
  revision: number;
  digest: string;
};

export type ArtifactRevisionDecision =
  | { action: "mount"; view: UiRenderView; revision: number; digest: string; diagnostic?: GenerativeUiDiagnostic }
  | { action: "reuse"; view: UiRenderView; revision: number; digest: string }
  | { action: "ignore"; view: UiRenderView; revision: number; digest: string }
  | { action: "conflict"; view: UiRenderView; revision: number; digest: string; diagnostic: GenerativeUiDiagnostic };

/**
 * 同一 artifact 的 revision 归约：只接受更高 revision 的完整快照。
 *
 * - 更高 revision：挂载新快照。
 * - 相同 revision 且内容一致：复用已有快照，不重挂载。
 * - 相同 revision 但内容不同：保留最后合法版本并记录协议错误。
 * - 更低 revision：忽略。
 */
export function reduceArtifactRevision(
  previous: ArtifactRevisionState | undefined,
  next: { view: UiRenderView; revision?: number; digest: string },
  binding: UiArtifactBinding,
): ArtifactRevisionDecision {
  const revision = next.revision ?? 0;
  if (!previous || previous.view.artifactId !== next.view.artifactId) {
    return { action: "mount", view: next.view, revision, digest: next.digest };
  }
  if (revision > previous.revision) return { action: "mount", view: next.view, revision, digest: next.digest };
  if (revision < previous.revision) return { action: "ignore", view: previous.view, revision: previous.revision, digest: previous.digest };
  if (next.digest === previous.digest) return { action: "reuse", view: previous.view, revision: previous.revision, digest: previous.digest };
  return {
    action: "conflict",
    view: previous.view,
    revision: previous.revision,
    digest: previous.digest,
    diagnostic: createDiagnostic("revision_conflict", binding, "same revision with different content; keeping last valid snapshot"),
  };
}

/** 展示用：把完整 Envelope 校验结果收敛为视图；失败时保留摘要与诊断编号。 */
export type GenerativeUiFailure = {
  code: GenerativeUiDiagnosticCode;
  detail?: string;
  summary?: string;
  diagnostics: GenerativeUiDiagnostic[];
  artifactId: string;
  source: UiArtifactBinding["source"];
  catalogVersion: string;
};

export function toFailure(validation: Extract<ArtifactValidation, { ok: false }>, binding: UiArtifactBinding): GenerativeUiFailure {
  return {
    code: validation.code,
    ...(validation.detail ? { detail: validation.detail } : {}),
    ...(validation.summary ? { summary: validation.summary } : {}),
    diagnostics: validation.diagnostics,
    artifactId: binding.artifactId,
    source: binding.source,
    catalogVersion: FUSION_UI_CATALOG_VERSION,
  };
}

/** 完整 Envelope 校验的便捷入口；宿主可用它构造可回放的展示视图。 */
export function createArtifactView(candidate: unknown, binding: UiArtifactBinding): { ok: true; artifact: UiArtifactView; diagnostics: GenerativeUiDiagnostic[] } | { ok: false; failure: GenerativeUiFailure } {
  const validation = validateArtifactCandidate(candidate, binding, "envelope");
  if (!validation.ok) return { ok: false, failure: toFailure(validation, binding) };
  return { ok: true, artifact: { ...validation.view, contentRevision: validation.view.contentRevision ?? 0 }, diagnostics: validation.diagnostics };
}
