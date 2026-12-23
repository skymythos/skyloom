import { HelpCircle } from "lucide-react";
import { useI18n } from "../use-i18n";
import { DropdownMenuItem, DropdownMenuSeparator } from "../ui/dropdown-menu";
import { preloadUserGuideRuntime, useUserGuideContext } from "./user-guide-provider";

/** 左下角账号菜单里的「平台新手导览」重开入口（独立模块以免将下拉菜单拉入首屏闭包）。 */
export function ShellPlatformGuideMenuItem({ onSelected }: { onSelected?: () => void }) {
  const { t } = useI18n();
  const guide = useUserGuideContext();

  if (!guide) return null;

  return (
    <>
      <DropdownMenuSeparator />
      <DropdownMenuItem
        onPointerEnter={() => { void preloadUserGuideRuntime(); }}
        onSelect={() => {
          onSelected?.();
          window.setTimeout(() => guide.startPlatformTour(), 120);
        }}
        data-guide-menu="platform-tour"
      >
        <HelpCircle className="size-4" aria-hidden="true" />
        <span>{t("userGuide.trigger.platform")}</span>
      </DropdownMenuItem>
    </>
  );
}
