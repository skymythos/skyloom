import type { RunStepSummary } from "./contract";

/** 仅投影已记录的节点时间；进行中的节点只有起点，不推算实时耗时。 */
export function runTimeline(steps: Pick<RunStepSummary, "id" | "startedAt" | "finishedAt">[], createdAt?: string) {
  const spans = steps.flatMap((step) => {
    const start = Date.parse(step.startedAt ?? "");
    if (!Number.isFinite(start)) return [];
    const finished = Date.parse(step.finishedAt ?? "");
    const end = Number.isFinite(finished) && finished >= start ? finished : start;
    return [{ id: step.id, start, end }];
  });
  if (!spans.length) return null;
  const inputAt = Date.parse(createdAt ?? "");
  const start = Math.min(...spans.map((span) => span.start), Number.isFinite(inputAt) ? inputAt : Infinity);
  const end = Math.max(...spans.map((span) => span.end));
  const duration = Math.max(1, end - start);
  return { duration: end - start, spans: new Map(spans.map((span) => [span.id, {
    offset: (span.start - start) / duration * 100,
    width: (span.end - span.start) / duration * 100,
  }])) };
}
