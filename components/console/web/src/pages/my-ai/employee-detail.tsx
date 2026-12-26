import { activeEdition } from "../../edition";import { splitToolPolicies, withToolPolicies } from "../../lib/employee/mcp-policies";
import { CursorPagination, useCursorPagination } from "../../components/cursor-pagination";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useI18n } from "../../components/use-i18n";
import { localizeColleague } from "../../lib/i18n/chat-colleague-projection";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { Disclosure } from "../../components/ui/disclosure";
import { SelectControl } from "../../components/ui/select";
import { ResourceActions, ResourceActionButton, ResourceActionLink } from "../../components/resource-actions";
import { EmployeeExperienceList } from "../../components/employee/employee-components";
import { colleagueQueryKey, type Employee, type ColleagueScope, type ColleagueApi } from "../../store/colleague-store";
import { listChatProjects } from "../../api/chat-projects";
import { chatProjectURL } from "../../components/chat-navigation-section";
import { RootMemoryPanel } from "./root-memory-panel";
import { ProjectMemoryPanel } from "./project-memory-panel";
import { EmployeeRecallPanel } from "./employee-recall-panel";
import { EmployeeSourceChatLink } from "../../components/employee/employee-source-chat-link";
import { EmployeeWorkOverview } from "./employee-overview";
import { Button } from "../../components/ui/button";
import { QueryError } from "./query-error";
import { hasPersonalSandboxUnavailable, isAgentServerUnavailable } from "./personal-sandbox-banner";
import { EmployeeCultivationFallback, EmployeeTrialPanel, EmployeeWorkspace, type EmployeeEditorTab } from "./employee-workspace";
import { EmployeeTeachEditor, teachCapabilities, type EmployeeTeachValue } from "../../components/employee/employee-teach-editor";
import { EmployeeMcpEditor } from "../../components/employee/employee-mcp-editor";
import { SaveButton } from "../../components/ui/save-button";
import { createRequestId } from "../../lib/request-id";
import { useSettingsMutation } from "../../lib/settings-mutation";

function EmployeeHistory({
  employee,
  scope,
  api,
  tab,
  onTab,
  experiencePanel,
  recallPanel,
  sandboxOffline = false,
  onSandboxUnavailable,
}: {
  employee: Employee;
  scope: ColleagueScope;
  api: ColleagueApi;
  tab: string;
  onTab: (value: string) => void;
  experiencePanel?: ReactNode;
  recallPanel?: ReactNode;
  sandboxOffline?: boolean;
  onSandboxUnavailable?: () => void;
}) {
  const { t, formatDateTime } = useI18n();
  const selectedTab = tab;
  const [page, setPage] = useState(1);
  const [experienceScope, setExperienceScope] = useState("all");
  const [status, setStatus] = useState("all");
  const paging = useCursorPagination(JSON.stringify([employee.id,experienceScope,status]));
  const [params, setParams] = useSearchParams();
  // 条目深链优先定位个人记忆，避免来源切换后浏览器后退仍留在经验列表。
  const requestedMemorySource = params.get("memorySource");
  const requestedMemoryScope = params.get("memoryScope");
  const memorySource: "personal" | "project" | "experience" =
    params.has("memoryId")
      ? "personal"
      : requestedMemorySource === "experience"
        ? "experience"
        : requestedMemorySource === "project" || requestedMemoryScope === "project"
          ? "project"
          : "personal";
  const showExperience = employee.kind !== "root" || memorySource === "experience";
  const pendingMemorySource = useRef<string | null>(null);
  useEffect(() => { pendingMemorySource.current = null; }, [params]);
  const queryClient = useQueryClient();
  const records = useQuery({
    queryKey: colleagueQueryKey(
      scope,
      "records",
      employee.id,
      employee.revision,
      page,
    ),
    queryFn: ({ signal }) =>
      api.records(
        { ...scope, employeeId: employee.id, page, size: 20 },
        signal,
      ),
    enabled: selectedTab === "records",
    retry: false,
    gcTime: 0,
  });
  const hasExperienceFilter = experienceScope !== "all" || status !== "all" || page > 1;
  function selectMemorySource(value: string) {
    // 页签的鼠标与焦点回调可能连续到达，路由提交前也只请求一次。
    if (value === memorySource || pendingMemorySource.current === value) return;
    pendingMemorySource.current = value;
    const next = new URLSearchParams(params);
    next.set("tab", "memory");
    next.delete("memoryId");
    next.delete("memoryScope");
    if (value === "experience" || value === "project") next.set("memorySource", value);
    else next.delete("memorySource");
    setParams(next);
    setPage(1);
  }
  function clearExperienceFilters() {
    setExperienceScope("all");
    setStatus("all");
    setPage(1);
  }
  const experience = useQuery({
    queryKey: colleagueQueryKey(
      scope,
      "experience",
      employee.id,
      employee.revision,
      experienceScope,
      status,
      paging.cursor,
    ),
    queryFn: ({ signal }) =>
      api.experience(
        {
          ...scope,
          employeeId: employee.id,
          cursor:paging.cursor,
          size: 20,
          scope: experienceScope,
          status,
        },
        signal,
      ),
    enabled: selectedTab === "memory" && showExperience && !(employee.kind === "root" && experiencePanel),
    retry: false,
    gcTime: 0,
  });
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
  const isRoot = employee.kind === "root";
  const recordsSandboxUnavailable = recordsErrorUnavailable || recordsPartialOffline || (isRoot && sandboxOffline);
  const experienceSandboxUnavailable = experienceErrorUnavailable || experiencePartialOffline || (isRoot && sandboxOffline);
  const experienceContent = (
    <>
      {(employee.kind !== "root" || experience.data?.items.length || hasExperienceFilter) ? <div className="flex flex-wrap items-center gap-3">
        <SelectControl
          ariaLabel={t("chat.myAiPage.screeningByExperienceRange")}
          triggerClassName="w-48"
          placeholder={t("chat.myAiPage.selectionRange")}
          value={experienceScope}
          onChange={(value) => {
            setExperienceScope(value);
            setPage(1);
          }}
          options={[
            { value: "all", label: t("chat.myAiPage.allScopeOfAuthority") },
            { value: "personal", label: t("chat.myAiPage.commonToMe") },
            { value: "workspace", label: t("chat.myAiPage.currentWorkspace") },
            { value: "project", label: t("chat.myAiPage.projectsInTheCurrentWorkspace") },
          ]}
        />
        <SelectControl
          ariaLabel={t("chat.myAiPage.experienceStatusFilter")}
          triggerClassName="w-48"
          placeholder={t("chat.myAiPage.selectStatus")}
          value={status}
          onChange={(value) => {
            setStatus(value);
            setPage(1);
          }}
          options={[
            { value: "all", label: t("chat.myAiPage.allStatus") },
            { value: "effective", label: t("chat.myAiPage.active") },
            { value: "accumulating", label: t("chat.myAiPage.accumulating") },
            { value: "counterexample", label: t("chat.myAiPage.counterexamplesFound") },
            { value: "excluded", label: t("chat.myAiPage.excluded") },
          ]}
        />
      </div> : null}
      {experience.isPending && <p role="status">{t("chat.myAiPage.loadingMemoriesAndExperiences")}</p>}
      {experience.isError && !experienceErrorUnavailable && (
        <QueryError
          error={experience.error}
          retry={() => void experience.refetch()}
        />
      )}
      {experienceErrorUnavailable && <p role="status" className="py-3 text-xs text-muted-foreground">{t("employee.overview.noNonSessionExperience")}</p>}
      {!experience.isError && experience.data && (
        <>
          {employee.kind === "root" && experience.data.items.length === 0 ? <p className={experienceSandboxUnavailable ? "py-3 text-xs text-muted-foreground" : "py-3 text-sm text-muted-foreground"}>
            {experienceSandboxUnavailable
              ? t("employee.overview.noNonSessionExperience")
              : t(hasExperienceFilter ? "skybot.settings.noMatchingExperience" : "skybot.settings.noExperience")}
            {hasExperienceFilter && <ResourceActionButton className="ml-2" onClick={clearExperienceFilters}>{t("skybot.settings.clearFilters")}</ResourceActionButton>}
          </p> : <EmployeeExperienceList
            items={experience.data.items}
            scope={scope}
            api={api}
            hideEmptyGroups={employee.kind === "root"}
            onChanged={() =>
              void queryClient.invalidateQueries({
                queryKey: colleagueQueryKey(scope),
              })
            }
          />}
          {experience.data.items.length > 0 && experienceSandboxUnavailable && <p role="status" className="text-xs text-muted-foreground">{t("employee.overview.experiencePartialSandboxOffline")}</p>}
          <CursorPagination page={paging.page} nextCursor={experience.data.nextCursor} busy={experience.isFetching} onPrevious={paging.previous} onNext={() => paging.next(experience.data?.nextCursor ?? "")} />
        </>
      )}
    </>
  );
  return (
    <div className="min-h-0 min-w-0">
      {selectedTab === "records" && <section className="space-y-3">
        {records.isPending && <p role="status">{t("chat.myAiPage.loadingWorkRecords")}</p>}
        {records.isError && !recordsErrorUnavailable && (
          <QueryError
            error={records.error}
            retry={() => void records.refetch()}
          />
        )}
        {recordsErrorUnavailable && <p role="status" className="py-3 text-xs text-muted-foreground">{t("employee.overview.noNonSessionWork")}</p>}
        {!records.isError && records.data && (
          <>
            {records.data.items.length === 0 && (
              <p className={recordsSandboxUnavailable ? "py-3 text-xs text-muted-foreground" : "py-6 text-sm text-muted-foreground"}>
                {recordsSandboxUnavailable
                  ? t("employee.overview.noNonSessionWork")
                  : employee.status === "ready"
                    ? t("chat.myAiPage.employeesAreReadyToStartCollaborating")
                    : t("chat.myAiPage.thereIsCurrentlyNoWorkRecordWithin")}
              </p>
            )}
            {records.data.items.map(item => localizeColleague(item, t)).map((record) => (
              <article key={record.id} className="border-b border-border py-3">
                <div className="flex flex-wrap items-center gap-3">
                  <strong className="min-w-0 flex-1 break-words text-sm">
                    {record.goal}
                  </strong>
                  <span className="text-xs text-muted-foreground">
                    {record.status}
                    {record.deliveredAt ? ` · ${formatDateTime(record.deliveredAt)}` : ""}
                  </span>
                  <EmployeeSourceChatLink source={record.sourceChat} workspaceId={scope.workspaceId} />
                  {record.taskHref && <ResourceActionLink to={record.taskHref}>{t("chat.myAiPage.viewJobs")}</ResourceActionLink>}
                  {!record.sourceChat && record.href && record.href !== record.taskHref && (
                    <ResourceActionLink to={record.href}>
                      {t("chat.myAiPage.viewJobs")}</ResourceActionLink>
                  )}
                </div>
                {!record.sourceChat && <p className="text-xs text-muted-foreground">{t("employee.overview.sourceUnavailable")}</p>}
                {record.contribution && (
                  <p className="mt-1 text-xs text-muted-foreground">
                    {record.contribution}
                  </p>
                )}
                {record.details.length > 0 && (
                  <Disclosure title={t("chat.myAiPage.executionAndGuidance")} className="mt-2">
                    {record.details.map((detail, index) => (
                      <p key={index} className="break-words text-xs">
                        {detail}
                      </p>
                    ))}
                  </Disclosure>
                )}
              </article>
            ))}
            {records.data.items.length > 0 && recordsSandboxUnavailable && <p role="status" className="text-xs text-muted-foreground">{t("employee.overview.workPartialSandboxOffline")}</p>}
            <Pagination
              page={page}
              total={records.data.total}
              onChange={setPage}
            />
          </>
        )}
      </section>}
      {selectedTab === "memory" && <section className={employee.kind === "root" ? "space-y-6 pt-4" : "space-y-3"}>
        {employee.kind !== "root" && <p className="pt-3 text-xs leading-5 text-muted-foreground">{t("chat.myAiPage.theFollowingEntriesBelongToYouCan", { value1: employee.name })}</p>}
        <section className="space-y-3" aria-label={t("skybot.settings.rememberedThings")}>
          {employee.kind === "root" ? <Tabs value={memorySource} activationMode="manual" onValueChange={selectMemorySource} className="space-y-3">
            <TabsList className="max-w-full overflow-x-auto whitespace-nowrap" aria-label={t("skybot.settings.memoryCategories")}>
              <TabsTrigger value="personal">{t("skybot.settings.memoryEntries")}</TabsTrigger>
              <TabsTrigger value="project">{t("skybot.memory.projectTab")}</TabsTrigger>
              <TabsTrigger value="experience">{t("skybot.settings.experienceEntries")}</TabsTrigger>
            </TabsList>
            <TabsContent value="personal">
              {selectedTab === "memory" && memorySource === "personal" && <RootMemoryPanel scope={scope} embedded />}
            </TabsContent>
            <TabsContent value="project">
              {selectedTab === "memory" && memorySource === "project" && <ProjectMemoryPanel scope={scope} />}
            </TabsContent>
            <TabsContent value="experience">{experiencePanel ?? experienceContent}</TabsContent>
          </Tabs> : experienceContent}
        </section>
      </section>}
      {selectedTab === "recalls" && (recallPanel ?? <EmployeeRecallPanel scope={scope} employeeId={employee.id} showPersonalHistory={employee.kind === "root"} sandboxOffline={isRoot ? sandboxOffline : false} onSandboxUnavailable={isRoot ? onSandboxUnavailable : undefined} />)}
    </div>
  );
}
function Pagination({
  page,
  total,
  onChange,
}: {
  page: number;
  total: number;
  onChange: (page: number) => void;
}) {
  const { t } = useI18n();
  return total > 20 ? (
    <footer className="flex items-center justify-between gap-3 text-xs text-muted-foreground">
      <span>
        {t("chat.myAiPage.pageTotalItems", { value1: page, value2: total , count: total })}</span>
      <ResourceActions>
        <ResourceActionButton
          disabled={page === 1}
          onClick={() => onChange(page - 1)}
        >
          {t("chat.myAiPage.previousPage")}</ResourceActionButton>
        <ResourceActionButton
          disabled={page * 20 >= total}
          onClick={() => onChange(page + 1)}
        >
          {t("chat.myAiPage.nextPage")}</ResourceActionButton>
      </ResourceActions>
    </footer>
  ) : null;
}


export interface EmployeeDetailProps {
  employee: Employee;
  scope: ColleagueScope;
  api: ColleagueApi;
  tab: string;
  onTab: (value: string) => void;
  experiencePanel?: ReactNode;
  recallPanel?: ReactNode;
  cultivation?: ReactNode;
  onStartTraining?: () => void;
  onOpenTrainingChanges?: () => void;
  onOpenWork?: () => void;
  sandboxOffline?: boolean;
  onSandboxUnavailable?: () => void;
}

export function EmployeeDetail(props: EmployeeDetailProps) {
  if (props.employee.kind === "root") return <RootEmployeeDetail {...props} />;
  if (props.tab === "memory") return <SpecialistExperience {...props} />;
  return <SpecialistEmployeeDetail {...props} />;
}

function SpecialistExperience(props: EmployeeDetailProps) {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const definition = new URLSearchParams(params);
  definition.set("tab", "teach");
  definition.delete("view");
  return <>
    <ResourceActionLink to={`?${definition}`}>{t("employee.workbench.returnDefinition")}</ResourceActionLink>
    <EmployeeHistory {...props} />
  </>;
}

/** SkyBot 根员工保持原概览、记录、记忆与召回行为；全局指令由独立工作台承载。 */
function RootEmployeeDetail(props: EmployeeDetailProps) {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const projectId = params.get("project") ?? "";
  const projects = useQuery({
    queryKey: ["chat-projects", props.scope.ownerId, props.scope.workspaceId, "skybot-memory"],
    queryFn: () => listChatProjects(props.scope.workspaceId),
    enabled: props.tab === "memory" && Boolean(projectId),
    retry: false,
    gcTime: 0,
  });
  const matchedProject = projectId ? projects.data?.items.find((item) => !item.archived && item.id === projectId) : undefined;
  const history = ["records", "memory", "recalls"].includes(props.tab);
  if (!history) return <EmployeeWorkOverview employee={props.employee} scope={props.scope} api={props.api} onView={props.onTab} sandboxOffline={props.sandboxOffline} onSandboxUnavailable={props.onSandboxUnavailable} />;
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <Button variant="link" size="inline" onClick={() => props.onTab("overview")}>{t("employee.overview.back")}</Button>
        {props.tab === "memory" && matchedProject && (
          <ResourceActionLink to={chatProjectURL(props.scope.workspaceId, matchedProject)}>
            {t("skybot.memory.backToProjectChat", { name: matchedProject.name })}
          </ResourceActionLink>
        )}
      </div>
      <EmployeeHistory {...props} />
    </div>
  );
}

const cleanDirty = { instructions: false, skills: false, model: false, mcp: false };

/** 专业员工四页签：教它做事、接入系统、训练、验收；归属成员可直接保存完整配置或从训练页提炼改进。 */
function SpecialistEmployeeDetail(props: EmployeeDetailProps) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const definition = useQuery({
    queryKey: colleagueQueryKey(props.scope, "definition", props.employee.id, props.employee.revision),
    queryFn: ({ signal }) => props.api.definition!({ ...props.scope, employeeId: props.employee.id }, signal),
    enabled: Boolean(props.api.definition) && !props.employee.configuration,
    retry: false,
  });
  const configuration = props.employee.configuration ?? definition.data?.configuration;
  const workspaceTab: EmployeeEditorTab = ["teach", "mcp", "training", "trial"].includes(props.tab)
    ? (props.tab as EmployeeEditorTab)
    : "teach";
  const [draft, setDraft] = useState<EmployeeTeachValue>();
  const [dirty, setDirty] = useState(cleanDirty);
  useEffect(() => { setDraft(undefined); setDirty(cleanDirty); }, [props.employee.id]);
  useEffect(() => {
    // 外部应用新版本后只丢弃没有本地编辑的旧视图，保留成员正在整理的 Prompt/Skill。
    if (!dirty.instructions && !dirty.skills && !dirty.model && !dirty.mcp) setDraft(undefined);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.employee.revision]);
  const current: EmployeeTeachValue = {
    name: props.employee.name,
    responsibility: configuration?.responsibility ?? "",
    instructions: configuration?.instructions ?? "",
    capabilities: withToolPolicies(teachCapabilities(configuration?.capabilities ?? []), configuration?.mcpToolPolicies),
    model: configuration?.defaultModel,
  };
  const value = draft ?? current;
  const anyDirty = dirty.model || dirty.mcp || dirty.instructions || dirty.skills;
  const emptyInstructions = !value.instructions.trim();
  const canEdit = props.employee.canTrain === true;
  const saveConfiguration = useSettingsMutation({
    meta: { feedback: { error: "employee.platform.editor.saveConfigFailed" } },
    mutationFn: () => {
      if (!configuration) throw new Error("employee configuration unavailable");
      return props.api.save({
        ...props.scope,
        employeeId: props.employee.id,
        expectedRevision: props.employee.revision,
        displayName: props.employee.name,
        configuration: {
          responsibility: configuration.responsibility,
          instructions: value.instructions,
          ...splitToolPolicies(value.capabilities, configuration.mcpToolPolicies),
          ...(value.model ? { defaultModel: value.model } : {}),
          roles: configuration.roles ?? [],
        },
        idempotencyKey: createRequestId(),
      });
    },
    onSuccess: saved => {
      queryClient.setQueryData(colleagueQueryKey(props.scope, "employee", props.employee.id), saved);
      void queryClient.invalidateQueries({ queryKey: colleagueQueryKey(props.scope) });
      setDraft(previous => previous ? {
        ...previous,
        instructions: saved.configuration?.instructions ?? previous.instructions,
        model: saved.configuration?.defaultModel,
        capabilities: withToolPolicies(teachCapabilities(saved.configuration?.capabilities ?? []), saved.configuration?.mcpToolPolicies),
      } : previous);
      setDirty(cleanDirty);
    },
  });
  function updateTeach(patch: Partial<EmployeeTeachValue>) {
    setDraft({ ...value, ...patch });
    setDirty(previous => ({
      ...previous,
      instructions: previous.instructions || patch.instructions !== undefined,
      skills: previous.skills || patch.capabilities !== undefined,
      model: previous.model || patch.model !== undefined,
    }));
  }
  function updateMcp(capabilities: EmployeeTeachValue["capabilities"]) {
    setDraft({ ...value, capabilities });
    setDirty(previous => ({ ...previous, mcp: true }));
  }
  const busy = saveConfiguration.isPending;
  const trainingEnabled = activeEdition().capabilities.employeeAutonomousTraining, runtimeActions = canEdit ? <div className="grid gap-3" aria-busy={busy}>
    <p className="text-sm leading-6 text-muted-foreground">{t(trainingEnabled ? "employee.platform.editor.runtimeHint" : "employee.platform.editor.runtimeHintBasic")}</p>
    <div className="flex flex-wrap items-center gap-2">
      <SaveButton
        pending={saveConfiguration.isPending}
        disabled={busy || !anyDirty || emptyInstructions || !configuration || saveConfiguration.isPending}
        title={!configuration ? t("employee.platform.editor.configUnavailableHint") : emptyInstructions ? t("employee.platform.editor.proposeEmpty") : !anyDirty ? t("employee.platform.editor.saveConfigDisabledHint") : undefined}
        onClick={() => saveConfiguration.mutate()}
      >
        {t("employee.platform.editor.saveConfig")}
      </SaveButton>
      {trainingEnabled && <Button variant="outline" disabled={busy} onClick={() => props.onOpenTrainingChanges?.()}>{t("employee.platform.editor.goTraining")}</Button>}
    </div>
    {emptyInstructions && <p role="alert" className="text-sm text-destructive">{t("employee.platform.editor.proposeEmpty")}</p>}
  </div> : <p className="text-sm leading-6 text-muted-foreground">{t("employee.platform.trial.readOnly")}</p>;
  const lockedEditor = busy ? "pointer-events-none" : "";
  const teach = (
    <div className="grid gap-4" aria-busy={busy}>
      <fieldset disabled={busy} inert={busy || undefined} className={`m-0 min-w-0 border-0 p-0 ${lockedEditor}`}>
        {definition.isError && !props.employee.configuration && <QueryError error={definition.error} retry={() => void definition.refetch()} />}
        <EmployeeTeachEditor
          value={value}
          onChange={updateTeach}
          workspaceId={props.scope.workspaceId}
          showIdentity={false}
          readOnly={!canEdit}
          skillsReadOnly={!canEdit}
          disabled={busy}
        />
      </fieldset>
      {runtimeActions}
    </div>
  );
  const mcp = <div className="grid gap-5" aria-busy={busy}>
    <fieldset disabled={busy} inert={busy || undefined} className={`m-0 min-w-0 border-0 p-0 ${lockedEditor}`}>
      <EmployeeMcpEditor capabilities={value.capabilities} onChange={updateMcp} workspaceId={props.scope.workspaceId} readOnly={!canEdit} showConnectionsLink />
    </fieldset>
    {runtimeActions}
  </div>;
  const training = props.cultivation ?? <EmployeeCultivationFallback canTrain={canEdit} hasEmployee onStartTraining={props.onStartTraining} />;
  const trial = <EmployeeTrialPanel hasEmployee onOpenWork={props.onOpenWork} />;
  return <EmployeeWorkspace tab={workspaceTab} onTab={props.onTab} teach={teach} mcp={mcp} training={training} trial={trial} />;
}
