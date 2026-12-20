import { useRef, useState } from "react";
import { Check, Cloud, LoaderCircle } from "lucide-react";
import { PersonalEnvironmentConfigDialog } from "../components/personal-environment-config";
import {
  PersonalEnvironmentTierSelector,
  applyPersonalEnvironmentTier,
  personalEnvironmentTierChoices,
  selectedPersonalEnvironmentDiskGiB,
} from "../components/personal-environment-tier-selector";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import { useOnboardingSandbox } from "./use-onboarding-sandbox";

/** 首次引导只负责配置、创建和健康验证；实例管理在完成引导后提供。 */
export function OnboardingSandboxSetup({ userId }: { userId: string }) {
  const { t } = useI18n();
  const setup = useOnboardingSandbox(userId);
  const [editing, setEditing] = useState(false);
  const editTrigger = useRef<HTMLButtonElement>(null);
  const missing = setup.state === "missing";
  const waiting = setup.prepare.isPending || setup.check.isPending || ["starting", "checking"].includes(setup.state);
  const canResume = setup.state === "stopped" || setup.state === "failed" || setup.value?.status === "creating";
  const sizes = setup.catalog.data?.development.sizes ?? [];
  const { hasTierChoice } = personalEnvironmentTierChoices(setup.catalog.data);
  const image = setup.catalog.data?.development.images.find((item) => item.id === setup.config?.imageTemplateId);
  const size = sizes.find((item) => item.id === setup.config?.size);
  const selectedTier: "companion" | "workstation" = size?.tier === "companion" ? "companion" : "workstation";
  const diskGiB = selectedPersonalEnvironmentDiskGiB(size?.id, setup.catalog.data);
  const error = setup.prepare.isError || setup.check.isError || setup.environment.isError;
  const title = setup.state === "loading" ? "onboarding.sandboxLoading" : setup.state === "unknown" ? "onboarding.sandboxUnknown" : missing ? "onboarding.sandboxNotCreated" : setup.state === "ready" ? "onboarding.sandboxReady" : "onboarding.sandboxInitializing";
  const help = missing ? "onboarding.sandboxCreateHelp" : setup.state === "ready" ? "onboarding.sandboxReadyHelp" : setup.state === "recovering" ? "onboarding.sandboxRecovery" : setup.state === "stopped" ? "onboarding.sandboxStopped" : ["loading", "unknown"].includes(setup.state) ? "onboarding.sandboxReadHelp" : ["failed", "service-unavailable"].includes(setup.state) ? "onboarding.sandboxFailedHelp" : "onboarding.sandboxWaitHelp";

  const selectTier = (tier: "companion" | "workstation") => {
    setup.remember({
      config: applyPersonalEnvironmentTier(setup.draft.config, tier, setup.catalog.data),
    });
  };

  return (
    <div className="min-w-0" data-slot="onboarding-sandbox-setup">
      <section className="border-y border-border py-5" aria-label={t("onboarding.sandboxInitialization")}>
        <div className="flex items-start gap-3">
          <Cloud className="mt-0.5 size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="min-w-0">
            <h3 className="text-sm font-semibold">{t(title)}</h3>
            <p className="mt-2 text-sm leading-6 text-muted-foreground">{t(help)}</p>
          </div>
        </div>

        {missing && (
          <div className="mt-5 grid gap-5">
            {hasTierChoice && (
              <div className="border-b border-border pb-5">
                <PersonalEnvironmentTierSelector value={selectedTier} onChange={selectTier} />
              </div>
            )}

            <dl className="grid grid-cols-2 gap-x-6 gap-y-4 text-sm">
              <div><dt className="text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.environmentName")}</dt><dd className="mt-1 font-medium">{setup.draft.config.name}</dd></div>
              <div><dt className="text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.operatingSystem")}</dt><dd className="mt-1 font-medium">{image?.name ?? t("onboarding.sandboxSelectConfig")}</dd></div>
              <div><dt className="text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.resourceSize")}</dt><dd className="mt-1 font-medium">{size ? `${size.cpuLimitMillis / 1000} CPU · ${size.memoryLimitMiB / 1024} GiB` : t("onboarding.sandboxSelectConfig")}</dd></div>
              <div><dt className="text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.storage")}</dt><dd className="mt-1 font-medium">{diskGiB !== undefined ? t("environment.developmentEnvironmentsPage.valueGibPersistentVolume", { value1: diskGiB }) : t("environment.developmentEnvironmentsPage.persistentVolume")}</dd></div>
            </dl>
            {setup.draft.intent && <p className="mt-2 text-xs leading-5 text-muted-foreground">{t("onboarding.sandboxIntentPreserved")}</p>}
            {(setup.catalog.isError || !setup.config && !setup.catalog.isPending && !setup.draft.intent) && <p role="alert" className="mt-2 text-xs text-destructive">{t("onboarding.sandboxInvalidConfig")}</p>}
            <div className="flex items-center gap-3">
              <Button ref={editTrigger} variant="outline" disabled={setup.pending || Boolean(setup.draft.intent)} onClick={() => setEditing(true)}>{t("onboarding.sandboxConfigure")}</Button>
              <Button disabled={setup.pending || setup.catalog.isPending || !setup.config && !setup.draft.intent} onClick={setup.start}>{t(setup.prepare.isPending ? "onboarding.sandboxCreating" : setup.draft.intent ? "onboarding.sandboxRetry" : "onboarding.sandboxCreate")}</Button>
            </div>
          </div>
        )}

        {!missing && setup.value && <p className="mt-4 break-words text-xs text-muted-foreground">{setup.value.name}</p>}
        {(waiting || setup.state === "ready" || setup.value) && <SandboxProgress created={Boolean(setup.value)} runtimeReady={Boolean(setup.value?.ready)} healthy={setup.state === "ready"} busy={waiting && !error} />}
        {canResume && <Button className="mt-4" disabled={setup.pending || setup.environment.isError} onClick={setup.start}>{t("onboarding.sandboxResume")}</Button>}
      </section>
      {error && <p role="alert" className="mt-4 text-sm text-destructive">{t("onboarding.sandboxOperationFailed")}</p>}
      {setup.state !== "ready" && !setup.prepare.isPending && <Button className="mt-4" variant="ghost" disabled={setup.pending} onClick={setup.recheck}>{t("onboarding.sandboxCheck")}</Button>}
      {editing && (
        <PersonalEnvironmentConfigDialog
          value={setup.config ?? setup.draft.config}
          title={t("onboarding.sandboxConfigure")}
          onClose={() => setEditing(false)}
          onApply={(config) => {
            setup.remember({ config });
            setEditing(false);
            requestAnimationFrame(() => editTrigger.current?.focus());
          }}
        />
      )}
    </div>
  );
}

function SandboxProgress({ created, runtimeReady, healthy, busy }: { created: boolean; runtimeReady: boolean; healthy: boolean; busy: boolean }) {
  const { t } = useI18n();
  const steps = [
    { label: "onboarding.sandboxProvision" as const, done: created },
    { label: "onboarding.sandboxStartServices" as const, done: runtimeReady },
    { label: "onboarding.sandboxVerifyHealth" as const, done: healthy },
  ];
  const active = steps.findIndex((step) => !step.done);
  return (
    <ol className="mt-5 grid gap-3 border-t border-border pt-4" aria-label={t("onboarding.sandboxInitialization")} aria-live="polite">
      {steps.map((step, index) => (
        <li key={step.label} className="flex items-center gap-3 text-xs">
          <span className="grid size-6 place-items-center rounded-full bg-muted">
            {step.done ? <Check className="size-3.5" aria-hidden="true" /> : busy && active === index ? <LoaderCircle className="size-3.5 motion-safe:animate-spin" aria-hidden="true" /> : index + 1}
          </span>
          <span>{t(step.label)}</span>
          <span className="ml-auto text-muted-foreground">{t(step.done ? "onboarding.sandboxCompleted" : busy && active === index ? "onboarding.sandboxInProgress" : "onboarding.pending")}</span>
        </li>
      ))}
    </ol>
  );
}
