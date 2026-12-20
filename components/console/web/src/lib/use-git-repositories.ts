import { useQueries } from "@tanstack/react-query";
import { listGitRepositories } from "./http-api";
import type { GitConnector } from "./types";

// 各站点独立加载，局部失败不隐藏其他站点的仓库，选择结果保留凭据归属。
export function useGitRepositories(connectors: GitConnector[]) {
  const queries = useQueries({ queries: connectors.map((connector) => ({
    queryKey: ["git-repositories", connector.id],
    queryFn: () => listGitRepositories(connector.id),
    retry: false,
  })) });
  const repositories = queries.flatMap((query, index) => (query.data ?? []).map((repository) => ({ ...repository, connectorId: connectors[index].id })));
  return {
    repositories,
    isLoading: repositories.length === 0 && queries.some((query) => query.isLoading),
    isFetching: queries.some((query) => query.isFetching),
    isError: queries.some((query) => query.isError),
    refetch: () => Promise.allSettled(queries.map((query) => query.refetch())),
  };
}
