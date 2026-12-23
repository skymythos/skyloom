import { useState } from "react";
import { ArrowDownToLine, BookOpen, ChevronRight, ExternalLink, LogOut, UserRound } from "lucide-react";
import { Link, NavLink } from "react-router-dom";
import type { AuthIdentity } from "../lib/types";
import { cn } from "../lib/utils";
import type { RailPendingNotice, RailPrimaryTab } from "./shell-primary-rail";
import { Button } from "./ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./ui/dropdown-menu";
import { Tooltip, TooltipContent, TooltipTrigger } from "./ui/tooltip";
import { useI18n } from "./use-i18n";
import { ShellPreferenceMenuItems } from "./shell-header-preferences";
import { ShellPlatformGuideMenuItem } from "./user-guide/user-guide-menu-item";

/** 左侧主导航底部的个人账户头像触发器与精简菜单（去重后仅保留账户、引导、偏好与登出）。 */
export function ShellRailAccountMenu({
  expanded,
  activeTab,
  identity,
  initials,
  displayRole,
  logoutPending,
  logoutError,
  onLogout,
  notices,
}: {
  expanded: boolean;
  activeTab: RailPrimaryTab;
  identity?: AuthIdentity;
  initials: string;
  displayRole: "Member" | "Ops" | "Admin";
  logoutPending: boolean;
  logoutError: boolean;
  onLogout: () => void;
  notices: RailPendingNotice[];
}) {
  const { t, language } = useI18n();
  const [accountOpen, setAccountOpen] = useState(false);
  const accountLabel = identity?.displayName ?? t("catalog.paired.productShell.localUserText");
  const docsHref = language === "zh-CN" ? "https://skymythos.ai/zh/docs/" : "https://skymythos.ai/docs/";
  const closeAndNavigate = () => setAccountOpen(false);

  const trigger = (
    <DropdownMenuTrigger asChild>
      <Button
        variant="ghost"
        type="button"
        data-slot="role-shell-account-trigger"
        className={cn(
          "h-9 rounded-lg text-left hover:bg-surface-hover",
          expanded ? "w-full justify-start gap-2 px-1.5" : "mx-auto w-9 justify-center px-0",
        )}
        aria-label={t("shell.accessibility.userMenuNamed", {
          name: identity?.displayName ?? t("catalog.paired.productShell.localUser"),
        })}
      >
        <span
          data-slot="role-shell-avatar"
          className="relative grid size-7 shrink-0 place-items-center rounded-full bg-foreground text-xs font-bold text-background"
        >
          {initials}
          {notices.length > 0 && (
            <span className="absolute -right-0.5 -top-0.5 size-2 rounded-full bg-destructive ring-2 ring-surface-rail">
              <span className="sr-only">{t("shell.notices.indicator")}</span>
            </span>
          )}
        </span>
        {expanded && (
          <>
            <span className="min-w-0 flex-1">
              <strong className="block truncate text-sm font-medium text-foreground">{accountLabel}</strong>
            </span>
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
          </>
        )}
      </Button>
    </DropdownMenuTrigger>
  );

  return (
    <DropdownMenu modal={false} open={accountOpen} onOpenChange={setAccountOpen}>
      {expanded ? (
        trigger
      ) : (
        <Tooltip>
          <TooltipTrigger asChild>{trigger}</TooltipTrigger>
          <TooltipContent side="right" sideOffset={8}>{accountLabel}</TooltipContent>
        </Tooltip>
      )}
      <DropdownMenuContent
        aria-labelledby={undefined}
        className="max-h-[var(--radix-dropdown-menu-content-available-height)] w-[min(18rem,calc(100vw-1.5rem))] overflow-y-auto p-1.5"
        aria-label={t("catalog.paired.productShell.userSettings")}
        side="right"
        align="end"
        sideOffset={10}
        collisionPadding={8}
      >
        <div className="flex items-center gap-2.5 px-2.5 pb-2.5 pt-2">
          <span className="grid size-8 shrink-0 place-items-center rounded-full bg-foreground text-xs font-bold text-background">
            {initials}
          </span>
          <div className="grid min-w-0 flex-1">
            <strong className="truncate text-sm font-semibold">
              {identity?.displayName ?? t("catalog.paired.productShell.localUserTextText")}
            </strong>
            <small className="truncate text-2xs text-muted-foreground">
              {identity?.email ?? "local_dev_admin"} · <em className="not-italic">{displayRole}</em>
            </small>
          </div>
        </div>
        <DropdownMenuSeparator />
        {notices.length > 0 && (
          <>
            <DropdownMenuGroup aria-label={t("shell.notices.title")}>
              <DropdownMenuLabel>{t("shell.notices.title")}</DropdownMenuLabel>
              {notices.map((notice) => (
                <DropdownMenuItem key={notice.id} asChild className="items-start py-2">
                  <NavLink to={notice.to} onClick={closeAndNavigate}>
                    <ArrowDownToLine size={15} className="mt-0.5 shrink-0 text-warning" aria-hidden="true" />
                    <span className="grid min-w-0 flex-1 gap-0.5">
                      <span className="truncate font-medium">{notice.title}</span>
                      {notice.description && (
                        <span className="truncate text-2xs text-muted-foreground">{notice.description}</span>
                      )}
                    </span>
                    <span className="ml-auto shrink-0 rounded-full bg-warning-soft px-1.5 py-0.5 text-2xs font-medium text-warning">
                      {notice.action}
                    </span>
                  </NavLink>
                </DropdownMenuItem>
              ))}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
          </>
        )}
        <DropdownMenuItem asChild>
          <Link to="/account/profile" aria-current={activeTab === "profile" ? "page" : undefined} onClick={closeAndNavigate}>
            <UserRound size={15} />
            {t("shell.navigation.personalSettings")}
          </Link>
        </DropdownMenuItem>
        <ShellPlatformGuideMenuItem onSelected={closeAndNavigate} />
        <DropdownMenuItem asChild>
          <a
            href={docsHref}
            target="_blank"
            rel="noopener noreferrer"
            data-slot="role-shell-docs-link"
            onClick={closeAndNavigate}
          >
            <BookOpen size={15} />
            <span>{t("shell.navigation.documentation")}</span>
            <ExternalLink size={13} className="ml-auto text-muted-foreground" aria-hidden="true" />
          </a>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <ShellPreferenceMenuItems />
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" disabled={logoutPending} onSelect={(event) => { event.preventDefault(); onLogout(); }}>
          <LogOut size={15} />
          {logoutPending ? t("shell.signingOut") : t("shell.signOut")}
        </DropdownMenuItem>
        {logoutError && (
          <div className="mx-2.5 mb-1.5 mt-1 text-3xs text-destructive" role="alert">
            {t("shell.signOutFailed")}
          </div>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
