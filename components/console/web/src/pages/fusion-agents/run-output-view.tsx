import type { ReactNode } from "react";

/** 把 JSON 对象或数组从字符串里取出来。普通文本返回 null。 */
export function jsonDocument(value: unknown): Record<string, unknown> | unknown[] | null {
  const parsed = typeof value === "string" ? parseJsonText(value) : value;
  if (Array.isArray(parsed)) return parsed;
  if (parsed !== null && typeof parsed === "object") return parsed as Record<string, unknown>;
  return null;
}

function parseJsonText(text: string): unknown {
  const trimmed = text.trim();
  if (!trimmed.startsWith("{") && !trimmed.startsWith("[")) return null;
  try {
    return JSON.parse(trimmed) as unknown;
  } catch {
    return null;
  }
}

/** 运行结论。JSON 文档按字段展示，键不加引号；普通文本保持原文。 */
export function RunResultText({ text, prominent = false }: { text: string; prominent?: boolean }) {
  const document = jsonDocument(text);
  if (document) return <ReadableDocument value={document} prominent={prominent} />;
  const className = prominent ? "text-base font-semibold text-foreground" : "whitespace-pre-wrap text-sm text-foreground";
  return <p className={className}>{text}</p>;
}

export function ReadableDocument({ value, prominent = false }: { value: Record<string, unknown> | unknown[]; prominent?: boolean }) {
  if (Array.isArray(value)) return <ReadableList items={value} />;
  return <ReadableFields record={value} prominent={prominent} />;
}

function ReadableFields({ record, prominent }: { record: Record<string, unknown>; prominent: boolean }) {
  const entries = Object.entries(record);
  if (!entries.length) return <EmptyMark />;
  return (
    <dl className="grid gap-3">
      {entries.map(([key, item]) => (
        <div key={key} className="grid gap-0.5 border-b border-border pb-3 last:border-b-0 last:pb-0">
          <dt className="text-xs text-muted-foreground">{key}</dt>
          <dd className="min-w-0"><ReadableValue value={item} prominent={prominent} /></dd>
        </div>
      ))}
    </dl>
  );
}

function ReadableList({ items }: { items: unknown[] }) {
  if (!items.length) return <EmptyMark />;
  return (
    <ul className="grid list-disc gap-1 pl-4">
      {items.map((item, index) => (
        <li key={index} className="min-w-0"><ReadableValue value={item} /></li>
      ))}
    </ul>
  );
}

function ReadableValue({ value, prominent = false }: { value: unknown; prominent?: boolean }): ReactNode {
  const nested = jsonDocument(value);
  if (nested) return <ReadableDocument value={nested} />;
  if (value === null || value === undefined || value === "") return <EmptyMark />;
  const className = prominent ? "whitespace-pre-wrap text-base font-semibold text-foreground" : "whitespace-pre-wrap text-sm text-foreground";
  return <span className={className}>{String(value)}</span>;
}

function EmptyMark() {
  return <span className="text-sm text-muted-foreground">—</span>;
}
