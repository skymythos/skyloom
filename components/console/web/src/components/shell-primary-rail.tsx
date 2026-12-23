import { useState, type ComponentType, type ReactNode } from "react";
import { ChevronDown, PanelLeftClose, PanelLeftOpen, Search } from "lucide-react";
import { Link, NavLink } from "react-router-dom";
import type { AuthIdentity } from "../lib/types";
import { preloadRoute } from "../lib/route-loading";
import { cn } from "../lib/utils";
import { BrandLogo } from "./brand-logo";
import { ShellRailAccountMenu } from "./shell-rail-account-menu";
import { Button } from "./ui/button";
import { PrimaryNavigationIcon, type PrimaryNavigationMotion } from "./ui/primary-navigation-icon";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";
import { useI18n } from "./use-i18n";

export type RailPrimaryTab =
  | "overview"
  | "inbox"
  | "chat"
  | "employees"
  | "managedAgents"
  | "automations"
  | "machines"
  | "environments"
  | "profile"
  | "workflow"
  | "serverless"
  | "observability"
  | "knowledge"
  | "marketplace"
  | "connectors"
  | "team"
  | "platform";

export type RailDestination = {
  id: RailPrimaryTab;
  label: string;
  labelEn: string;
  path: string;
  icon: ComponentType<{ size?: number; className?: string }>;
};

export type RailPendingNotice = {
  id: string;
  title: string;
  description?: string;
  action: string;
  to: string;
};

const navIconMotions: Partial<Record<RailPrimaryTab, PrimaryNavigationMotion>> = {
  inbox: "inbox",
  chat: "skybot",
  employees: "employees",
  managedAgents: "managedAgents",
  automations: "automations",
  serverless: "automation",
  knowledge: "knowledge",
  marketplace: "marketplace",
  machines: "machines",
  environments: "environments",
  connectors: "connectors",
  observability: "observability",
  team: "team",
  platform: "platform",
};

const CORE_MODULE_IDS = ["inbox", "chat", "employees", "managedAgents", "automations", "knowledge", "marketplace"] as const;
const ENVIRONMENT_MODULE_IDS = ["machines", "environments", "connectors"] as const;
const GOVERNANCE_MODULE_IDS = ["observability", "team", "platform"] as const;

function RailTooltip({ enabled, label, badge, children }: {
  enabled: boolean;
  label: string;
  badge?: string;
  children: ReactNode;
}) {
  if (!enabled) return <>{children}</>;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      <TooltipContent side="right" sideOffset={8}>
        <span className="inline-flex items-center gap-1.5">
          <span>{label}</span>
          {badge && <span className="rounded bg-destructive/15 px-1 py-0.5 text-3xs font-semibold text-destructive">{badge}</span>}
        </span>
      </TooltipContent>
    </Tooltip>
  );
}

/** 左侧主功能栏：支持 56px 图标折叠态与 228px 舒展态（⌘B 切换）。 */
export function ShellPrimaryRail({
  expanded,
  onToggleExpanded,
  workspaceSwitcher,
  chatDestination,
  workspaceId,
  tabs,
  activeNavId,
  activeTab,
  inboxCount,
  en,
  onOpenCommandPalette,
  identity,
  initials,
  displayRole,
  sandboxHealth,
  sandboxWarning,
  logoutPending,
  logoutError,
  onLogout,
  notices,
}: {
  expanded: boolean;
  onToggleExpanded: () => void;
  workspaceSwitcher: ReactNode;
  chatDestination: string;
  workspaceId: string;
  tabs: RailDestination[];
  activeNavId: RailPrimaryTab | null;
  activeTab: RailPrimaryTab;
  inboxCount: number;
  en: boolean;
  onOpenCommandPalette: () => void;
  identity?: AuthIdentity;
  initials: string;
  displayRole: "Member" | "Ops" | "Admin";
  sandboxHealth: ReactNode;
  sandboxWarning: boolean;
  logoutPending: boolean;
  logoutError: boolean;
  onLogout: () => void;
  notices: RailPendingNotice[];
}) {
  const { t } = useI18n();
  const [governanceCollapsed, setGovernanceCollapsed] = useState(false);
  const byId = new Map(tabs.map((item) => [item.id, item]));
  const destinationTo = (item: RailDestination) =>
    item.id === "chat" ? chatDestination : `/w/${workspaceId}/${item.path}`;
  const labelFor = (item: RailDestination) => (en ? item.labelEn : item.label);

  const navItemClass = (active: boolean) => cn(
    "group relative flex h-9 min-w-0 shrink-0 items-center rounded-lg text-sm font-medium outline-none transition-colors motion-reduce:transition-none focus-visible:ring-3 focus-visible:ring-focus-soft",
    expanded ? "w-full justify-start gap-2.5 px-2.5" : "mx-auto w-9 justify-center px-0",
    active
      ? "bg-surface-selected font-semibold text-console-action before:absolute before:inset-y-1.5 before:-left-1.5 before:w-0.75 before:rounded-full before:bg-console-action before:content-['']"
      : "text-console-secondary hover:bg-surface-hover hover:text-foreground",
  );

  const renderNavLink = (item: RailDestination) => {
    const active = item.id === activeNavId;
    const to = destinationTo(item);
    const label = labelFor(item);
    const motion = navIconMotions[item.id];
    const tourAnchor =
      item.id === "chat"
        ? "assistant"
        : item.id === "machines"
          ? "sandbox"
          : item.id === "knowledge" || item.id === "marketplace" || item.id === "connectors"
            ? item.id
            : undefined;
    const isInbox = item.id === "inbox";
    const isMachines = item.id === "machines";
    const badgeLabel = isInbox && inboxCount > 0 ? (inboxCount > 99 ? "99+" : String(inboxCount)) : undefined;

    return (
      <RailTooltip
        key={item.id}
        enabled={!expanded}
        label={label}
        badge={isInbox && inboxCount > 0 ? t("shell.rail.inboxPending", { count: inboxCount }) : undefined}
      >
        <Link
          to={to}
          onMouseEnter={() => preloadRoute(to)}
          onFocus={() => preloadRoute(to)}
          className={navItemClass(active)}
          aria-label={label}
          data-tour={tourAnchor}
          aria-current={active ? "page" : undefined}
        >
          <span
            aria-hidden="true"
            data-slot="primary-navigation-icon"
            className={cn(
              "relative inline-flex size-5 shrink-0 items-center justify-center [&_.fusion-avatar]:size-full!",
              active
                ? "text-console-action [&_[data-part='head']]:fill-foreground [&_[data-part='eyes']]:fill-background"
                : "text-console-secondary group-hover:text-foreground [&_[data-part='head']]:fill-background [&_[data-part='head']]:stroke-foreground [&_[data-part='head']]:stroke-12 [&_[data-part='eyes']]:fill-foreground",
            )}
          >
            {motion ? (
              <span
                data-slot="primary-navigation-artwork"
                className="inline-flex size-4.5 items-center justify-center"
              >
                <PrimaryNavigationIcon icon={item.icon} motion={motion} active={active} />
              </span>
            ) : (
              <item.icon size={18} className="shrink-0" />
            )}
            {!expanded && badgeLabel && (
              <span className="absolute -right-1.5 -top-1 grid h-4 min-w-4 place-items-center rounded-full bg-destructive px-1 text-3xs font-semibold leading-none text-accent-foreground tabular-nums">
                {badgeLabel}
              </span>
            )}
            {!expanded && isMachines && sandboxWarning && (
              <span className="absolute -right-0.5 -top-0.5 size-2 rounded-full bg-warning ring-2 ring-surface-rail" />
            )}
          </span>
          {expanded && <span className="min-w-0 flex-1 truncate">{label}</span>}
          {expanded && badgeLabel && (
            <span className="ml-auto shrink-0 rounded-full bg-surface-subtle px-1.5 py-0.5 text-2xs font-medium leading-none text-console-secondary tabular-nums">
              {badgeLabel}
            </span>
          )}
          {expanded && isMachines && <span className="ml-auto shrink-0">{sandboxHealth}</span>}
        </Link>
      </RailTooltip>
    );
  };

  const coreItems = CORE_MODULE_IDS.flatMap((id) => (byId.get(id) ? [byId.get(id)!] : []));
  const environmentItems = ENVIRONMENT_MODULE_IDS.flatMap((id) => (byId.get(id) ? [byId.get(id)!] : []));
  const governanceItems = GOVERNANCE_MODULE_IDS.flatMap((id) => (byId.get(id) ? [byId.get(id)!] : []));

  return (
    <TooltipProvider delayDuration={250}>
      <aside
        data-slot="primary-rail"
        data-expanded={expanded ? "true" : "false"}
        aria-label={t("shell.rail.primaryLabel")}
        className="col-start-1 row-start-1 flex h-full min-h-0 w-full flex-col border-r border-border-soft bg-surface-rail select-none"
      >
        <div className={cn("shrink-0", expanded ? "px-3 pb-2 pt-3" : "px-2 pb-1 pt-3")}>
          <div className={cn("flex h-9 items-center", expanded ? "justify-between px-0.5" : "justify-center")}>
            <NavLink
              className="flex min-w-0 items-center rounded-md outline-none focus-visible:ring-3 focus-visible:ring-focus-soft"
              to={chatDestination}
              aria-label={t("catalog.paired.productShell.skymythosChatHome")}
            >
              <BrandLogo compact={!expanded} className={expanded ? "h-5 w-32" : "size-6"} />
            </NavLink>
            {expanded && (
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="size-7 min-h-7 shrink-0 text-muted-foreground hover:bg-surface-hover hover:text-foreground"
                aria-label={t("shell.rail.collapse")}
                title={t("shell.rail.collapse")}
                aria-expanded={expanded}
                onClick={onToggleExpanded}
              >
                <PanelLeftClose size={15} aria-hidden="true" />
              </Button>
            )}
          </div>

          {expanded ? (
            <div className="mt-2 flex h-9 items-center gap-1">
              <div className="min-w-0 flex-1">{workspaceSwitcher}</div>
              <RailTooltip enabled label={t("shell.rail.quickJumpShortcut")}>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-8 min-h-8 shrink-0 rounded-lg text-console-secondary hover:bg-surface-hover hover:text-foreground"
                  aria-label={t("shell.rail.quickJumpShortcut")}
                  onClick={onOpenCommandPalette}
                >
                  <Search size={15} aria-hidden="true" />
                </Button>
              </RailTooltip>
            </div>
          ) : (
            <div className="mt-1.5 space-y-0.5">
              <RailTooltip enabled label={t("shell.rail.expand")}>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="mx-auto size-8 min-h-8 rounded-lg text-console-secondary hover:bg-surface-hover hover:text-foreground"
                  aria-label={t("shell.rail.expand")}
                  aria-expanded={expanded}
                  onClick={onToggleExpanded}
                >
                  <PanelLeftOpen size={16} aria-hidden="true" />
                </Button>
              </RailTooltip>
              {workspaceSwitcher && <div className="flex justify-center">{workspaceSwitcher}</div>}
              <RailTooltip enabled label={t("shell.rail.quickJumpShortcut")}>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="mx-auto size-8 min-h-8 rounded-lg text-console-secondary hover:bg-surface-hover hover:text-foreground"
                  aria-label={t("shell.rail.quickJumpShortcut")}
                  onClick={onOpenCommandPalette}
                >
                  <Search size={15} aria-hidden="true" />
                </Button>
              </RailTooltip>
            </div>
          )}
        </div>

        <nav
          aria-label={t("catalog.paired.productShell.primaryCapabilities")}
          data-slot="primary-navigation"
          className={cn("shell-rail-scroll flex min-h-0 flex-1 flex-col overflow-y-auto px-2.5 pt-2", expanded ? "pb-4" : "pb-2")}
        >
          {workspaceId && coreItems.length > 0 && (
            <div className={expanded ? "space-y-1" : "space-y-0.5"}>{coreItems.map(renderNavLink)}</div>
          )}

          {workspaceId && environmentItems.length > 0 && (
            <div className={expanded ? "mt-5 space-y-1" : "mt-2.5 space-y-0.5"}>
              {expanded ? (
                <div className="px-2.5 pb-1 text-2xs font-medium text-muted-foreground">
                  {t("shell.rail.groupEnvironment")}
                </div>
              ) : (
                <div role="separator" className="my-1 h-px w-full shrink-0 bg-border-soft" />
              )}
              {environmentItems.map(renderNavLink)}
            </div>
          )}

          {workspaceId && governanceItems.length > 0 && (
            <div className={expanded ? "mt-5 space-y-1" : "mt-2.5 space-y-0.5"}>
              {expanded ? (
                <Button
                  type="button"
                  variant="ghost"
                  aria-expanded={!governanceCollapsed}
                  className="h-auto w-full justify-between px-2.5 pb-1 pt-0 text-2xs font-medium text-muted-foreground hover:bg-transparent hover:text-console-secondary"
                  onClick={() => setGovernanceCollapsed((current) => !current)}
                >
                  <span>{t("shell.accountMenu.administration")}</span>
                  <ChevronDown
                    size={12}
                    aria-hidden="true"
                    className={cn("transition-transform motion-reduce:transition-none", governanceCollapsed && "-rotate-90")}
                  />
                </Button>
              ) : (
                <div role="separator" className="my-1 h-px w-full shrink-0 bg-border-soft" />
              )}
              {(!expanded || !governanceCollapsed) && governanceItems.map(renderNavLink)}
            </div>
          )}
        </nav>

        <div data-slot="shell-rail-utilities" className="shrink-0 border-t border-border-soft px-2.5 py-2">
          <div className="flex items-center gap-1">
            <div className={cn("min-w-0", expanded ? "flex-1" : "mx-auto")}>
              <ShellRailAccountMenu
                expanded={expanded}
                activeTab={activeTab}
                identity={identity}
                initials={initials}
                displayRole={displayRole}
                logoutPending={logoutPending}
                logoutError={logoutError}
                onLogout={onLogout}
                notices={notices}
              />
            </div>
          </div>
        </div>
      </aside>
    </TooltipProvider>
  );
}
