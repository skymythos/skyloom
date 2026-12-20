import { useCallback, useEffect, useRef } from "react";

/** 固定异步动作的账号挂载；离开、退出或切换后停止后续写请求与缓存更新。 */
export function useOnboardingScope(ownerId: string) {
  const current = useRef({ ownerId, active: true });
  useEffect(() => {
    const scope = { ownerId, active: true };
    current.current = scope;
    return () => { scope.active = false; };
  }, [ownerId]);
  return useCallback(() => {
    const scope = current.current;
    return () => {
      if (!scope.active || scope !== current.current) throw new Error("onboarding_scope_changed");
    };
  }, [ownerId]);
}
