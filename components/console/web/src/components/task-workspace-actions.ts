import { useEffect, useRef, useState } from "react";
import type { AgentIDELease } from "../lib/types";
import { useI18n } from "./use-i18n";

/** 全屏只改变显示范围，保留 iframe、连接及编辑状态；Escape 退出后恢复操作焦点。 */
export function useIDEFullscreen() {
  const { t } = useI18n();
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const [active, setActive] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    const changed = () => {
      const next = document.fullscreenElement === rootRef.current;
      setActive(next);
      if (!next) triggerRef.current?.focus();
    };
    document.addEventListener("fullscreenchange", changed);
    return () => document.removeEventListener("fullscreenchange", changed);
  }, []);
  const toggle = async () => {
    setError("");
    try {
      if (document.fullscreenElement === rootRef.current) await document.exitFullscreen();
      else if (rootRef.current?.requestFullscreen) await rootRef.current.requestFullscreen();
      else setError(t("task.workspace.fullscreenUnavailable"));
    } catch { setError(t("task.workspace.fullscreenFailed")); }
  };
  return { rootRef, triggerRef, active, error, toggle };
}

/** 新窗口取得新凭据并交换成已授权地址，避免复用一次性入口；隔离 opener。 */
export function useIDEWindow(acquire: () => Promise<{ lease: AgentIDELease }>) {
  const { t } = useI18n();
  const [opening, setOpening] = useState(false);
  const [error, setError] = useState("");
  const open = async () => {
    setError("");
    const target = window.open("about:blank", "_blank");
    if (!target) { setError(t("task.workspace.popupBlocked")); return; }
    target.opener = null;
    setOpening(true);
    try {
      const access = await acquire();
      if (!target.closed) target.location.replace(access.lease.launchPath);
    } catch {
      target.close();
      setError(t("task.workspace.openWindowFailed"));
    } finally { setOpening(false); }
  };
  return { opening, error, open };
}
