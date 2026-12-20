import { isValidAgentRoleId } from "./agent-roles";
import { readResourceScope } from "./resource-scope";

/** 只携带员工市场的筛选与分页，避免详情和创建动作参数泄漏到返回地址。 */
export function employeeMarketSearch(params: URLSearchParams): URLSearchParams {
  const next = new URLSearchParams();
  const scope = readResourceScope(params);
  if (params.has("scope") && scope !== null) next.set("scope", scope);
  if (params.get("filter") === "mine" || (!params.has("filter") && (params.get("section") === "creations" || params.get("from") === "creations"))) next.set("filter", "mine");
  const role = params.get("role");
  if (role && (role === "uncategorized" || isValidAgentRoleId(role))) next.set("role", role);
  const query = params.get("q");
  if (query) next.set("q", query);
  const page = Number(params.get("page"));
  if (Number.isSafeInteger(page) && page > 1) next.set("page", String(page));
  const pageSize = Number(params.get("pageSize"));
  if ([5, 20, 50].includes(pageSize)) next.set("pageSize", String(pageSize));
  return next;
}

export function employeeMarketPath(workspaceId: string, params: URLSearchParams): string {
  const next = new URLSearchParams({ section: "market" });
  employeeMarketSearch(params).forEach((value, key) => next.set(key, value));
  return `/w/${encodeURIComponent(workspaceId)}/my-ai?${next}`;
}
