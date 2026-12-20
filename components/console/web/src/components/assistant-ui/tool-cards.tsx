import { Card, Descriptions, Tag } from "tdesign-react";
import type { ComponentType, ReactNode } from "react";
import { agentToolStatus } from "../../lib/agent-tool-status";
import { useI18n } from "../use-i18n";

/**
 * G1：已知只读工具结果的 TDesign 卡片登记表。
 *
 * 重要边界：卡片只接收已持久化的展示数据（toolCallId / toolName / args / result /
 * status），**没有任何执行回调**；挂载与历史回放都不会重新执行工具，也不会注册
 * 自动执行 handler。同一 toolCallId 的重复事件由消息 Part 渲染入口按身份去重。
 */

export type ToolCallUiStatus = "running" | "completed" | "failed" | "pending" | "cancelled" | "unknown";

export type ToolCardProps = {
  toolCallId: string;
  toolName: string;
  args: unknown;
  result: unknown;
  status: ToolCallUiStatus;
  messageId: string;
  /**
   * 宿主提供的追加只读详情（例如原入口的「加载完整输出」分页器）。
   * 卡片本身不解析它、也不因此注册任何动作；用于让既有入口在换成 TDesign 卡后不丢能力。
   */
  detail?: ReactNode;
  /** 宿主保留原始可复制详情，避免二次摘要重复显示。 */
  detailOnly?: boolean;
};

export type ToolCardComponent = ComponentType<ToolCardProps>;

export type ToolCardRegistry = Readonly<{
  get: (toolName: string) => ToolCardComponent | undefined;
  names: () => readonly string[];
}>;

const STATUS_TAG_THEME: Record<string, "default" | "primary" | "success" | "warning" | "danger"> = {
  completed: "success",
  failed: "danger",
  running: "primary",
  pending: "warning",
  cancelled: "default",
  unknown: "warning",
};

const MAX_PREVIEW_CHARS = 8 * 1024;

function asRecord(value: unknown): Record<string, unknown> | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return undefined;
  return value as Record<string, unknown>;
}

function asText(value: unknown, maxLength = 2048): string | undefined {
  if (typeof value !== "string" || value.trim().length === 0) return undefined;
  return value.length > maxLength ? value.slice(0, maxLength) : value;
}

function asStringList(value: unknown, maxItems = 16): string[] {
  if (!Array.isArray(value)) return [];
  return value
    .filter((entry): entry is string => typeof entry === "string" && entry.trim().length > 0)
    .slice(0, maxItems);
}

function jsonPreview(value: unknown): { text: string; truncated: boolean } {
  if (value === undefined) return { text: "", truncated: false };
  let text: string;
  try {
    text = JSON.stringify(value, null, 2) ?? String(value);
  } catch {
    text = String(value);
  }
  if (text.length <= MAX_PREVIEW_CHARS) return { text, truncated: false };
  return { text: text.slice(0, MAX_PREVIEW_CHARS), truncated: true };
}

/** 把 Part / 消息状态收敛为展示状态；无 result 且无权威状态时保持"未知"。 */
export function toolCallStatus(
  part: { result?: unknown; isError?: boolean; isPreliminary?: boolean },
  messageStatusType?: string,
): ToolCallUiStatus {
  if (part.isError === true || messageStatusType === "incomplete") return "failed";
  if (part.isPreliminary === true) return "running";
  if (messageStatusType === "requires-action") return "unknown";
  if (part.result !== undefined) return "completed";
  if (messageStatusType === "running") return "running";
  return "unknown";
}

function StatusTag({ status }: { status: ToolCallUiStatus }) {
  const { t } = useI18n();
  const presentation = agentToolStatus(status, t);
  return (
    <Tag size="small" variant="light" theme={STATUS_TAG_THEME[presentation.state] ?? "warning"} className="shrink-0">
      {presentation.label}
    </Tag>
  );
}

function ToolJsonSection({ label, value }: { label: string; value: unknown }) {
  const { t } = useI18n();
  const preview = jsonPreview(value);
  if (!preview.text) return null;
  return (
    <section className="mt-2 min-w-0">
      <div className="mb-1 text-xs text-muted-foreground">{label}</div>
      <pre className="max-h-40 min-w-0 overflow-auto overscroll-contain rounded-md bg-surface-subtle p-2 font-mono text-2xs leading-5 text-foreground">
        <code>{preview.text}</code>
      </pre>
      {preview.truncated ? <p className="mt-1 text-2xs text-muted-foreground">{t("chat.agentToolActivity.theCurrentOutputPreviewIsTruncated")}</p> : null}
    </section>
  );
}

/** 未登记工具的只读兜底卡：保留工具名、状态、调用 ID、参数与结果。 */
export function GenericToolCard({ toolName, toolCallId, args, result, status, detail, detailOnly }: ToolCardProps) {
  const { t } = useI18n();
  if (detailOnly) return <div className="min-w-0" data-testid="tool-card" data-tool-call-id={toolCallId} data-tool-name={toolName} data-tool-status={status}><Card size="small" className="min-w-0">{detail}</Card></div>;
  return (
    <div className="min-w-0" data-testid="tool-card" data-tool-call-id={toolCallId} data-tool-name={toolName}>
      <Card size="small" className="min-w-0">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="min-w-0 break-all font-mono text-xs text-foreground">{toolName}</span>
          <StatusTag status={status} />
        </div>
        <ToolJsonSection label={t("chat.agentToolActivity.input")} value={args} />
        <ToolJsonSection label={t("chat.agentToolActivity.output")} value={result} />
        {detail ? <div className="mt-2 min-w-0" data-testid="tool-card-detail">{detail}</div> : null}
        <div className="mt-2 break-all font-mono text-2xs text-muted-foreground">{t("chat.agentToolActivity.callID", { value1: toolCallId })}</div>
      </Card>
    </div>
  );
}

type DeskField = { key: string; value: string };

/** 只读 "页内资源诊断" 结果字段；label 使用稳定字段名，避免与领域文案耦合。 */
const RESOURCE_FIELD_KEYS = ["kind", "id", "outcome", "revision", "failureCategory"] as const;

function resourceFields(result: Record<string, unknown> | undefined, args: Record<string, unknown> | undefined): DeskField[] {
  const fields: DeskField[] = [];
  for (const key of RESOURCE_FIELD_KEYS) {
    const value = asText(result?.[key], 512) ?? (key === "kind" || key === "id" ? asText(args?.[key], 512) : undefined);
    if (value) fields.push({ key, value });
  }
  return fields;
}

/**
 * assistant_page_resource 的只读诊断卡。
 * 结果来自控制面已授权的资源诊断投影；卡片只呈现，不解析也不触发任何动作。
 */
function AssistantPageResourceCard({ toolName, toolCallId, args, result, status, detail, detailOnly }: ToolCardProps) {
  const { t } = useI18n();
  if (detailOnly) return <GenericToolCard toolName={toolName} toolCallId={toolCallId} messageId="" args={args} result={result} status={status} detail={detail} detailOnly />;
  const resultRecord = asRecord(result);
  const argsRecord = asRecord(args);
  const title = asText(resultRecord?.title, 512) ?? toolName;
  const reason = asText(resultRecord?.reason, 4096);
  const nextSteps = asStringList(resultRecord?.nextSteps);
  const fields = resourceFields(resultRecord, argsRecord);

  const fieldsDetail: ReactNode = fields.length > 0 ? (
    <Descriptions size="small" column={1} colon items={fields.map((field) => ({ label: field.key, content: <span className="break-all font-mono text-xs">{field.value}</span> }))} />
  ) : null;

  return (
    <div className="min-w-0" data-testid="tool-card" data-tool-call-id={toolCallId} data-tool-name={toolName} data-tool-status={status}>
      <Card
        size="small"
        className="min-w-0"
        header={
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="min-w-0 break-words text-sm font-medium text-foreground [overflow-wrap:anywhere]">{title}</span>
            <StatusTag status={status} />
          </div>
        }
      >
        {fieldsDetail}
        {reason ? <p className="mt-2 break-words text-sm leading-5 text-foreground [overflow-wrap:anywhere]">{reason}</p> : null}
        {nextSteps.length > 0 ? (
          <ol className="mt-2 list-decimal space-y-1 pl-5 text-sm leading-5 text-foreground">
            {nextSteps.map((step, index) => <li key={`${index}:${step.slice(0, 32)}`} className="break-words [overflow-wrap:anywhere]">{step}</li>)}
          </ol>
        ) : null}
        {detail ? <div className="mt-2 min-w-0" data-testid="tool-card-detail">{detail}</div> : null}
        <div className="mt-2 break-all font-mono text-2xs text-muted-foreground">{t("chat.agentToolActivity.callID", { value1: toolCallId })}</div>
      </Card>
    </div>
  );
}

function normalizeToolName(toolName: string): string {
  return toolName.replace(/__[A-Za-z0-9._-]+$/, "");
}

/** 按 tool name 登记的只读卡；同时支持带版本后缀的运行时工具名。 */
export function createToolCardRegistry(entries: Record<string, ToolCardComponent>): ToolCardRegistry {
  const normalized = new Map<string, ToolCardComponent>(Object.entries(entries));
  return {
    get(toolName) {
      const trimmed = toolName.trim();
      return normalized.get(trimmed) ?? normalized.get(normalizeToolName(trimmed));
    },
    names: () => [...normalized.keys()],
  };
}

export const DEFAULT_TOOL_CARD_REGISTRY: ToolCardRegistry = createToolCardRegistry({
  "assistant_page_resource__v1": AssistantPageResourceCard,
  assistant_page_resource: AssistantPageResourceCard,
});

/** 解析卡片；未登记的工具使用只读兜底卡，绝不渲染可执行动作。 */
export function resolveToolCard(registry: ToolCardRegistry | undefined, toolName: string): ToolCardComponent {
  return registry?.get(toolName) ?? GenericToolCard;
}
