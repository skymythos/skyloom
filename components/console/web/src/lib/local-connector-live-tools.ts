import type { LocalConnectorJobEntry } from "../lib/local-connector-api";
import type { ACPProjection, ACPTool } from "../components/agent-acp-frames";

function isLocalExecTool(tool: ACPTool): boolean {
  const signature = `${tool.title} ${tool.kind ?? ""}`.toLowerCase();
  return signature.includes("local_connector_exec");
}

function isRunningToolStatus(status?: string): boolean {
  const normalized = (status ?? "").trim().toLowerCase();
  return normalized === "" || normalized === "running" || normalized === "in_progress" || normalized === "pending";
}

function parseExecInput(input?: string): { command?: string; args: string[] } | null {
  if (!input) return null;
  try {
    const parsed = JSON.parse(input) as { command?: unknown; args?: unknown };
    if (typeof parsed.command !== "string" || !parsed.command.trim()) return null;
    const args = Array.isArray(parsed.args)
      ? parsed.args.filter((item): item is string => typeof item === "string")
      : [];
    return { command: parsed.command.trim(), args };
  } catch {
    return null;
  }
}

function sameStringArray(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((value, index) => value === b[index]);
}

function formatLiveJobContent(job: LocalConnectorJobEntry): string | undefined {
  const parts: string[] = [];
  if (job.stdoutTail) parts.push(`[stdout]\n${job.stdoutTail}`);
  if (job.stderrTail) parts.push(`[stderr]\n${job.stderrTail}`);
  if (job.errorMessage) parts.push(`[error]\n${job.errorMessage}`);
  if (parts.length === 0) return undefined;
  return parts.join("\n\n");
}

function findMatchingJob(tool: ACPTool, candidates: readonly LocalConnectorJobEntry[]): LocalConnectorJobEntry | undefined {
  const parsed = parseExecInput(tool.input);
  if (!parsed?.command) {
    return candidates.find((job) => job.state === "running") ?? candidates[0];
  }
  const exact = candidates.filter(
    (job) => job.command === parsed.command && sameStringArray(job.args ?? [], parsed.args),
  );
  if (exact.length > 0) {
    return exact.find((job) => job.state === "running") ?? exact[0];
  }
  const byCommand = candidates.filter((job) => job.command === parsed.command);
  return byCommand.find((job) => job.state === "running") ?? byCommand[0];
}

/** 将控制面实时心跳同步到的本机命令尾部输出注入仍在运行且尚无终态回执的 local_connector_exec 工具卡片。 */
export function enrichProjectionsWithLiveLocalJobs(
  projections: ReadonlyMap<string, ACPProjection>,
  jobs: readonly LocalConnectorJobEntry[],
): ReadonlyMap<string, ACPProjection> {
  if (jobs.length === 0 || projections.size === 0) return projections;
  const jobsByTurn = new Map<string, LocalConnectorJobEntry[]>();
  for (const job of jobs) {
    if (!job.turnId) continue;
    const list = jobsByTurn.get(job.turnId);
    if (list) list.push(job);
    else jobsByTurn.set(job.turnId, [job]);
  }
  if (jobsByTurn.size === 0) return projections;

  let changed = false;
  const next = new Map<string, ACPProjection>();
  for (const [turnId, projection] of projections) {
    const turnJobs = jobsByTurn.get(turnId);
    if (!turnJobs?.length) {
      next.set(turnId, projection);
      continue;
    }
    let turnChanged = false;
    const patchedByToolId = new Map<string, ACPTool>();
    const nextTools = projection.tools.map((tool) => {
      if (!isLocalExecTool(tool) || !isRunningToolStatus(tool.status) || tool.content) return tool;
      const match = findMatchingJob(tool, turnJobs);
      if (!match) return tool;
      const liveContent = formatLiveJobContent(match);
      if (!liveContent) return tool;
      turnChanged = true;
      const patched: ACPTool = { ...tool, content: liveContent, truncated: true };
      patchedByToolId.set(tool.id, patched);
      return patched;
    });
    if (!turnChanged) {
      next.set(turnId, projection);
      continue;
    }
    changed = true;
    const nextItems = projection.items.map((item) =>
      item.type === "tool" && patchedByToolId.has(item.tool.id)
        ? { ...item, tool: patchedByToolId.get(item.tool.id)! }
        : item,
    );
    next.set(turnId, { ...projection, tools: nextTools, items: nextItems });
  }
  return changed ? next : projections;
}
