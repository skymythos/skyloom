import { lazy, Suspense, useEffect } from "react";
import { activeEdition } from "../../edition";
import { useI18n } from "../../components/use-i18n";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, useSearchParams } from "react-router-dom";
import { MyAiPageFrame as PageFrame, PageState } from "../../components/product/page";
import { QueryError } from "./query-error";
import {
  EmployeeHeader,
} from "../../components/employee/employee-components";
import {
  colleagueQueryKey,
  type ColleagueApi,
  type ColleagueScope,
  type Employee,
} from "../../store/colleague-store";

const EmployeeCatalog = lazy(() => import("../employee-catalog").then((m) => ({ default: m.EmployeeCatalog })));
const EmployeeDetail = lazy(() => import("./employee-detail").then((m) => ({ default: m.EmployeeDetail })));
const EmployeeCultivation = lazy(() => import("../../components/employee/employee-cultivation").then((m) => ({ default: m.EmployeeCultivation })));
const FormationPage = lazy(() => import("./formation-page").then((m) => ({ default: m.FormationPage })));
const SkyBotSettings = lazy(() => import("./skybot-settings-page").then((m) => ({ default: m.SkyBotSettings })));

export interface MyAiPageProps extends ColleagueScope {
  api: ColleagueApi;
  onStartCollaboration: (employee: Employee) => void;
}

/** 路由承担页内选择，私有查询绑定 owner + Workspace；离开作用域即清理。 */
export function MyAiPage(props: MyAiPageProps) {
  return (
    <MyAiScopedPage key={`${props.ownerId}:${props.workspaceId}`} {...props} />
  );
}
function MyAiScopedPage({
  ownerId,
  workspaceId,
  api,
  onStartCollaboration,
}: MyAiPageProps) {
  const { t } = useI18n();
  const scope = { ownerId, workspaceId };
  const [params, setParams] = useSearchParams();
  const section = params.get("section");
  const trainingId = params.get("train") ?? "";
  const employeeId = trainingId || params.get("employee") || "";
  const legacyTabs: Record<string, string> = { overview: "teach", work: "teach", abilities: "teach", definition: "teach", configuration: "teach", records: "teach", recalls: "teach", sources: "teach", versions: "teach", usage: "teach", capabilities: "mcp", execution: "mcp", cultivation: "training", training: "training", trial: "trial" };
  const rawTab = params.get("tab");
  const tab = ["teach", "mcp", "training", "trial", "memory"].includes(rawTab ?? "") ? rawTab! : legacyTabs[rawTab ?? ""] ?? "teach";
  const queryClient = useQueryClient();
  useEffect(
    () => () => {
      void queryClient.cancelQueries({
        queryKey: colleagueQueryKey({ ownerId, workspaceId }),
      });
      queryClient.removeQueries({
        queryKey: colleagueQueryKey({ ownerId, workspaceId }),
      });
    },
    [queryClient, ownerId, workspaceId],
  );
  function navigate(values: Record<string, string | undefined>) {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(values)) {
      if (value) next.set(key, value);
      else next.delete(key);
    }
    setParams(next);
  }
  const employee = useQuery({
    queryKey: colleagueQueryKey(scope, "employee", employeeId),
    queryFn: ({ signal }) => api.get({ ...scope, employeeId }, signal),
    enabled: !["skybot", "about-me", "memory"].includes(section ?? "") && Boolean(employeeId),
    retry: false,
    gcTime: 0,
  });
  const skybotParams = new URLSearchParams(params);
  skybotParams.set("section", "skybot");
  const requestedTab = params.get("tab");
  const defaultSkybotTab = params.has("memoryId") || params.has("memorySource") ? "memory" : "overview";
  const explicitSkybotTab = requestedTab && ["overview", "about", "memory", "records", "recalls", "capabilities"].includes(requestedTab) ? requestedTab : undefined;
  const skybotTab = explicitSkybotTab ?? defaultSkybotTab;
  skybotParams.set("tab", section === "about-me" ? "about" : section === "memory" ? explicitSkybotTab ?? "memory" : skybotTab);
  skybotParams.delete("employee");
  const skybotPath = `/w/${encodeURIComponent(workspaceId)}/my-ai?${skybotParams}`;
  if (!["skybot", "about-me", "memory", "market", "creations"].includes(section ?? "") && !employeeId && params.get("create") !== "experience" && !params.get("operation")) return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot`} />;
  if (section === "about-me" || section === "memory") {
    return <Navigate replace to={skybotPath} />;
  }
  if (employee.data?.kind === "root") return <Navigate replace to={skybotPath} />;
  const fallback = <PageState kind="loading" title={t("common.loading")} />;
  if (section === "market" || section === "creations") return <Suspense fallback={fallback}><EmployeeCatalog view={section === "market" ? "market" : "creations"} /></Suspense>;
  if (section === "skybot") return <Suspense fallback={fallback}><SkyBotSettings ownerId={ownerId} workspaceId={workspaceId} api={api} onStartCollaboration={onStartCollaboration} /></Suspense>;
  if (trainingId) {
    if (employee.isPending) return <PageState kind="loading" title={t("chat.myAiPage.loadingEmployees")} />;
    if (employee.isError) return <QueryError error={employee.error} retry={() => void employee.refetch()} />;
    if (!employee.data?.canTrain) return <PageState kind="error" title={t("employee.workbench.trainingDenied")} />;
    return <Suspense fallback={fallback}><FormationPage key={trainingId} scope={scope} api={api} trainingEmployee={employee.data} /></Suspense>;
  }
  if (params.get("create") === "experience" || params.get("operation")) return <Suspense fallback={fallback}><FormationPage scope={scope} api={api} /></Suspense>;
  return (
    <section
      data-slot="my-ai-content"
      className="h-full min-h-0 w-full min-w-0 overflow-auto bg-background text-foreground"
      aria-label={t("chat.myAiPage.myAIContent")}
    >
      <PageFrame className="flex min-h-full flex-col gap-5">
        {employee.isPending && <PageState kind="loading" title={t("chat.myAiPage.loadingEmployees")} />}
        {employee.isError && <QueryError error={employee.error} retry={() => void employee.refetch()} />}
        {!employee.isError && employee.data && <>
          <EmployeeHeader
            employee={employee.data}
            workspaceId={workspaceId}
            scope={scope}
            api={api}
            onStart={() => onStartCollaboration(employee.data)}
          />
          {employee.data.canTrain && activeEdition().renderEmployeeManagedAgents({ workspaceId, employeeId: employee.data.id, active: employee.data.lifecycle === "active" })}
          <Suspense fallback={fallback}>
            <EmployeeDetail
              key={employeeId}
              employee={employee.data}
              scope={scope}
              api={api}
              tab={tab}
              onTab={value => navigate({ tab: value, view: undefined })}
              cultivation={employee.data.canTrain ? <EmployeeCultivation employee={employee.data} scope={scope} api={api} onApplied={() => void queryClient.invalidateQueries({ queryKey: colleagueQueryKey(scope) })} /> : undefined}
              onOpenTrainingChanges={() => navigate({ tab: "training", view: "changes" })}
              onOpenWork={() => navigate({ panel: "work" })}
            />
          </Suspense>
        </>}
      </PageFrame>
    </section>
  );
}
