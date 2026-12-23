import { useEffect, useRef, useState } from "react";

/** 输入草稿不导航；停顿后替换已应用查询。历史导航或作用域变化立即采用新的已应用值。 */
export function useSearchDraft(applied: string, apply: (value: string) => void, scope: string) {
  const [input, setInput] = useState({ applied, scope, value: applied });
  const latestApply = useRef(apply);
  latestApply.current = apply;
  useEffect(() => {
    setInput({ applied, scope, value: applied });
  }, [applied, scope]);
  const value = input.applied === applied && input.scope === scope ? input.value : applied;
  useEffect(() => {
    if (value === applied) return;
    const timer = setTimeout(() => latestApply.current(value), 300);
    return () => clearTimeout(timer);
  }, [value, applied, scope]);
  return [value, (next: string) => setInput({ applied, scope, value: next })] as const;
}
