import type { GenerativeUISpec } from "@assistant-ui/react";

/**
 * Fusion 生成式 UI 的版本化展示合同。
 *
 * 该 Envelope 是**前端展示合同**，不是后端持久格式：宿主从已授权的消息 / 工具结果
 * 构造它，模型只能提供 spec 候选与可选 summary。source、artifactId、revision 与
 * 目录版本一律由宿主绑定，不接受模型自报。
 */
export const FUSION_UI_SCHEMA_VERSION = "fusion.ui/1" as const;
export const FUSION_UI_CATALOG_VERSION = "fusion.console/1" as const;

export type FusionUiSchemaVersion = typeof FUSION_UI_SCHEMA_VERSION;
export type FusionUiCatalogVersion = typeof FUSION_UI_CATALOG_VERSION;

/** 来源身份；scope 规则沿用各入口原有的完整隔离键，不用可选 conversationId 取代它。 */
export type UiArtifactSource = {
  scopeKey: string;
  workspaceId: string;
  conversationId?: string;
  messageId: string;
  turnId?: string;
  toolCallId?: string;
};

/**
 * 宿主绑定的展示身份。模型候选中的同名字段不被读取：
 * 权限与版本顺序只能来自当前认证上下文和持久消息投影。
 */
export type UiArtifactBinding = {
  artifactId: string;
  source: UiArtifactSource;
  /**
   * 同一 artifact 的内容版本顺序。仅表示展示顺序，不是审批 revision，
   * 也不是 SSE cursor；时间戳 / 索引不能作为它的替代。
   */
  contentRevision?: number;
};

/** 已通过校验、可以挂载的 artifact。 */
export type UiArtifactView = {
  schemaVersion: FusionUiSchemaVersion;
  artifactId: string;
  source: UiArtifactSource;
  catalogVersion: FusionUiCatalogVersion;
  contentRevision: number;
  summary: string;
  spec: GenerativeUISpec;
};

/** 原生 `generative-ui` Part 没有 Envelope；挂载时只补宿主身份，不伪造 revision。 */
export type UiRenderView = {
  schemaVersion: FusionUiSchemaVersion;
  artifactId: string;
  source: UiArtifactSource;
  catalogVersion: FusionUiCatalogVersion;
  contentRevision?: number;
  summary: string;
  spec: GenerativeUISpec;
};

/** 工程限制初值；后端结构化 spec 生产者可复用同一版本校验。 */
export const UI_ARTIFACT_LIMITS = {
  /** 解码后 UTF-8 载荷上限。 */
  maxPayloadBytes: 128 * 1024,
  /** 组件树节点上限（含文本叶子）。 */
  maxNodes: 256,
  /** 组件树最大深度；超过即阻断本 artifact。 */
  maxDepth: 12,
  /** 单个文本节点 / 文本 prop 的 UTF-8 上限。 */
  maxTextBytes: 32 * 1024,
  /** summary 的 UTF-8 上限。 */
  maxSummaryBytes: 4 * 1024,
  /** 单个节点 props 的 key 数量上限。 */
  maxPropsPerNode: 16,
  /** 兄弟 key 或 artifact 标识的长度上限。 */
  maxIdLength: 128,
} as const;

/** 稳定的诊断编号；用于前端降级与日志，不含敏感原始工具参数。 */
export type GenerativeUiDiagnosticCode =
  | "invalid_candidate"
  | "invalid_json"
  | "payload_too_large"
  | "too_many_nodes"
  | "too_deep"
  | "text_too_large"
  | "unsupported_schema"
  | "unsupported_catalog"
  | "invalid_node"
  | "missing_key"
  | "invalid_key"
  | "duplicate_key"
  | "unknown_component"
  | "invalid_props"
  | "unbound_content_revision"
  | "revision_conflict"
  | "render_error";

export type GenerativeUiDiagnostic = {
  code: GenerativeUiDiagnosticCode;
  artifactId?: string;
  messageId?: string;
  scopeKey?: string;
  turnId?: string;
  toolCallId?: string;
  catalogVersion?: string;
  /** 结构性说明：路径与组件名，绝不包含原始工具参数正文。 */
  detail?: string;
};

export function createDiagnostic(
  code: GenerativeUiDiagnosticCode,
  binding: Pick<UiArtifactBinding, "artifactId"> & { source?: Partial<UiArtifactSource> },
  detail?: string,
): GenerativeUiDiagnostic {
  return {
    code,
    artifactId: binding.artifactId || undefined,
    messageId: binding.source?.messageId,
    scopeKey: binding.source?.scopeKey,
    turnId: binding.source?.turnId,
    toolCallId: binding.source?.toolCallId,
    catalogVersion: FUSION_UI_CATALOG_VERSION,
    ...(detail ? { detail: detail.slice(0, 240) } : {}),
  };
}
