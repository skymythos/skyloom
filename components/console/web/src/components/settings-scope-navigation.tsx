import { useEffect } from "react";
import { useLocation } from "react-router-dom";

const platformDefault = "settings?section=platform-sandbox&runtimeTab=clusters";
function settingsScope(search: string): "workspace" | "platform" {
  return new URLSearchParams(search).get("section")?.startsWith("platform-workspace-") ? "workspace" : "platform";
}
export function lastSettingsDestination(workspaceId: string, scope: "workspace" | "platform" = "platform") {
  const fallback = scope === "workspace" ? "settings?section=platform-workspace-members" : platformDefault;
  try {
    const recent = sessionStorage.getItem(`fusion.settings.${workspaceId}.last`);
    if (recent && /^(settings\?section=platform-(?!home(?:&|$))[a-z-]+(?:&[^#]*)?|settings\/environments(?:\?[^#]*)?|settings\/enterprise-im\/(lark|feishu|slack|wecom|dingtalk)(?:\?[^#]*)?|runtimes\?[^#]+)$/.test(recent)) return recent;
    const saved = sessionStorage.getItem(`fusion.settings.${workspaceId}.${scope}`);
    return saved && /^(settings\?(section=platform-[a-z-]+)(&[^#]*)?|settings\/environments|settings\/enterprise-im\/(lark|feishu|slack|wecom|dingtalk)|runtimes\?view=overview)$/.test(saved) && settingsScope(saved.includes("?") ? saved.slice(saved.indexOf("?")) : "") === scope ? saved : fallback;
  } catch { return fallback; }
}

export function SettingsScopeNavigation({ workspaceId }: { workspaceId: string; en?: boolean }) {
  const location = useLocation();
  const scope = settingsScope(location.search);
  useEffect(() => {
    const relative = location.pathname.replace(/^\/w\/[^/]+\//, "") + location.search;
    if (relative.includes("platform-home")) return;
    try { sessionStorage.setItem(`fusion.settings.${workspaceId}.last`, relative); sessionStorage.setItem(`fusion.settings.${workspaceId}.${scope}`, relative); } catch { /* 禁用存储时仍可通过 URL 导航。 */ }
  }, [location.pathname, location.search, workspaceId, scope]);
  return null;
}
