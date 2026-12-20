import { useQuery } from "@tanstack/react-query";
import { colleagueApi } from "./colleague-api";
import { colleagueQueryKey, type ColleagueScope, type Employee } from "../store/colleague-store";

/** 市场用完整授权目录识别已有雇佣，后续分页中的绑定也不能被当作未雇佣。 */
export function useEmployeeMarketHires(scope: ColleagueScope) {
  return useQuery({
    queryKey: colleagueQueryKey(scope, "market-hires"),
    queryFn: async ({ signal }) => {
      const employees: Employee[] = [];
      let page = 1;
      while (true) {
        const result = await colleagueApi.list({ ...scope, kind: "professional", page, size: 50 }, signal);
        employees.push(...result.items.filter(item => item.kind === "specialist" && item.lifecycle === "active"));
        if (result.page * result.size >= result.total || !result.items.length) return employees;
        page += 1;
      }
    },
    enabled: Boolean(scope.ownerId && scope.workspaceId),
    retry: false,
    gcTime: 0,
  });
}
