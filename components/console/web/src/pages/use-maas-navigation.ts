import { useLayoutEffect, useRef } from "react";
import { useSearchParams } from "react-router-dom";

export function useMaaSNavigation() {
  const [params, setParams] = useSearchParams();
  const currentSearch = useRef(params);
  const pendingSearch = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    currentSearch.current = params;
    pendingSearch.current = undefined;
  }, [params]);
  const changeView = (change: Record<string, string | undefined>) => {
    const next = new URLSearchParams(currentSearch.current);
    for (const [key, value] of Object.entries(change)) if (value !== undefined) next.set(key, value);
    const target = next.toString();
    // 自动页签连续触发按下与聚焦；只合并未提交的相同导航，视图始终读取 URL。
    if (target === currentSearch.current.toString() || target === pendingSearch.current) return;
    pendingSearch.current = target;
    setParams(next);
  };
  return { params, changeView };
}
