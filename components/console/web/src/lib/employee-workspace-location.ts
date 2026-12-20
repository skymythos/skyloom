import { useEffect, useRef } from "react";
import { useLocation, useNavigate, type Location } from "react-router-dom";

export type EmployeeWorkspaceArea = "hired" | "market";

function employeeWorkspaceArea(pathname: string, search: string): EmployeeWorkspaceArea {
  const params = new URLSearchParams(search);
  if (params.has("employee")) return "hired";
  if (pathname.includes("/my-ai/agents/") || ["market", "creations"].includes(params.get("section") ?? "") || params.get("create") === "experience" || (params.has("operation") && !params.has("train"))) return "market";
  return "hired";
}

/** 两侧保留各自的路由和返回上下文；当前选中状态始终由 URL 决定。 */
export function useEmployeeWorkspaceLocation(workspaceId: string, search: string) {
  const location = useLocation();
  const navigate = useNavigate();
  const base = `/w/${encodeURIComponent(workspaceId)}/my-ai`;
  const skybot = `${base}?section=skybot`;
  const area = employeeWorkspaceArea(location.pathname, search);
  const last = useRef<Record<EmployeeWorkspaceArea, string | Location>>({ hired: skybot, market: `${base}?section=market` });
  useEffect(() => { last.current[area] = { ...location, search }; }, [area, location, search]);
  function select(next: string) {
    if (next !== "hired" && next !== "market") return;
    const target = last.current[next];
    if (typeof target === "string") navigate(target);
    else navigate(target, { state: target.state });
  }
  function retired(employeeId: string) {
    const hired = last.current.hired;
    if (typeof hired !== "string" && new URLSearchParams(hired.search).get("employee") === employeeId) last.current.hired = skybot;
    if (new URLSearchParams(search).get("employee") === employeeId) navigate(skybot);
  }
  return { area, select, retired, skybot };
}
