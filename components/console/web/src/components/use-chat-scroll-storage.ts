import { useCallback, useLayoutEffect, useRef, type RefObject } from "react";

/** 高频滚动只更新内存，定期持久化；离开、隐藏 Activity 或 pagehide 补齐最后位置。 */
export function useChatScrollStorage(scrollRef: RefObject<HTMLDivElement | null>, key: string | undefined, onRestore: () => void) {
  const restoredKey = useRef<string | undefined>(undefined);
  const restore = useRef(onRestore);
  restore.current = onRestore;
  const schedule = useRef<() => void>(() => {});
  useLayoutEffect(() => {
    const scroll = scrollRef.current;
    if (!key || !scroll) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const save = () => {
      if (timer !== undefined) clearTimeout(timer);
      timer = undefined;
      try { window.sessionStorage.setItem(key, String(scroll.scrollTop)); } catch { /* 存储不可用不影响阅读。 */ }
    };
    if (restoredKey.current !== key) {
      restoredKey.current = key;
      try {
        const saved = window.sessionStorage.getItem(key);
        if (saved !== null && Number.isFinite(Number(saved))) { scroll.scrollTop = Number(saved); restore.current(); }
      } catch { /* 同上。 */ }
    }
    schedule.current = () => { if (timer === undefined) timer = setTimeout(save, 200); };
    window.addEventListener("pagehide", save);
    return () => { save(); schedule.current = () => {}; window.removeEventListener("pagehide", save); };
  }, [key, scrollRef]);
  return useCallback(() => schedule.current(), []);
}
