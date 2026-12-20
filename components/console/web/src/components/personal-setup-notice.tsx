import { useConsoleStateQuery as useQuery } from "./console-state-provider";
import { } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { listDevelopmentEnvironments } from "../lib/http-api";
import { agentEnvironmentState } from "../lib/agent-environment-readiness";
import { loadSetupReadiness } from "../lib/onboarding-readiness";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useI18n } from "./use-i18n";

/** 缺配置只提示对应能力与入口，不阻止浏览正式页面。读取失败不当作未配置。 */
export function PersonalSetupNotice({ userId, workspaceId }: { userId: string; workspaceId: string }) {
  const { t } = useI18n();
  const configuration = useQuery({ queryKey: ["onboarding", "readiness", userId, workspaceId, false], queryFn: () => loadSetupReadiness(false, workspaceId), retry: false, staleTime: 30_000, refetchOnMount: "always" });
  const sandbox = useQuery({
    queryKey: ["personal-development-environment", userId],
    queryFn: () => listDevelopmentEnvironments(),
    retry: false,
    staleTime: 30_000,
    refetchInterval: adaptivePollInterval({
      baseMs: 5_000,
      maxMs: 30_000,
      when: (query) => {
        if (query.state.status === "error") return false;
        if (query.state.status === "success" && agentEnvironmentState(query.state.data?.[0], false, false) === "ready") return false;
        return true;
      },
    }),
  });
  const root = `/w/${encodeURIComponent(workspaceId)}`;
  const links = [
    ...(configuration.isSuccess && !configuration.data["personal-git"] ? [{ label: t("onboarding.missingGit"), to: `${root}/connectors?connector=git` }] : []),
    ...(configuration.isSuccess && !configuration.data["personal-llm"] ? [{ label: t("onboarding.missingModel"), to: `${root}/connectors?connector=model` }] : []),
    ...(sandbox.isSuccess && agentEnvironmentState(sandbox.data[0], false, false) !== "ready" ? [{ label: t("onboarding.missingSandbox"), to: `${root}/development-environments` }] : []),
  ];
  const failed = configuration.isError || sandbox.isError;
  if (!links.length && !failed) return null;
  return <aside data-slot="personal-setup-notice" aria-label={t("onboarding.missingTitle")} className="flex shrink-0 flex-wrap items-center gap-x-5 gap-y-2 border-b border-border bg-muted/40 px-7 py-3 text-xs xl:px-10">
    <span className="text-muted-foreground">{t("onboarding.missingTitle")}</span>
    {links.map(link => <Link key={link.label} className="rounded-sm text-foreground underline underline-offset-4 outline-none focus-visible:ring-3 focus-visible:ring-focus-soft" to={link.to}>{link.label}</Link>)}
    {failed && <span role="status" className="text-muted-foreground">{t("onboarding.statusUnknown")}</span>}
  </aside>;
}
