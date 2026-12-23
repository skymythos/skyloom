import { useQuery } from "@tanstack/react-query";
import { DegradedHint } from "../../components/fusion-agents/degraded-hint";
import { ComboboxControl, type ComboboxControlOption } from "../../components/ui/combobox";
import { useI18n } from "../../components/use-i18n";
import type { EventTrigger, FlowDefinition } from "../../lib/fusion-agents/contract";
import { githubRepositoryName } from "../../lib/fusion-agents/event-rules";
import { getUserGitCredentials, listGitRepositories } from "../../lib/http-api";
import type { GitRemoteRepository } from "../../lib/types";

type Props = {
  flow: FlowDefinition;
  trigger: EventTrigger;
  onSelectRepository: (repository: GitRemoteRepository) => void;
};

/** 候选来自当前登录人员的 Git 凭据目录；流程已有绑定只用于复用与上限判断。 */
export function EventRepositoryField({ flow, trigger, onSelectRepository }: Props) {
  const { t } = useI18n();
  const credentials = useQuery({
    queryKey: ["user", "git-credentials", trigger.connectorId],
    queryFn: () => getUserGitCredentials(trigger.connectorId),
    retry: false,
  });
  const credentialConfigured = credentials.isSuccess && (credentials.data ?? []).some(
    (item) => item.connectorId === trigger.connectorId && item.configured,
  );
  const catalog = useQuery({
    queryKey: ["git-repositories", trigger.connectorId],
    queryFn: () => listGitRepositories(trigger.connectorId),
    enabled: credentialConfigured,
    retry: false,
  });
  const repositories = (catalog.data ?? []).filter(repository => repository.connectorId === trigger.connectorId);
  const bound = new Set((flow.repositories ?? []).filter(repository => repository.connectorId === trigger.connectorId)
    .map(repository => githubRepositoryName(repository.url)?.toLowerCase()));
  const atLimit = (flow.repositories?.length ?? 0) >= 32;
  const options: ComboboxControlOption[] = repositories.map(repository => ({ value: repository.fullName, label: repository.fullName, disabled: atLimit && !bound.has(repository.fullName.toLowerCase()) }));
  const selected = repositories.find(repository => repository.fullName.toLowerCase() === trigger.subject?.toLowerCase());
  const unavailable = (credentialConfigured ? catalog.isSuccess : credentials.isSuccess) && Boolean(trigger.subject) && !selected;
  const loadingCatalog = credentials.isPending || (credentialConfigured && catalog.isPending);
  const failedCatalog = credentials.isError || (credentialConfigured && catalog.isError);
  const missingCredential = credentials.isSuccess && !credentialConfigured;
  if (trigger.subject && !selected) options.push({ value: trigger.subject, label: trigger.subject, disabled: true });
  return <>
    <ComboboxControl ariaLabel={t("agents.flows.eventBoundRepository")} value={selected?.fullName ?? trigger.subject ?? ""}
      placeholder={t(loadingCatalog ? "gitRepositories.catalogLoading" : "agents.flows.eventBoundRepositoryPlaceholder")}
      searchPlaceholder={t("task.createTaskPage.searchRepositories")} emptyText={t("task.createTaskPage.noMatchingRepository")}
      options={options} disabled={loadingCatalog || failedCatalog || !repositories.length}
      onChange={value => {
        const repository = repositories.find(item => item.fullName === value);
        if (repository && (!atLimit || bound.has(value.toLowerCase()))) onSelectRepository(repository);
      }} />
    {failedCatalog && <DegradedHint active message={t("agents.flows.eventRepositoryLoadFailed")} onRetry={() => void (credentials.isError ? credentials.refetch() : catalog.refetch())} />}
    {(missingCredential || (catalog.isSuccess && !repositories.length)) && <p role="status" className="text-xs text-muted-foreground">{t("agents.flows.eventRepositoryAccessibleEmpty")}</p>}
    {unavailable && <p role="alert" className="text-xs text-destructive">{t("agents.flows.eventRepositoryUnavailable")}</p>}
    {atLimit && <p role="status" className="text-xs text-muted-foreground">{t("agents.flows.workMaterials.limit", { count: 32 })}</p>}
  </>;
}
