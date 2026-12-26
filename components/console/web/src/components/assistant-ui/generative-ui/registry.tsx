import { Card, Descriptions, Progress, Space, Steps, Tag } from "tdesign-react";
import type { ComponentType, ReactNode } from "react";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../ui/table";
import type { CatalogComponentName } from "./catalog";

/**
 * 组件目录 V1 的 TDesign 视觉实现。
 *
 * 这里的 props 全部来自 catalog.ts 的规范化结果：只含领域数据，没有事件回调、
 * 任意 URL、任意 HTML 或透传 props。目录不接受宿主以外的注册来源，也不反射
 * 全部 TDesign 导出。
 */

type Gap = "none" | "small" | "medium" | "large";

const GAP_PX: Record<Gap, number> = { none: 0, small: 8, medium: 12, large: 16 };

type LayoutProps = { gap?: Gap; children?: ReactNode };
type StackProps = LayoutProps & { direction?: "row" | "column" };

function Stack({ direction = "column", gap = "medium", children }: StackProps) {
  return (
    <Space direction={direction === "row" ? "horizontal" : "vertical"} size={GAP_PX[gap]} breakLine className="w-full min-w-0 items-stretch">
      {children}
    </Space>
  );
}

function Row({ gap = "medium", children }: LayoutProps) {
  return (
    <Space direction="horizontal" size={GAP_PX[gap]} breakLine className="w-full min-w-0 items-center">
      {children}
    </Space>
  );
}

function Summary({ title, text }: { title: string; text: string }) {
  return (
    <Card size="small" title={<span className="text-sm font-medium text-foreground">{title}</span>} className="min-w-0">
      <p className="whitespace-pre-wrap break-words text-sm leading-6 text-foreground [overflow-wrap:anywhere]">{text}</p>
    </Card>
  );
}

const METRIC_TONE_CLASS: Record<string, string> = {
  neutral: "text-foreground",
  positive: "text-success",
  warning: "text-warning",
  negative: "text-destructive",
};

function Metric({ label, value, unit, tone = "neutral" }: { label: string; value: string | number; unit?: string; tone?: string }) {
  return (
    <Card size="small" className="min-w-0">
      <div className="text-xs text-muted-foreground">{label}</div>
      <div className={`mt-1 break-words text-lg font-semibold tabular-nums ${METRIC_TONE_CLASS[tone] ?? METRIC_TONE_CLASS.neutral}`}>
        {String(value)}
        {unit ? <span className="ml-1 text-xs font-normal text-muted-foreground">{unit}</span> : null}
      </div>
    </Card>
  );
}

const STATUS_THEME: Record<string, "default" | "primary" | "success" | "warning" | "danger"> = {
  neutral: "default",
  info: "primary",
  success: "success",
  warning: "warning",
  danger: "danger",
  unknown: "warning",
};

function Status({ label, tone = "neutral" }: { label: string; tone?: string }) {
  return (
    <Tag theme={STATUS_THEME[tone] ?? "default"} variant="light" className="min-w-0 max-w-full break-words">
      {label}
    </Tag>
  );
}

type KeyValueItem = { key: string; label: string; value: string; span?: number };

function KeyValue({ items }: { items: KeyValueItem[] }) {
  return (
    <Descriptions
      size="small"
      column={1}
      colon
      items={items.map((item) => ({ label: item.label, content: <span className="whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{item.value}</span>, ...(item.span !== undefined ? { span: item.span } : {}) }))}
    />
  );
}

type ResourceItem = { id: string; type: string; label: string; description?: string };

/** 列标识属于数据字段名，不进界面文案目录；表头直接使用稳定字段名。 */
const RESOURCE_COLUMNS = [
  { colKey: "label", field: "label" },
  { colKey: "type", field: "type" },
  { colKey: "description", field: "description" },
] as const;

function ResourceList({ items }: { items: ResourceItem[] }) {
  return (
    <Table stickyColumns="none" className="text-xs">
      <TableHeader>
        <TableRow>
          {RESOURCE_COLUMNS.map((column) => (
            <TableHead key={column.colKey}>{column.field}</TableHead>
          ))}
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => (
          <TableRow key={item.id}>
            <TableCell className="max-w-48 truncate">{item.label}</TableCell>
            <TableCell className="max-w-32 truncate">{item.type}</TableCell>
            <TableCell className="max-w-64 truncate">{item.description ?? ""}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

type ComparisonColumn = { id: string; title: string };
type ComparisonRow = { id: string; cells: string[] };

function Comparison({ title, columns, rows }: { title?: string; columns: ComparisonColumn[]; rows: ComparisonRow[] }) {
  return (
    <Card size="small" title={title} className="min-w-0">
      <Table stickyColumns="none" className="text-xs">
        <TableHeader>
          <TableRow>
            {columns.map((column) => (
              <TableHead key={column.id}>{column.title}</TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow key={row.id}>
              {columns.map((column, index) => (
                <TableCell key={column.id} className="max-w-48 truncate">{row.cells[index] ?? ""}</TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Card>
  );
}

type EvidenceItem = { id: string; label: string; note?: string };

function Evidence({ items }: { items: EvidenceItem[] }) {
  return (
    <div className="min-w-0" data-testid="generative-evidence">
      {items.map((item) => (
        <div key={item.id} className="flex min-w-0 flex-wrap items-baseline gap-2 border-b border-border py-1 last:border-b-0">
          <Tag size="small" variant="outline" className="shrink-0">{item.id}</Tag>
          <span className="min-w-0 break-words text-sm text-foreground [overflow-wrap:anywhere]">{item.label}</span>
          {item.note ? <span className="min-w-0 break-words text-xs text-muted-foreground [overflow-wrap:anywhere]">{item.note}</span> : null}
        </div>
      ))}
    </div>
  );
}

type TimelineStep = { id: string; label: string; description?: string; status?: string };

const STEP_STATUS: Record<string, "default" | "process" | "finish" | "error"> = {
  pending: "default",
  running: "process",
  done: "finish",
  failed: "error",
  unknown: "default",
};

function Timeline({ title, steps }: { title?: string; steps: TimelineStep[] }) {
  // 只读步骤条仍需一个存在的 current value，避免 TDesign 回退到索引后报"value 不存在"。
  const current = steps.find((step) => step.status === "running") ?? steps[steps.length - 1] ?? steps[0];
  return (
    <Card size="small" title={title} className="min-w-0">
      <Steps
        layout="vertical"
        readOnly
        current={current?.id}
        options={steps.map((step) => ({
          value: step.id,
          title: step.label,
          status: STEP_STATUS[step.status ?? "unknown"] ?? "default",
          content: (
            <Space size={6} breakLine>
              {step.description ? <span className="break-words text-xs text-muted-foreground [overflow-wrap:anywhere]">{step.description}</span> : null}
              {step.status === "unknown" ? <Tag size="small" variant="light" theme="warning">{step.status}</Tag> : null}
            </Space>
          ),
        }))}
      />
    </Card>
  );
}

const PROGRESS_STATUS: Record<string, "success" | "error" | "warning" | "active" | undefined> = {
  pending: undefined,
  running: "active",
  done: "success",
  failed: "error",
  unknown: undefined,
};

function ProgressBlock({ label, value, status = "unknown" }: { label?: string; value: number; status?: string }) {
  return (
    <div className="min-w-0" data-testid="generative-progress">
      {label || status === "unknown" ? (
        <div className="mb-1 flex min-w-0 items-center gap-2">
          {label ? <span className="min-w-0 break-words text-xs text-muted-foreground [overflow-wrap:anywhere]">{label}</span> : null}
          {status === "unknown" ? <Tag size="small" variant="light" theme="warning">{status}</Tag> : null}
        </div>
      ) : null}
      <Progress percentage={value} status={PROGRESS_STATUS[status] ?? undefined} theme="line" />
    </div>
  );
}

/** 目录组件白名单：只暴露领域组件，不注册全部 TDesign 导出。 */
export const GENERATIVE_UI_COMPONENTS: Record<CatalogComponentName, ComponentType<any>> = {
  Stack,
  Row,
  Summary,
  Metric,
  Status,
  KeyValue,
  ResourceList,
  Comparison,
  Evidence,
  Timeline,
  Progress: ProgressBlock,
};
