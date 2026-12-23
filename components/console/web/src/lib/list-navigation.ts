import { useEffect } from "react";
import { useLocation, useNavigate } from "react-router-dom";

export const employeeListKeys = ["scope", "filter", "role", "q", "page", "pageSize"] as const;
export const knowledgeListKeys = ["tab", "folder", "q", "state", "source", "allFolders", "graph", "depth", "maxNodes"] as const;
export const observationListKeys = ["scope", "search", "range", "workload", "model", "status", "page", "metric", "from", "to"] as const;

type ListReturn = { pathname: string; search: string };
export type ListNavigationState = { consoleListReturn: ListReturn };

function limitedSearch(search: string, keys: readonly string[]) {
  const input = new URLSearchParams(search);
  const result = new URLSearchParams();
  for (const key of keys) {
    const value = input.get(key);
    if (value && value.length <= 2048) result.set(key, value);
  }
  return result.toString();
}

/** 返回上下文属于当前 history 条目；只恢复同一列表允许的字段，不递归携带来源地址。 */
export function listNavigationState(pathname: string, search: string, keys: readonly string[]): ListNavigationState {
  return { consoleListReturn: { pathname, search: limitedSearch(search, keys) } };
}

export function listReturnSearch(state: unknown, pathname: string, keys: readonly string[], fallback = "") {
  const candidate = (state as Partial<ListNavigationState> | null)?.consoleListReturn;
  if (candidate?.pathname === pathname && typeof candidate.search === "string") {
    return limitedSearch(candidate.search, keys);
  }
  return limitedSearch(fallback, keys);
}

export function useListReturn(pathname: string, keys: readonly string[], fallback = "", legacyKey?: string) {
  const location = useLocation();
  const navigate = useNavigate();
  const search = listReturnSearch(location.state, pathname, keys, fallback);
  const state = listNavigationState(pathname, search, keys);
  useEffect(() => {
    if (!legacyKey) return;
    const query = new URLSearchParams(location.search);
    if (!query.has(legacyKey)) return;
    query.delete(legacyKey);
    navigate({ pathname: location.pathname, search: query.size ? `?${query}` : "", hash: location.hash }, { replace: true, state });
  }, [legacyKey, location.pathname, location.search, location.hash, navigate, pathname, search]);
  return { href: `${pathname}${search ? `?${search}` : ""}`, state };
}
