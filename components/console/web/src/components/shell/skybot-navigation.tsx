import { CalendarClock, Workflow } from "lucide-react";
import { Link, NavLink } from "react-router-dom";
import { skybotScheduleTriageList } from "../../api/generated/skybot-schedules/skybot-schedules";
import { agentEnvironmentState, isSeamlessChatEnvironmentState } from "../../lib/agent-environment-readiness";
import { useCurrentIdentity } from "../../lib/auth-api";
import { listDevelopmentEnvironments } from "../../lib/http-api";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { preloadRoute } from "../../lib/route-loading";
import { workModeDestinationVisible } from "../../lib/work-mode";
import { AgentAvatarIcon } from "../agent-avatar-icon";
import { ChatProjectNavigation } from "../chat-project-navigation";
import { useConsoleStateQuery as useQuery } from "../console-state-provider";
import { SkybotConversationActions } from "../skybot-conversation-actions";
import { sidebarItemVariants } from "../ui/sidebar-item";
import { useI18n } from "../use-i18n";
import type { CoworkMode } from "./navigation-helpers";

/** SkyBot 侧栏：顶部平铺新建会话、定时任务与任务入口，下方常驻对话目录。 */
export function CoworkNavigation({ mode, en, search, workspaceId }: {
  mode: CoworkMode;
  en: boolean;
  search: string;
  workspaceId: string;
}) {
  const { t } = useI18n();
  if (!workModeDestinationVisible("workflow")) return <ChatNavigation en={en} search={search} workspaceId={workspaceId} />;
  return (
    <div className="flex min-h-0 flex-1 flex-col" data-slot="cowork-navigation">
      <div className="shrink-0 px-2 pb-1 pt-3" data-slot="cowork-navigation-header">
        <div className="mb-3 px-2" data-slot="skybot-navigation-heading">
          <div className="flex min-w-0 items-center gap-2">
            <h2 className="flex min-w-0 flex-1 items-center gap-2 text-sm font-semibold">
              <AgentAvatarIcon size={16} />
              {t("product.skybot")}
            </h2>
            <SkybotConversationActions action="search" workspaceId={workspaceId} search={search} />
          </div>
          <p className="mt-1 text-xs text-muted-foreground">{t("product.skybot.description")}</p>
        </div>
        <div className="mt-2">
          <SkybotConversationActions action="create" workspaceId={workspaceId} search={search} />
        </div>
        <nav aria-label={t("catalog.paired.productShell.fusionBotWorkMode")} className="mt-1.5 grid gap-0.5">
          <SkybotSchedulesSidebarItem workspaceId={workspaceId} />
          <SkybotTasksSidebarItem workspaceId={workspaceId} active={mode === "workflow"} />
        </nav>
      </div>
      <ChatNavigation en={en} search={search} workspaceId={workspaceId} showHeading={false} />
    </div>
  );
}

function SkybotTasksSidebarItem({ workspaceId, active }: { workspaceId: string; active: boolean }) {
  const { t } = useI18n();
  const to = `/w/${encodeURIComponent(workspaceId)}/tasks`;
  return (
    <Link
      to={to}
      onMouseEnter={() => preloadRoute(to)}
      onFocus={() => preloadRoute(to)}
      className={sidebarItemVariants()}
      title={t("chat.interface.taskScopeHint")}
      aria-current={active ? "page" : undefined}
    >
      <Workflow className="size-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate">{t("catalog.final.tasks")}</span>
    </Link>
  );
}

function ChatNavigation({ en, search, workspaceId, showHeading = true }: {
  en: boolean;
  search: string;
  workspaceId: string;
  showHeading?: boolean;
}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const machines = useQuery({ queryKey: ["personal-development-environment"], queryFn: () => listDevelopmentEnvironments(), staleTime: 30_000 });
  const environment = machines.data?.find((item) => !item.deletedAt && item.status !== "deleted");
  const cloudState = agentEnvironmentState(environment, machines.isPending, machines.isError);
  return (
    <nav data-slot="role-shell-context-nav" className="shell-slim-scroll flex min-h-0 flex-1 flex-col overflow-y-auto px-3 py-3" aria-label={t("shell.navigation.chatContext")}>
      {showHeading && (
        <div className="shrink-0 px-2 pt-2" data-slot="skybot-navigation-heading">
          <div className="flex min-w-0 items-center gap-2">
            <h2 className="flex min-w-0 flex-1 items-center gap-2 text-sm font-semibold">
              <AgentAvatarIcon size={16} />
              {t("product.skybot")}
            </h2>
            <SkybotConversationActions action="search" workspaceId={workspaceId} search={search} />
          </div>
          <p className="mt-1 text-xs text-muted-foreground">{t("product.skybot.description")}</p>
        </div>
      )}
      {showHeading && (
        <div className="my-2 space-y-1">
          <SkybotConversationActions action="create" workspaceId={workspaceId} search={search} />
          <SkybotSchedulesSidebarItem workspaceId={workspaceId} />
        </div>
      )}
      <ChatProjectNavigation workspaceId={workspaceId} userId={identity.data?.userId} en={en} search={search} cloudEnvironmentAvailable={isSeamlessChatEnvironmentState(cloudState, environment)} />
    </nav>
  );
}

function SkybotSchedulesSidebarItem({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const to = `/w/${encodeURIComponent(workspaceId)}/skybot/schedules`;
  const triage = useQuery({
    queryKey: ["skybot-schedule-triage", workspaceId, "unread"],
    queryFn: async ({ signal }) => {
      const response = await skybotScheduleTriageList(encodeURIComponent(workspaceId), { filter: "unread", limit: 1 }, { signal });
      return response.data?.unreadCount ?? 0;
    },
    enabled: Boolean(workspaceId),
    retry: false,
    staleTime: 30_000,
    refetchInterval: adaptivePollInterval({ baseMs: 60_000, maxMs: 5 * 60_000 }),
    refetchIntervalInBackground: false,
  });
  const unreadCount = triage.data ?? 0;
  return (
    <NavLink
      to={to}
      onMouseEnter={() => preloadRoute(to)}
      onFocus={() => preloadRoute(to)}
      className={sidebarItemVariants()}
    >
      <CalendarClock className="size-4 shrink-0" aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate">{t("skybot.schedules.navTitle")}</span>
      {unreadCount > 0 && (
        <span
          className="ml-auto shrink-0 rounded-full bg-info-soft px-1.5 py-0.5 text-2xs font-medium tabular-nums text-info"
          aria-label={t("skybot.schedules.unreadDotLabel", { count: unreadCount })}
        >
          {unreadCount}
        </span>
      )}
    </NavLink>
  );
}
