/** 创建员工只能返回当前工作区的正式编辑入口；拒绝外站和跨工作区地址。 */
export function employeeCreationReturn(workspaceId: string, params: URLSearchParams): string | null {
  const raw = params.get("returnTo");
  if (!raw || !raw.startsWith(`/w/${encodeURIComponent(workspaceId)}/`) || raw.includes("\\") || /[\r\n]/.test(raw)) return null;
  const url = new URL(raw, "https://fusion.invalid");
  const prefix = `/w/${encodeURIComponent(workspaceId)}/`;
  if (
    url.origin !== "https://fusion.invalid" || !url.pathname.startsWith(prefix) ||
    !/^(?:agents\/flows\/|flows(?:\/|$)|worknodes(?:\/|$)|marketplace\/(?:worknodes|flows)(?:\/|$))/.test(url.pathname.slice(prefix.length))
  )
    return null;
  return url.pathname + url.search;
}
export function employeeCreationHref(workspaceId: string, returnTo: string, target: string): string {
  const route = new URL(returnTo, "https://fusion.invalid");
  for (const name of ["createdEmployee", "createdEmployeeRevision"]) route.searchParams.delete(name);
  route.searchParams.set("employeeTarget", target);
  const params = new URLSearchParams({ returnTo: route.pathname + route.search });
  return `/w/${encodeURIComponent(workspaceId)}/my-ai/agents/new?${params}`;
}
export function createdEmployeeReturn(workspaceId: string, params: URLSearchParams, employeeId: string, revision: number): string | null {
  const address = employeeCreationReturn(workspaceId, params);
  if (!address) return null;
  const url = new URL(address, "https://fusion.invalid");
  url.searchParams.set("createdEmployee", employeeId);
  url.searchParams.set("createdEmployeeRevision", String(revision));
  return url.pathname + url.search;
}
