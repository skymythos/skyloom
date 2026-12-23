import { useQuery } from "@tanstack/react-query";
import type { GitConnectorEntry } from "../components/git-connector-select";
import { getUserGitCredentials, listGitConnectors, listWorkspaceConnectorDefinitions } from "./http-api";
import { credentialStatus } from "../pages/connector-catalog";
import { connectorKeys } from "../pages/connector-types";

export type GitRepositoryDraft = { id: string; connectorId: string; repository: string; directoryName?: string };
export type GitBindingDraft = GitRepositoryDraft;

/** 按需读取工作区 Git 连接器与当前用户凭据，未展开仓库选择器前可保持禁用以避免首屏多余请求。 */
export function useGitCatalog(workspaceId: string, userId: string, supplied?: GitConnectorEntry[], enabled = true) {
  const active = supplied === undefined && enabled;
  const git = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors, enabled: active, retry: false });
  const credentials = useQuery({ queryKey: connectorKeys.git(userId), queryFn: () => getUserGitCredentials(), enabled: active, retry: false });
  const governance = useQuery({ queryKey: ["governance", workspaceId, "connectors"], queryFn: () => listWorkspaceConnectorDefinitions(workspaceId), enabled: active, retry: false });
  const entries: GitConnectorEntry[] = supplied ?? (git.data ?? []).filter(site => site.enabled && governance.isSuccess && governance.data.find(item => item.id === `git-${site.id}`)?.exposed !== false).map(site => {
    const credential = credentials.data?.find(item => item.connectorId === site.id);
    return { id: `git:${site.id}`, name: site.name, description: site.baseUrl, kind: "git", site, credential, status: credentialStatus(git.isError ? { status: "error" } : credentials, credential) };
  });
  return { entries, loading: active && [git, credentials, governance].some(query => query.isPending), failed: active && [git, credentials, governance].some(query => query.isError), retry: () => { void git.refetch(); void credentials.refetch(); void governance.refetch(); } };
}
