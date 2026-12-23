import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearchParams } from "react-router-dom";
import { ArrowRight, ChevronRight, FileText, History, Puzzle, UserRound } from "lucide-react";
import { useI18n } from "../../components/use-i18n";
import { PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { ResourceActionLink } from "../../components/resource-actions";
import { localizeColleague } from "../../lib/i18n/chat-colleague-projection";
import { colleagueQueryKey, type ColleagueApi, type ColleagueScope, type Employee, type Experience } from "../../store/colleague-store";
import { ExperienceEvidenceDrawer } from "../../components/employee/employee-components";
import { EmployeeSourceChatLink } from "../../components/employee/employee-source-chat-link";
import { EmployeeAttention } from "../../components/employee/employee-attention";
import { QueryError } from "./query-error";
import { EmployeeOverviewRecords } from "./employee-overview-records";
import { hasPersonalSandboxUnavailable, isAgentServerUnavailable } from "./personal-sandbox-banner";
import { cn } from "../../lib/utils";

/** 员工与 SkyBot 共用工作概览；历史筛选单独进入查询视图。 */
export function EmployeeWorkOverview({ employee, scope, api, onView, hideDefinition = false, sandboxOffline = false, onSandboxUnavailable }: {
  employee: Employee;
  scope: ColleagueScope;
  api: ColleagueApi;
  onView?: (view: string) => void;
  /** 统一详情的「工作」页不重复展示完整定义。 */
  hideDefinition?: boolean;
  sandboxOffline?: boolean;
  onSandboxUnavailable?: () => void;
}) {
  const { t, formatDateTime } = useI18n();
  const [evidence, setEvidence] = useState<Experience | null>(null);
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const isRoot = employee.kind === "root";
  const view = (tab: string) => {
    if (onView && tab !== "experience" && !(isRoot && tab === "memory")) return onView(tab);
    const next = new URLSearchParams(params);
    next.set("tab", tab === "experience" ? "memory" : tab);
    if (tab === "experience") next.set("memorySource", "experience");
    else if (isRoot && tab === "memory") next.delete("memorySource");
    navigate({ search: next.toString() });
  };
  const definition = useQuery({ queryKey: colleagueQueryKey(scope, "overview-definition", employee.id, employee.revision), queryFn: ({ signal }) => api.definition!({ ...scope, employeeId: employee.id }, signal), enabled: !hideDefinition && employee.kind !== "root" && Boolean(api.definition), retry: false });
  const records = useQuery({ queryKey: colleagueQueryKey(scope, "overview-records", employee.id, employee.revision), queryFn: ({ signal }) => api.records({ ...scope, employeeId: employee.id, page: 1, size: 3 }, signal), retry: false });
  const experience = useQuery({ queryKey: colleagueQueryKey(scope, "overview-experience", employee.id, employee.revision), queryFn: ({ signal }) => api.experience({ ...scope, employeeId: employee.id, size: 2, scope: "all", status: "all" }, signal), retry: false });
  const recordsErrorUnavailable = records.isError && isAgentServerUnavailable(records.error);
  const experienceErrorUnavailable = experience.isError && isAgentServerUnavailable(experience.error);
  const recordsPartialOffline = hasPersonalSandboxUnavailable(records.data?.unavailableSources);
  const experiencePartialOffline = hasPersonalSandboxUnavailable(experience.data?.unavailableSources);
  const detectedUnavailable = recordsErrorUnavailable || experienceErrorUnavailable || recordsPartialOffline || experiencePartialOffline;
  const onUnavailableRef = useRef(onSandboxUnavailable);
  onUnavailableRef.current = onSandboxUnavailable;
  useEffect(() => {
    if (detectedUnavailable) onUnavailableRef.current?.();
  }, [detectedUnavailable]);
  const recordsSandboxUnavailable = recordsErrorUnavailable || recordsPartialOffline || (isRoot && sandboxOffline);
  const experienceSandboxUnavailable = experienceErrorUnavailable || experiencePartialOffline || (isRoot && sandboxOffline);
  const definitionContent = <>
      <p className="mt-4 text-xs text-muted-foreground">{t("employee.overview.currentDefinition")}</p>
      <p className="mt-1 break-words">{employee.name}</p>
      {definition.isError && <QueryError error={definition.error} retry={() => void definition.refetch()} />}
      {definition.data?.configuration.capabilities.length ? <ul className="mt-4 space-y-2 text-xs text-muted-foreground">{definition.data.configuration.capabilities.map(item => <li key={`${item.kind}:${item.name}:${item.version}`} className="break-words">{item.name} · {item.version}</li>)}</ul> : null}
      <p className="mt-4 whitespace-pre-wrap break-words text-xs leading-6 text-muted-foreground">{employee.responsibility}</p>
  </>;
  return <div className="@container min-w-0">
    <div data-slot="page-section" className={cn("grid min-w-0 gap-8", hideDefinition ? "grid-cols-1" : isRoot ? "grid-cols-1 @3xl:grid-cols-[minmax(0,1fr)_16rem]" : "mt-5 grid-cols-[minmax(0,1fr)_16rem]")}>
    <div className="min-w-0 space-y-8">
      {employee.kind === "root" && <EmployeeAttention scope={scope} sandboxOffline={sandboxOffline} onSandboxUnavailable={onSandboxUnavailable} />}
      <PageSection variant="plain" title={t(employee.kind === "root" ? "employee.overview.coordinatedWork" : "employee.overview.recentWork")} actions={<Button variant="link" size="inline" onClick={() => view("records")}>{t("employee.overview.allWork")}{isRoot && <ArrowRight aria-hidden="true" className="size-3.5" />}</Button>}>
        {records.isPending && <p role="status" className="text-xs text-muted-foreground">{t("chat.myAiPage.loadingWorkRecords")}</p>}
        {records.isError && !recordsErrorUnavailable && <QueryError error={records.error} retry={() => void records.refetch()} />}
        {recordsErrorUnavailable && <p role="status" className="text-xs text-muted-foreground">{t("employee.overview.noNonSessionWork")}</p>}
        {records.data?.items.length === 0 && <p className={cn("py-3", recordsSandboxUnavailable ? "text-xs text-muted-foreground" : "text-sm text-muted-foreground")}>{t(recordsSandboxUnavailable ? "employee.overview.noNonSessionWork" : "employee.overview.noWork")}</p>}
        {isRoot && records.data && records.data.items.length > 0 && <EmployeeOverviewRecords items={records.data.items} workspaceId={scope.workspaceId} />}
        {!isRoot && records.data?.items.map(item => localizeColleague(item, t)).map(record => <article key={record.id} className="space-y-2 border-b border-border py-3 text-sm">
          <div className="flex items-start gap-3"><strong className="min-w-0 flex-1 break-words font-medium">{record.goal}</strong><span className="shrink-0 text-xs text-muted-foreground">{record.status}</span></div>
          {record.contribution && <p className="break-words text-xs text-muted-foreground">{record.contribution}</p>}
          {record.deliveredAt && <p className="text-xs text-muted-foreground">{formatDateTime(record.deliveredAt)}</p>}
          {!record.sourceChat && <p className="text-xs text-muted-foreground">{t("employee.overview.sourceUnavailable")}</p>}
          <EmployeeSourceChatLink source={record.sourceChat} workspaceId={scope.workspaceId} />
          {record.taskHref && <ResourceActionLink to={record.taskHref}>{t("chat.myAiPage.viewJobs")}</ResourceActionLink>}
          {!record.sourceChat && record.href && record.href !== record.taskHref && <ResourceActionLink to={record.href}>{t("skybot.settings.viewSourceWork")}</ResourceActionLink>}
        </article>)}
        {records.data && records.data.items.length > 0 && recordsSandboxUnavailable && <p role="status" className="mt-2 text-xs text-muted-foreground">{t("employee.overview.workPartialSandboxOffline")}</p>}
      </PageSection>
      <PageSection variant="plain" title={t("employee.overview.experience")} actions={<Button variant="link" size="inline" onClick={() => view(employee.kind === "root" ? "experience" : "memory")}>{t("employee.overview.allExperience")}</Button>}>
        {experience.isPending && <p role="status" className="text-xs text-muted-foreground">{t("chat.myAiPage.loadingMemoriesAndExperiences")}</p>}
        {experience.isError && !experienceErrorUnavailable && <QueryError error={experience.error} retry={() => void experience.refetch()} />}
        {experienceErrorUnavailable && <p role="status" className="text-xs text-muted-foreground">{t("employee.overview.noNonSessionExperience")}</p>}
        {experience.data?.items.length === 0 && <p className={cn("py-3", experienceSandboxUnavailable ? "text-xs text-muted-foreground" : "text-sm text-muted-foreground")}>{t(experienceSandboxUnavailable ? "employee.overview.noNonSessionExperience" : "employee.overview.noExperience")}</p>}
        {experience.data?.items.map(item => localizeColleague(item, t)).map(entry => <article key={entry.id} className="min-w-0 space-y-2 border-b border-border py-3"><h3 className="text-sm font-medium">{entry.title}</h3>{entry.content !== undefined && <p className="line-clamp-3 whitespace-pre-wrap break-words text-xs text-muted-foreground">{entry.content}</p>}<Button variant="link" size="inline" className="h-auto max-w-full justify-start whitespace-normal text-left break-words" onClick={() => setEvidence(entry)}>{t("employee.employeeComponents.viewSource", { value1: entry.title })}</Button></article>)}
        {experience.data && experience.data.items.length > 0 && experienceSandboxUnavailable && <p role="status" className="mt-2 text-xs text-muted-foreground">{t("employee.overview.experiencePartialSandboxOffline")}</p>}
      </PageSection>
      {!isRoot && <Button variant="link" size="inline" onClick={() => view("recalls")}>{t("chat.myAiPage.memoryRecall")}</Button>}
    </div>
    {!hideDefinition && <div className={cn("min-w-0 self-start", isRoot && "row-start-1 grid grid-cols-2 gap-8 @3xl:col-start-2 @3xl:grid-cols-1 @3xl:border-l @3xl:border-border @3xl:pl-6")}>
      {isRoot && <aside aria-label={t("employee.overview.memoryAndUnderstanding")}>
        <PageSection variant="plain" title={t("employee.overview.memoryAndUnderstanding")}>
          <div className="grid gap-1">
            <Button variant="ghost" className="w-full justify-start" onClick={() => view("about")}><UserRound aria-hidden="true" />{t("chat.myAiNavigation.aboutMe")}<ChevronRight aria-hidden="true" className="ml-auto size-3.5" /></Button>
            <Button variant="ghost" className="w-full justify-start" onClick={() => view("memory")}><FileText aria-hidden="true" />{t("skybot.settings.rememberedThings")}<ChevronRight aria-hidden="true" className="ml-auto size-3.5" /></Button>
            <Button variant="ghost" className="w-full justify-start" onClick={() => view("recalls")}><History aria-hidden="true" />{t("chat.myAiPage.memoryRecall")}<ChevronRight aria-hidden="true" className="ml-auto size-3.5" /></Button>
            <Button variant="ghost" className="w-full justify-start" onClick={() => view("capabilities")}><Puzzle aria-hidden="true" />{t("skybot.capabilities.settingsNav")}<ChevronRight aria-hidden="true" className="ml-auto size-3.5" /></Button>
          </div>
        </PageSection>
      </aside>}
    <aside aria-label={t("employee.overview.definition")} className={cn("min-w-0 text-sm", !isRoot && "rounded-lg bg-muted/40 p-5")}>
      {isRoot ? <PageSection variant="plain" title={t("employee.overview.definition")}>{definitionContent}</PageSection> : <><h2 className="font-semibold">{t("employee.overview.definition")}</h2>{definitionContent}</>}
    </aside>
    </div>}
    {evidence && <ExperienceEvidenceDrawer entry={evidence} scope={scope} api={api} onClose={() => setEvidence(null)} />}
    </div>
  </div>;
}
