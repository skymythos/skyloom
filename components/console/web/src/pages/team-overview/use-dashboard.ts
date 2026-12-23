import { useConsoleStateQuery as useQuery } from "../../components/console-state-provider";
import { getWorkOverview } from "../../api/work-overview";
import { listChatProjects } from "../../api/chat-projects";
import { getWorkspaceObservability } from "../../lib/observability-api";
import { getDashboardEmployees, getDashboardMergeRequests, validateRunReport, type DashboardWindow } from "./dashboard-data";
/** 四类来源分别读取；查询键绑定 Workspace、当前用户和窗口，避免跨身份复用业务缓存。 */
export function useDashboard(input: DashboardWindow, userId: string, timezone: string) {
  const key = ["team-dashboard", input.workspaceId, userId];
  const enabled = Boolean(input.workspaceId && userId);
  const previous = { ...input, from: new Date(Date.parse(input.from) - (Date.parse(input.to) - Date.parse(input.from))).toISOString(), to: input.from };
  const runs = useQuery({ queryKey: [...key, "runs", input, timezone], queryFn: async ({ signal }) => validateRunReport(await getWorkspaceObservability({ ...input, timezone, scope: "team", bucket: "day" }, signal)), retry: false, enabled });
  const previousRuns = useQuery({ queryKey: [...key, "runs", previous, timezone], queryFn: async ({ signal }) => validateRunReport(await getWorkspaceObservability({ ...previous, timezone, scope: "team", bucket: "day" }, signal)), retry: false, enabled });
  const work = useQuery({ queryKey: [...key, "work", input], queryFn: ({ signal }) => getWorkOverview(input.workspaceId, { ...input, page: 1, size: 5 }, signal), retry: false, enabled });
  const previousWork = useQuery({ queryKey: [...key, "work", previous], queryFn: ({ signal }) => getWorkOverview(input.workspaceId, { ...previous, page: 1, size: 5 }, signal), retry: false, enabled });
  const employees = useQuery({ queryKey: [...key, "employees", input], queryFn: ({ signal }) => getDashboardEmployees(input, signal), retry: false, enabled });
  const mr = useQuery({ queryKey: [...key, "mr", input], queryFn: ({ signal }) => getDashboardMergeRequests({ ...input, page: 1, size: 5 }, signal), retry: false, enabled });
  const projects = useQuery({ queryKey: [...key, "projects"], queryFn: () => listChatProjects(input.workspaceId), retry: false, enabled });
  return { runs, previousRuns, work, previousWork, employees, mr, projects };
}
export type DashboardSources = ReturnType<typeof useDashboard>;
