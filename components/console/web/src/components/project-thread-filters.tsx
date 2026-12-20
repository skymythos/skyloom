import { useEffect, useState, type Dispatch, type SetStateAction } from "react";
import { useQuery } from "@tanstack/react-query";
import type { ChatProjectThread } from "../api/chat-projects";
import { listAgentRuntimeCatalog } from "../lib/http-api";
import { threadBoardColumn, threadOverview, type ThreadBoardColumn } from "../lib/project-thread-overview";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { useI18n } from "./use-i18n";

export const threadColumns: ThreadBoardColumn[] = ["discussion", "todo", "progress", "blocked", "review", "done"];
export type ThreadFilters = { search: string; repository: string; status: string; archive: string; executor: string; owner: string; blocker: string; updated: string };
const defaults: ThreadFilters = { search: "", repository: "all", status: "all", archive: "active", executor: "all", owner: "all", blocker: "all", updated: "all" };

/** 会话存储可能来自旧版本或被损坏，只恢复当前筛选合同接受的字符串。 */
function restoredFilters(value: unknown): ThreadFilters {
  const next = { ...defaults };
  if (!value || typeof value !== "object" || Array.isArray(value)) return next;
  const fields = value as Record<string, unknown>;
  for (const key of Object.keys(defaults) as (keyof ThreadFilters)[]) {
    if (typeof fields[key] === "string") next[key] = fields[key];
  }
  if (!["all", ...threadColumns, "cancelled"].includes(next.status)) next.status = defaults.status;
  if (!["all", "active", "archived"].includes(next.archive)) next.archive = defaults.archive;
  if (!["all", "1", "7"].includes(next.updated)) next.updated = defaults.updated;
  return next;
}

export function useThreadFilters(key: string) {
  const [filters, setFilters] = useState<ThreadFilters>(() => {
    try { return restoredFilters(JSON.parse(sessionStorage.getItem(key) ?? "{}")); } catch { return { ...defaults }; }
  });
  useEffect(() => { try { sessionStorage.setItem(key, JSON.stringify(filters)); } catch { /* 当前面板继续使用内存筛选。 */ } }, [key, filters]);
  return { filters, setFilters, resetFilters: () => setFilters({ ...defaults }), filtered: Object.keys(defaults).some(key => filters[key as keyof ThreadFilters] !== defaults[key as keyof ThreadFilters]) };
}

export function matchesThreadFilters(thread: ChatProjectThread, filters: ThreadFilters) {
  const search = filters.search.trim().toLocaleLowerCase();
  return `${thread.title}\n${thread.objective}`.toLocaleLowerCase().includes(search) && matchesSelections(thread, filters) && matchesRange(thread, filters);
}
function matchesSelections(thread: ChatProjectThread, filters: ThreadFilters) {
  const blocker = threadOverview(thread)?.blocker;
  const selections = [[filters.status, threadBoardColumn(thread)], [filters.executor, thread.runtimeId], [filters.owner, blocker?.owner], [filters.blocker, blocker?.code || blocker?.reason]];
  return selections.every(([selected, value]) => selected === "all" || selected === value);
}
function matchesRange(thread: ChatProjectThread, filters: ThreadFilters) {
  const repository = filters.repository === "all" || thread.repositories.some(repository => repository.path === filters.repository);
  const archive = filters.archive === "all" || Boolean(thread.archived) === (filters.archive === "archived");
  const updated = filters.updated === "all" || Date.parse(thread.updatedAt) >= Date.now() - Number(filters.updated) * 86400000;
  return repository && archive && updated;
}

export function ProjectThreadFilters({ workspaceId, items, filters, onChange, onReset, expanded = true }: { workspaceId: string; expanded?: boolean; items: ChatProjectThread[]; filters: ThreadFilters; onChange: Dispatch<SetStateAction<ThreadFilters>>; onReset: () => void }) {
  const { t } = useI18n();
  const runtimes = useQuery({ queryKey: ["agent-runtime-catalog", workspaceId], queryFn: () => listAgentRuntimeCatalog(workspaceId), retry: false });
  const repositories = [...new Map(items.flatMap(thread => thread.repositories).map(repository => [repository.path, repository])).values()];
  const executors = [...new Set(items.flatMap(thread => thread.runtimeId ? [thread.runtimeId] : []))];
  const owners = [...new Set(items.flatMap(thread => { const owner = threadOverview(thread)?.blocker?.owner; return owner ? [owner] : []; }))];
  const blockers = [...new Set(items.flatMap(thread => { const blocker = threadOverview(thread)?.blocker; const value = blocker?.code || blocker?.reason; return value ? [value] : []; }))];
  const summaries = [
    filters.repository !== "all" && `${t("chat.threads.filter.repository")}: ${repositories.find(item => item.path === filters.repository)?.name ?? filters.repository}`,
    filters.status !== "all" && `${t("chat.threads.filter.status")}: ${t(`chat.threads.column.${filters.status}` as `chat.threads.column.${ThreadBoardColumn}`)}`,
    filters.archive !== "active" && `${t("chat.threads.filter.archive")}: ${t(filters.archive === "archived" ? "chat.threads.filter.archived" : "chat.threads.filter.all")}`,
    filters.executor !== "all" && `${t("chat.threads.filter.executor")}: ${runtimes.data?.find(runtime => runtime.runtimeId === filters.executor)?.displayName ?? filters.executor}`,
    filters.owner !== "all" && `${t("chat.threads.owner")}: ${filters.owner}`,
    filters.blocker !== "all" && `${t("chat.threads.filter.blocker")}: ${filters.blocker}`,
    filters.updated !== "all" && `${t("chat.threads.filter.updated")}: ${t(filters.updated === "1" ? "chat.threads.filter.lastDay" : "chat.threads.filter.lastWeek")}`,
  ].filter(Boolean);
  return <div className="shrink-0 space-y-3 border-b border-border p-3" aria-label={t("chat.threads.filters")}>
    <Input aria-label={t("chat.threads.search")} placeholder={t("chat.threads.search")} value={filters.search} onChange={event => onChange(current => ({ ...current, search: event.target.value }))} className="text-xs" />
    {!expanded && (summaries.length > 0 || filters.search) && <div className="flex flex-wrap items-center gap-2 text-xs">{summaries.map(value => <span key={String(value)}>{value}</span>)}<Button size="xs" variant="ghost" onClick={onReset}>{t("chat.threads.clearFilters")}</Button></div>}
    {expanded && <><div className="grid grid-cols-2 gap-2">
      <div className="space-y-1"><span className="block text-xs text-muted-foreground">{t("chat.threads.filter.repository")}</span><SelectControl ariaLabel={t("chat.threads.filter.repository")} value={filters.repository} placeholder={t("chat.threads.filter.repository")} options={[{ value: "all", label: t("chat.threads.filter.allRepositories") }, ...repositories.map(repository => ({ value: repository.path, label: repository.name }))]} onChange={repository => onChange(current => ({ ...current, repository }))} triggerClassName="min-w-0 text-xs" /></div>
      <div className="space-y-1"><span className="block text-xs text-muted-foreground">{t("chat.threads.filter.status")}</span><SelectControl ariaLabel={t("chat.threads.filter.status")} value={filters.status} placeholder={t("chat.threads.filter.status")} options={[{ value: "all", label: t("chat.threads.filter.allStatuses") }, ...[...threadColumns, "cancelled" as const].map(column => ({ value: column, label: t(`chat.threads.column.${column}`) }))]} onChange={status => onChange(current => ({ ...current, status }))} triggerClassName="min-w-0 text-xs" /></div>
      <div className="space-y-1"><span className="block text-xs text-muted-foreground">{t("chat.threads.filter.archive")}</span><SelectControl ariaLabel={t("chat.threads.filter.archive")} value={filters.archive} placeholder={t("chat.threads.filter.archive")} options={[{ value: "active", label: t("chat.threads.filter.active") }, { value: "archived", label: t("chat.threads.filter.archived") }, { value: "all", label: t("chat.threads.filter.all") }]} onChange={archive => onChange(current => ({ ...current, archive }))} triggerClassName="min-w-0 text-xs" /></div>
    </div>
    <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">{t("chat.threads.filter.more")}</summary><div className="mt-3 grid grid-cols-2 gap-2">
      <div className="space-y-1"><span className="block text-xs text-muted-foreground">{t("chat.threads.filter.executor")}</span><SelectControl ariaLabel={t("chat.threads.filter.executor")} value={filters.executor} placeholder={t("chat.threads.filter.executor")} options={[{ value: "all", label: t("chat.threads.filter.allExecutors") }, ...executors.map(value => ({ value, label: runtimes.data?.find(runtime => runtime.runtimeId === value)?.displayName ?? value }))]} onChange={executor => onChange(current => ({ ...current, executor }))} triggerClassName="min-w-0 text-xs" /></div>
      <div className="space-y-1"><span className="block text-xs text-muted-foreground">{t("chat.threads.owner")}</span><SelectControl ariaLabel={t("chat.threads.owner")} value={filters.owner} placeholder={t("chat.threads.owner")} options={[{ value: "all", label: t("chat.threads.filter.allOwners") }, ...owners.map(value => ({ value, label: value }))]} onChange={owner => onChange(current => ({ ...current, owner }))} triggerClassName="min-w-0 text-xs" /></div>
      <div className="space-y-1"><span className="block text-xs text-muted-foreground">{t("chat.threads.filter.blocker")}</span><SelectControl ariaLabel={t("chat.threads.filter.blocker")} value={filters.blocker} placeholder={t("chat.threads.filter.blocker")} options={[{ value: "all", label: t("chat.threads.filter.allBlockers") }, ...blockers.map(value => ({ value, label: value }))]} onChange={blocker => onChange(current => ({ ...current, blocker }))} triggerClassName="min-w-0 text-xs" /></div>
      <div className="space-y-1"><span className="block text-xs text-muted-foreground">{t("chat.threads.filter.updated")}</span><SelectControl ariaLabel={t("chat.threads.filter.updated")} value={filters.updated} placeholder={t("chat.threads.filter.updated")} options={[{ value: "all", label: t("chat.threads.filter.anyTime") }, { value: "1", label: t("chat.threads.filter.lastDay") }, { value: "7", label: t("chat.threads.filter.lastWeek") }]} onChange={updated => onChange(current => ({ ...current, updated }))} triggerClassName="min-w-0 text-xs" /></div>
    </div></details>
    <Button size="xs" variant="ghost" onClick={onReset}>{t("chat.threads.clearFilters")}</Button></>}
  </div>;
}
