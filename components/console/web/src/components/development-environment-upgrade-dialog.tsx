import { useI18n } from "./use-i18n";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDownToLine, CheckCircle2, LoaderCircle, RefreshCw } from "lucide-react";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { HTTPClientError, getDevelopmentEnvironmentUpgradePlan, upgradeDevelopmentEnvironment } from "../lib/http-api";
import type { DevelopmentEnvironment, DevelopmentEnvironmentUpgradePlan } from "../lib/types";

export function DevelopmentEnvironmentUpgradeDialog({ environment, open, lifecyclePending, onClose, onLifecycleRefresh }: {
  environment: DevelopmentEnvironment;
  open: boolean;
  lifecyclePending: boolean;
  onClose: () => void;
  onLifecycleRefresh: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const planKey = ["development-environment-upgrade-plan", environment.id];
  const plan = useQuery({ queryKey: planKey, queryFn: getDevelopmentEnvironmentUpgradePlan, enabled: open, retry: false, staleTime: 0, refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000 }) });
  const refresh = async () => {
    await Promise.all([onLifecycleRefresh(), queryClient.invalidateQueries({ queryKey: planKey })]);
  };
  const upgrade = useMutation({
    mutationFn: (current: DevelopmentEnvironmentUpgradePlan) => upgradeDevelopmentEnvironment(environment.id, current.targetImage, current.targetRevision),
    onSettled: refresh,
  });
  const pending = lifecyclePending || upgrade.isPending;
  const current = plan.data?.environmentId === environment.id ? plan.data : undefined;
  const updateAvailable = Boolean(current?.upgradeAvailable && current.currentImage !== current.targetImage);
  const stopped = environment.status === "stopped" && environment.desiredState === "stopped";
  const planChanged = upgrade.error instanceof HTTPClientError && upgrade.error.code === "development_environment.upgrade_plan_changed";
  const actionDisabled = pending || plan.isFetching || plan.isError || !current;
  const canResume = Boolean(current?.upgradeInProgress);
  const completedReady = upgrade.data?.ready || environment.ready;
  const refreshPlan = async () => {
    upgrade.reset();
    await refresh();
  };

  return <Dialog open={open} title={t("environment.developmentEnvironmentUpgradeDialog.upgradeDevelopmentMachineImage")} eyebrow={t("workflow.interface.personalDevelopmentEnvironment")} busy={pending} closeDisabled={pending} onClose={onClose} footer={<>
    <Button variant="ghost" disabled={pending} onClick={onClose}>{t("environment.developmentEnvironmentUpgradeDialog.close")}</Button>
    {upgrade.isSuccess && !current?.upgradeInProgress ? null
      : canResume ? <Button disabled={actionDisabled} onClick={() => current && upgrade.mutate(current)}>{upgrade.isPending ? <LoaderCircle aria-hidden="true" className="animate-spin motion-reduce:animate-none" size={15} /> : <ArrowDownToLine aria-hidden="true" size={15} />}{t(upgrade.isPending ? "environment.developmentEnvironmentUpgradeDialog.upgrading" : "environment.developmentEnvironmentUpgradeDialog.resumeUpgrade")}</Button>
        : updateAvailable ? <Button disabled={actionDisabled} onClick={() => current && upgrade.mutate(current)}>{upgrade.isPending ? <LoaderCircle aria-hidden="true" className="animate-spin motion-reduce:animate-none" size={15} /> : <ArrowDownToLine aria-hidden="true" size={15} />}{t(upgrade.isPending ? "environment.developmentEnvironmentUpgradeDialog.upgrading" : "environment.developmentEnvironmentUpgradeDialog.confirmUpgrade")}</Button>
          : null}
  </>}>
    <section className="grid min-w-0 gap-4" aria-live="polite">
      {plan.isPending ? <LoadingState /> : plan.isError ? <PlanError onRetry={() => void refreshPlan()} /> : !current ? <p role="alert" className="text-sm text-destructive">{t("environment.developmentEnvironmentUpgradeDialog.theDevelopmentMachineChangedCloseThisDialog")}</p> : <>
        <ImageComparison plan={current} />
        {upgrade.isPending ? <Status running title={t("environment.developmentEnvironmentUpgradeDialog.upgradingInProgressTitle")} detail={t("environment.developmentEnvironmentUpgradeDialog.upgradingInProgressDetail")} />
          : upgrade.isSuccess && !current.upgradeInProgress ? <Status title={t("environment.developmentEnvironmentUpgradeDialog.imageUpgradeComplete")} detail={t(completedReady ? "environment.developmentEnvironmentUpgradeDialog.imageUpgradeRestartedDetail" : "environment.developmentEnvironmentUpgradeDialog.imageUpgradeStartingDetail")} />
            : current.upgradeInProgress ? <Status title={t("environment.developmentEnvironmentUpgradeDialog.upgradeIncomplete")} detail={t("environment.developmentEnvironmentUpgradeDialog.anUnfinishedUpgradeExistsSelectResumeUpgrade")} />
              : !updateAvailable ? <Status title={t("environment.developmentEnvironmentUpgradeDialog.noImageUpdateAvailable")} detail={t("environment.developmentEnvironmentUpgradeDialog.theCurrentImageMatchesThePlatformImage")} />
                : stopped && !current.requiresStop ? <Status title={t("environment.developmentEnvironmentUpgradeDialog.stoppedAndReadyToUpgrade")} detail={t("environment.developmentEnvironmentUpgradeDialog.theUpgradeReplacesOnlyTheRuntimeImage")} />
                  : <Status title={t("environment.developmentEnvironmentUpgradeDialog.stopTheDevelopmentMachineFirst")} detail={t("environment.developmentEnvironmentUpgradeDialog.stoppingInterruptsRunningTasksAgentSessionsAnd")} />}
        {planChanged ? <p role="alert" className="m-0 rounded-lg border border-warning bg-warning-soft p-3 text-sm leading-relaxed text-warning">{t("environment.developmentEnvironmentUpgradeDialog.theTargetImageChangedReviewTheRefreshed")}</p> : null}
        <Button className="justify-self-start" variant="outline" size="sm" disabled={pending || plan.isFetching} onClick={() => void refreshPlan()}><RefreshCw aria-hidden="true" size={14} />{t("environment.agentEnvironmentOnboarding.checkAgain")}</Button>
      </>}
      {upgrade.error && !planChanged ? <OperationError>{t("environment.developmentEnvironmentUpgradeDialog.upgradeIncompleteCheckStatusAndRetryThe")}</OperationError> : null}
    </section>
  </Dialog>;
}

function OperationError({ children }: { children: React.ReactNode }) {
  return <p role="alert" className="m-0 rounded-lg border border-destructive bg-destructive-soft p-3 text-sm leading-relaxed text-destructive">{children}</p>;
}

function ImageComparison({ plan }: { plan: DevelopmentEnvironmentUpgradePlan }) {
  const { t } = useI18n();
  return <dl className="grid gap-3 rounded-xl border border-border bg-surface-subtle p-3 text-sm grid-cols-2"><ImageFact label={t("environment.developmentEnvironmentUpgradeDialog.currentImage")} value={plan.currentImage} revision={plan.currentRevision} /><ImageFact label={t("environment.developmentEnvironmentUpgradeDialog.targetImage")} value={plan.targetImage} revision={plan.targetRevision} /></dl>;
}

function ImageFact({ label, value, revision }: { label: string; value: string; revision: string }) {
  const { t } = useI18n();
  const separator = value.lastIndexOf("@");
  const name = separator > 0 ? value.slice(0, separator) : value;
  const digest = separator > 0 ? value.slice(separator + 1) : "";
  return <div className="min-w-0"><dt className="text-xs font-medium text-muted-foreground">{label}</dt><dd className="mt-1 min-w-0 font-mono text-xs leading-relaxed text-foreground"><span className="block break-all">{name}</span>{digest ? <span className="mt-1 block break-all text-muted-foreground">{digest}</span> : null}<span className="mt-1 block break-all text-muted-foreground">{t("environment.developmentEnvironmentUpgradeDialog.revision")}{" "}{revision}</span></dd></div>;
}

function Status({ title, detail, running = false }: { title: string; detail: string; running?: boolean }) {
  return <div className="flex gap-3 rounded-xl border border-border p-3">{running ? <LoaderCircle aria-hidden="true" className="mt-0.5 shrink-0 animate-spin text-muted-foreground motion-reduce:animate-none" size={18} /> : <CheckCircle2 aria-hidden="true" className="mt-0.5 shrink-0 text-success" size={18} />}<div><h3 className="m-0 text-sm font-semibold">{title}</h3><p className="mt-1 mb-0 text-sm leading-relaxed text-muted-foreground">{detail}</p></div></div>;
}

function LoadingState() {
  const { t } = useI18n();
  return <div className="flex min-h-32 items-center justify-center gap-2 text-sm text-muted-foreground"><LoaderCircle aria-hidden="true" className="animate-spin motion-reduce:animate-none" size={18} />{t("environment.developmentEnvironmentUpgradeDialog.checkingForImageUpdates")}</div>;
}

function PlanError({ onRetry }: { onRetry: () => void }) {
  const { t } = useI18n();
  return <div className="grid gap-3"><div role="alert" className="rounded-xl border border-destructive bg-destructive-soft p-3 text-sm leading-relaxed text-destructive">{t("environment.developmentEnvironmentUpgradeDialog.unableToCheckForImageUpdatesRetry")}</div><Button className="justify-self-start" variant="outline" onClick={onRetry}><RefreshCw aria-hidden="true" size={15} />{t("environment.developmentEnvironmentUpgradeDialog.retryCheck")}</Button></div>;
}
