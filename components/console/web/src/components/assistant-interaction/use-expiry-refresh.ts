import { useEffect, useReducer } from "react";

export function expiryTime(value?: string) {
  if (!value) return Infinity;
  const timestamp = Date.parse(value);
  return Number.isFinite(timestamp) ? timestamp : 0;
}

export function useExpiryRefresh(deadline: number) {
  const [tick, refresh] = useReducer(value => value + 1, 0);
  useEffect(() => {
    if (!Number.isFinite(deadline)) return;
    let timer: ReturnType<typeof setTimeout>;
    const schedule = () => {
      const remaining = deadline - Date.now();
      if (remaining <= 0) refresh();
      else timer = setTimeout(schedule, Math.min(remaining, 2_147_483_647));
    };
    schedule();
    return () => clearTimeout(timer);
  }, [deadline]);
  return tick;
}
