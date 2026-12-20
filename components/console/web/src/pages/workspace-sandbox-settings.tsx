import { useI18n } from "../components/use-i18n";
import { Link } from "react-router-dom";
import { Button } from "../components/ui/button";

/** 历史深链仅提示新的平台入口，绝不发起覆盖读取、重置或写入。 */
export function WorkspaceSandboxSettings({ workspaceId: _workspaceId }: { workspaceId: string }) { const { t } = useI18n();
  return <section data-slot="workspace-sandbox-settings" className="grid min-w-0 justify-items-start gap-4 border-y border-border py-6"><p className="text-sm">{t("settings.workspaceSandboxSettings.runtimeConfigurationAndClusterListsAreManagedCentrallyIn")}</p><Button asChild variant="outline"><Link to="?section=platform-sandbox">{t("settings.workspaceSandboxSettings.viewPlatformRuntimeEnvironments")}</Link></Button></section>;
}
