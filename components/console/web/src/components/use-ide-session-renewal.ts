import { useEffect, useState } from "react";
import type { IDESession } from "../lib/sandbox-ide-session";

/** 在网关实际到期时间前续期；保留 iframe 和 WebSocket，切换 Attempt 时取消旧请求。 */
export function useIDESessionRenewal(session: IDESession | undefined, renew: (signal: AbortSignal) => Promise<IDESession>) {
  const [error, setError] = useState(false);
  useEffect(() => {
    if (!session) return;
    const controller = new AbortController();
    let deadline = session.expiresAt;
    let timer: ReturnType<typeof setTimeout>;
    let pending = false;
    const schedule = (delay = Math.max(0, deadline - Date.now() - 30_000)) => { timer = setTimeout(() => void refresh(), delay); };
    const refresh = async () => {
      if (pending || controller.signal.aborted) return;
      clearTimeout(timer);
      pending = true;
      try {
        const next = await renew(controller.signal);
        if (controller.signal.aborted) return;
        deadline = next.expiresAt;
        setError(false);
        schedule();
      } catch {
        if (!controller.signal.aborted) { setError(true); schedule(5_000); }
      } finally { pending = false; }
    };
    const resume = () => { if (Date.now() >= deadline - 30_000) void refresh(); };
    setError(false);
    schedule();
    window.addEventListener("focus", resume);
    document.addEventListener("visibilitychange", resume);
    return () => { controller.abort(); clearTimeout(timer); window.removeEventListener("focus", resume); document.removeEventListener("visibilitychange", resume); };
  }, [session, renew]);
  return error;
}
