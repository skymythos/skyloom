import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, Play, RefreshCw, Square } from "lucide-react";
import { useI18n } from "./use-i18n";
import { adaptivePollInterval } from "../lib/query-feedback";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { SelectControl } from "./ui/select";
import { getDevelopmentEnvironmentResourceUpgradePlan, HTTPClientError, upgradeDevelopmentEnvironmentResources } from "../lib/http-api";
import type { DevelopmentEnvironment, DevelopmentEnvironmentResourceUpgradePlan } from "../lib/types";

interface Props {
  environment: DevelopmentEnvironment;
  lifecyclePending: boolean;
  onClose: () => void;
  onStop: () => Promise<unknown>;
  onStart: () => Promise<unknown>;
  onLifecycleRefresh: () => Promise<unknown>;
}

function resourceLabel(cpu: number, memory: number) {
  return `${cpu % 1000 === 0 ? `${cpu / 1000} vCPU` : `${cpu}m CPU`} / ${memory % 1024 === 0 ? `${memory / 1024} GiB` : `${memory} MiB`}`;
}

function useResourceUpgrade({ environment, lifecyclePending, onClose, onStop, onStart, onLifecycleRefresh }: Props) {
  const client = useQueryClient();
  const planKey = ["development-environment-resource-upgrade-plan", environment.id];
  const plan = useQuery({
    queryKey: planKey,
    queryFn: getDevelopmentEnvironmentResourceUpgradePlan,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 3_000, maxMs: 30_000, when: (query) => {
      const data = query.state.data;
      const inProgress = Boolean(data?.environmentId === environment.id && data.upgradeInProgress);
      const transitioning = environment.status === "stopping" || environment.status === "starting" || environment.desiredState !== environment.status;
      return inProgress || transitioning;
    } }),
  });
  const current = plan.data?.environmentId === environment.id ? plan.data : undefined;
  const [choice, setChoice] = useState("");
  const [reviewedRevision, setReviewedRevision] = useState<number>();
  const [reviewRequired, setReviewRequired] = useState(false);
  const refresh = async () => { await Promise.all([onLifecycleRefresh(), client.invalidateQueries({ queryKey: planKey })]); };
  const stop = useMutation({ mutationFn: onStop, onSettled: refresh });
  const start = useMutation({ mutationFn: onStart, onSuccess: onClose, onSettled: refresh });
  const upgrade = useMutation({
    mutationFn: ({ id, size, revision }: { id: string; size: string; revision: number }) => upgradeDevelopmentEnvironmentResources(id, size, revision),
    onError: () => setReviewRequired(true),
    onSettled: refresh,
  });
  const stopped = environment.status === "stopped" && environment.desiredState === "stopped";
  const pending = lifecyclePending || stop.isPending || start.isPending || upgrade.isPending;
  const selected = current?.upgradeInProgress ? current.targetSize : choice;
  const candidate = current?.sizes.find((size) => size.id === selected);
  const canSubmit = Boolean(current && candidate && (stopped || current.upgradeInProgress && environment.desiredState === "stopped") && !pending && !plan.isFetching && !plan.isError && !reviewRequired);
  const changed = upgrade.error instanceof HTTPClientError && upgrade.error.status === 409 && upgrade.error.code === "development_environment.resource_upgrade_plan_changed";
  const canReconcile = Boolean(upgrade.isError && !changed && current && !current.upgradeInProgress && !pending && !plan.isFetching && !plan.isError && upgrade.variables?.id === environment.id && environment.desiredState === "stopped");

  useEffect(() => {
    if (!current || reviewedRevision === undefined || current.catalogRevision === reviewedRevision) return;
    setChoice("");
    setReviewRequired(true);
  }, [current, reviewedRevision]);

  const retryPlan = async () => {
    await refresh();
    upgrade.reset(); stop.reset(); start.reset();
    setReviewRequired(false);
    setReviewedRevision(undefined);
  };
  const confirm = (snapshot: DevelopmentEnvironmentResourceUpgradePlan, size: string) => {
    setReviewedRevision(snapshot.catalogRevision);
    upgrade.mutate({ id: environment.id, size, revision: snapshot.catalogRevision });
  };
  const choose = (value: string) => { setChoice(value); setReviewedRevision(current?.catalogRevision); setReviewRequired(false); upgrade.reset(); };
  return { plan, current, stopped, pending, selected, candidate, canSubmit, changed, canReconcile, stop, start, upgrade, retryPlan, confirm, choose };
}

export function DevelopmentEnvironmentResourceUpgradeDialog(props: Props) {
  const { environment, onClose } = props;
  const { t } = useI18n();
  const { plan, current, stopped, pending, selected, candidate, canSubmit, changed, canReconcile, stop, start, upgrade, retryPlan, confirm, choose } = useResourceUpgrade(props);
  return <Dialog open title={t("resourceUpgrade.title")} eyebrow={t("workflow.interface.personalDevelopmentEnvironment")} busy={pending} closeDisabled={pending} onClose={onClose} footer={<>
    <Button variant="ghost" disabled={pending} onClick={onClose}>{t("resourceUpgrade.close")}</Button>
    {upgrade.isSuccess && stopped && !current?.upgradeInProgress
      ? <Button disabled={pending} onClick={() => start.mutate()}><Play size={14} />{t("resourceUpgrade.start")}</Button>
      : current?.upgradeInProgress
        ? <Button disabled={!canSubmit} onClick={() => current && selected && confirm(current, selected)}><ArrowUpRight size={14} />{t("resourceUpgrade.resume")}</Button>
        : canReconcile
          ? <Button onClick={() => upgrade.variables && upgrade.mutate(upgrade.variables)}><RefreshCw size={14} />{t("resourceUpgrade.reconcile")}</Button>
        : current && candidate && !stopped && current.requiresStop && environment.desiredState !== "stopped"
          ? <Button disabled={pending || plan.isFetching} onClick={() => stop.mutate()}><Square size={14} />{t("resourceUpgrade.stopContinue")}</Button>
          : current && candidate && stopped && !upgrade.isSuccess
            ? <Button disabled={!canSubmit} onClick={() => confirm(current, candidate.id)}><ArrowUpRight size={14} />{t("resourceUpgrade.confirm")}</Button>
            : null}
  </>}>
    <section className="grid gap-4" aria-live="polite">
      {plan.isPending ? <p className="text-sm text-muted-foreground">{t("resourceUpgrade.loading")}</p>
        : plan.isError ? <p role="alert" className="text-sm text-destructive">{t("resourceUpgrade.loadFailed")}</p>
          : current ? <>
            <dl className="grid grid-cols-2 gap-4 text-sm"><div><dt className="text-xs text-muted-foreground">{t("resourceUpgrade.current")}</dt><dd className="m-0 mt-1">{resourceLabel(current.currentCpuLimitMillis ?? current.currentCpuMillis, current.currentMemoryLimitMiB ?? current.currentMemoryMiB)}</dd></div><div><dt className="text-xs text-muted-foreground">{t("resourceUpgrade.target")}</dt><dd className="m-0 mt-1">{candidate ? resourceLabel(candidate.cpuLimitMillis, candidate.memoryLimitMiB) : "—"}</dd></div></dl>
            {current.sizes.length === 0 ? <p role="status" className="text-sm text-muted-foreground">{t("resourceUpgrade.none")}</p>
              : <label className="grid gap-2 text-sm"><span className="font-medium">{t("resourceUpgrade.choose")}</span><SelectControl ariaLabel={t("resourceUpgrade.choose")} value={selected ?? ""} placeholder={t("resourceUpgrade.choose")} disabled={pending || current.upgradeInProgress} options={current.sizes.map((size) => ({ value: size.id, label: `${size.name} · ${resourceLabel(size.cpuLimitMillis, size.memoryLimitMiB)}` }))} onChange={choose} /></label>}
            <p className="m-0 text-xs text-muted-foreground">{!current.upgradeInProgress && environment.desiredState !== "stopped" && candidate ? t("resourceUpgrade.stoppingWarning") : t("resourceUpgrade.dataRetained")}</p>
            {environment.tier === "companion" && candidate && candidate.tier !== "companion" && (
              <div role="note" className="border-l-2 border-warning bg-warning-soft px-3 py-2 text-sm leading-6">
                <strong className="block font-semibold">{t("skybot.localConnector.upgradeBannerTitle")}</strong>
                <p className="mt-1 mb-0 text-muted-foreground">{t("skybot.localConnector.upgradeBannerDesc")}</p>
              </div>
            )}
            {current.upgradeInProgress ? <p role="status" className="text-sm text-muted-foreground">{t("resourceUpgrade.incomplete")}</p> : environment.status === "stopping" && <p role="status" className="text-sm text-muted-foreground">{t("resourceUpgrade.waitStop")}</p>}
            {upgrade.isSuccess && stopped && !current.upgradeInProgress && <p role="status" className="text-sm text-success">{t("resourceUpgrade.complete")}</p>}
          </> : <p role="alert" className="text-sm text-destructive">{t("resourceUpgrade.loadFailed")}</p>}
      {changed && <p role="alert" className="text-sm text-warning">{t("resourceUpgrade.changed")}</p>}
      {upgrade.isError && !changed && <p role="alert" className="text-sm text-destructive">{t("resourceUpgrade.uncertain")}</p>}
      {stop.isError && <p role="alert" className="text-sm text-destructive">{t("resourceUpgrade.stopFailed")}</p>}
      {start.isError && <p role="alert" className="text-sm text-destructive">{t("resourceUpgrade.startFailed")}</p>}
      <Button className="justify-self-start" variant="outline" size="sm" disabled={pending || plan.isFetching} onClick={() => void retryPlan()}><RefreshCw size={14} />{t("resourceUpgrade.retryPlan")}</Button>
    </section>
  </Dialog>;
}
