const managedPath = (workspaceId: string) => `/w/${encodeURIComponent(workspaceId)}/agents/managed/new`;

export function managedEmployeeCreateHref(workspaceId: string, employeeId: string) {
  return `${managedPath(workspaceId)}?${new URLSearchParams({ method: "form", employeeId })}`;
}

export function managedAutomationCreateHref(workspaceId: string, returnTo: string, flowId: string, nodeId: string) {
  return `${managedPath(workspaceId)}?${new URLSearchParams({ method: "form", returnTo, flowId, nodeId })}`;
}

export function managedAutomationLink(workspaceId: string, params: URLSearchParams) {
  const returnTo = params.get("returnTo");
  const flowId = params.get("flowId");
  const nodeId = params.get("nodeId");
  if (!returnTo || !flowId || !nodeId) return null;
  const prefix = `/w/${encodeURIComponent(workspaceId)}/agents/flows/`;
  const pathname = returnTo.split("?")[0];
  if (pathname !== `${prefix}new` && pathname !== `${prefix}${encodeURIComponent(flowId)}`) return null;
  return { returnTo, flowId, nodeId };
}
