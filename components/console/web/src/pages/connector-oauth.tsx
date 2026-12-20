import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useI18n } from "../components/use-i18n";
import { Button } from "../components/ui/button";
import { PageFrame, PageHeader } from "../components/product/page";

type OAuthController = { start: (begin: () => Promise<{ url: string }>, onReturn: () => void | Promise<unknown>, key: string) => Promise<void>; pending: boolean; url: string; error: unknown; targetKey: string };
const OAuthContext = createContext<OAuthController | null>(null);

/** 在新窗口完成 OAuth，原工作面及未保存密钥始终留在内存。关闭窗口后回读原目标的状态。 */
export function ConnectorOAuthProvider({ children }: { children: ReactNode }) {
  const callback = useRef<() => void | Promise<unknown>>(() => undefined);
  const popup = useRef<Window | null>(null);
  const timer = useRef<ReturnType<typeof setInterval> | undefined>(undefined);
  const [pending, setPending] = useState(false);
  const [targetKey, setTargetKey] = useState("");
  const [url, setUrl] = useState("");
  const [error, setError] = useState<unknown>();
  useEffect(() => () => clearInterval(timer.current), []);
  const start = useCallback(async (begin: () => Promise<{ url: string }>, onReturn: () => void | Promise<unknown>, key: string) => {
    if (popup.current && !popup.current.closed) { popup.current.focus(); return; }
    const target = window.open("about:blank", "fusion-connector-authorization");
    popup.current = target; callback.current = onReturn; setTargetKey(key); setPending(true); setUrl(""); setError(undefined);
    try {
      const result = await begin();
      if (!target || target.closed) { setUrl(result.url); setPending(false); return; }
      target.location.href = result.url;
      clearInterval(timer.current);
      timer.current = setInterval(() => {
        if (!target.closed) return;
        clearInterval(timer.current); popup.current = null; setPending(false); void callback.current();
      }, 500);
    } catch (cause) { target?.close(); popup.current = null; setPending(false); setError(cause); }
  }, []);
  return <OAuthContext.Provider value={{ start, pending, url, error, targetKey }}>{children}</OAuthContext.Provider>;
}

export function useConnectorOAuth(onReturn: () => void | Promise<unknown>, key: string) {
  const controller = useContext(OAuthContext);
  if (!controller) throw new Error("ConnectorOAuthProvider is required");
  return { pending: controller.pending, url: controller.targetKey === key ? controller.url : "", error: controller.targetKey === key ? controller.error : undefined, start: (begin: () => Promise<{ url: string }>) => controller.start(begin, onReturn, key) };
}

export function connectorOAuthReturnTo(workspaceId: string, connectorId: string, extra: Record<string, string> = {}) {
  const params = new URLSearchParams({ connector: connectorId, ...extra, authorizationReturn: "1" });
  return `/w/${encodeURIComponent(workspaceId)}/connectors?${params}`;
}

export function ConnectorOAuthReturn() {
  const { t } = useI18n();
  useEffect(() => { if (window.opener) window.close(); }, []);
  return <PageFrame><PageHeader title={t("connectors.oauth.returnTitle")} description={t("connectors.oauth.returnHelp")} /><Button variant="outline" onClick={() => window.close()}>{t("common.close")}</Button></PageFrame>;
}
