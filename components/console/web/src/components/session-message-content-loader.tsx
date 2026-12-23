import { useEffect, useRef, useState } from "react";
import type { SessionMessageSnapshot } from "../lib/session-message-content";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

/** 只在完整消息通过校验后交给正文；组件失效时丢弃迟到结果。 */
export function SessionMessageContentLoader({ identity, load, onResolved }: { identity: string; load: () => Promise<SessionMessageSnapshot>; onResolved: (message: SessionMessageSnapshot) => void }) {
  const { t } = useI18n();
  const latest = useRef({ load, onResolved });
  latest.current = { load, onResolved };
  const [attempt, setAttempt] = useState(0);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let active = true;
    setFailed(false);
    void latest.current.load().then(message => { if (active) latest.current.onResolved(message); }, () => { if (active) setFailed(true); });
    return () => { active = false; };
  }, [identity, attempt]);
  if (!failed) return <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>;
  return <div role="alert" className="flex items-center gap-2 text-xs text-destructive"><span>{t("chat.sessionTimeline.unableToLoadContent")}</span><Button type="button" variant="link" size="sm" onClick={() => setAttempt(value => value + 1)}>{t("common.retry")}</Button></div>;
}
