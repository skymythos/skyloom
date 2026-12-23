import type { ManagedAgentReference } from "./contract";

/** 节点用量，与 OpenAPI CoworkUsage 一致。 */
export interface RunUsageSummary {
  inputTokens: number;
  outputTokens: number;
  costMicros: number;
  costKnown: boolean;
}

/** 运行详情中的单步投影（label 为 i18n 键）。 */
export interface RunStepSummary {
  managedAgentRef?: ManagedAgentReference;
  executionDigest?: string;
  id: string;
  name: string;
  status: string;
  label: string;
  error?: string;
  usage?: RunUsageSummary;
  /** 节点配置上的模型。 */
  configuredModel?: string;
  /** 实际执行使用的模型。 */
  model?: string;
  attempt: number;
  startedAt?: string;
  finishedAt?: string;
  durationMillis?: number;
  output?: Record<string, unknown> & { result?: unknown; files?: unknown[] };
  attempts?: { id?: string; generation?: number; number: number; status: string; model?: string; error?: string; output?: unknown; at?: string; atIso?: string }[];
}

/** Run 详情页触发来源卡片。 */
export type RunTriggerSourceKind = "manual" | "schedule" | "webhook" | "event" | "api" | "trial";

export interface RunTriggerSource {
  kind: RunTriggerSourceKind;
  eventId?: string;
  tokenId?: string;
}
