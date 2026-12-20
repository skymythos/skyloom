import { AgentRuntimeSelect } from "./agent-runtime-select";
import { useConsoleStateGuard, usePersonalEnvironmentKey, useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "./console-state-provider";
import { LocalizedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { useRef, useState } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, Check, ChevronRight, Cloud, Loader2, RotateCcw, ShieldCheck } from "lucide-react";
import { createDevelopmentEnvironment, getSandboxRuntimeOptions, listDevelopmentEnvironments, recheckDevelopmentEnvironmentServices, startDevelopmentEnvironment } from "../lib/http-api";
import { createRequestId } from "../lib/request-id";
import type { AgentEnvironmentState } from "../lib/agent-environment-readiness";
import type { AgentRuntimeDescriptor, DevelopmentEnvironment } from "../lib/types";
import { AgentAvatar } from "./agent-avatar";
import { Button } from "./ui/button";
import { PersonalEnvironmentConfigDialog, defaultPersonalEnvironmentConfig, resolvePersonalEnvironmentConfig, validatePersonalEnvironmentConfig, type PersonalEnvironmentConfigValue } from "./personal-environment-config";
import { selectedPersonalEnvironmentDiskGiB } from "./personal-environment-tier-selector";

type State = AgentEnvironmentState | "model-loading" | "model-error" | "model-unavailable";
type SetupDraft = { config: PersonalEnvironmentConfigValue; intent?: { actionId: string; config: PersonalEnvironmentConfigValue } };
function readConfig(value: unknown): PersonalEnvironmentConfigValue | null {
  if (!value || typeof value !== "object") return null;
  const config = value as Partial<PersonalEnvironmentConfigValue>;
  if (typeof config.name !== "string" || typeof config.imageTemplateId !== "string" || typeof config.size !== "string" || !(config.idleTimeoutMinutes === null || Number.isFinite(config.idleTimeoutMinutes))) return null;
  const tier = config.tier === "companion" || config.tier === "workstation" ? config.tier : undefined;
  return { name: config.name, imageTemplateId: config.imageTemplateId, size: config.size, ...(tier ? { tier } : {}), idleTimeoutMinutes: config.idleTimeoutMinutes! };
}
function readDraft(key: string, t: Translator = (key, values) => translate("zh-CN", key, values)): SetupDraft {
  try {
    const stored = JSON.parse(sessionStorage.getItem(key) ?? "null") as SetupDraft | null;
    const config = readConfig(stored?.config);
    if (config) {
      const intent = stored?.intent;
      const intentConfig = readConfig(intent?.config);
      if (intent && /^onboarding-[0-9a-f-]{36}$/i.test(intent.actionId) && intentConfig) return { config: intentConfig, intent: { actionId: intent.actionId, config: intentConfig } };
      return { config };
    }
  } catch { /* 浏览器禁止存储或历史格式不兼容时使用平台默认值。 */ }
  return { config: { ...defaultPersonalEnvironmentConfig(t) } };
}
function setupError(error: unknown, t: Translator = (key, values) => translate("zh-CN", key, values)): string {
  const status = error && typeof error === "object" && "status" in error ? error.status : undefined;
  if (status === 400 || status === 404 || status === 422) return t("environment.agentEnvironmentOnboarding.theSelectedConfigurationIsUnavailableOrDoes");
  if (status === 403) return t("environment.agentEnvironmentOnboarding.yourAccountCannotPerformThisActionContact");
  if (status === 409) return t("environment.agentEnvironmentOnboarding.initializationIsAlreadyInProgressCheckThe");
  return t("environment.agentEnvironmentOnboarding.setupOrVerificationIsIncompleteYourEnvironment");
}
function presentation(t: Translator = (key, values) => translate("zh-CN", key, values)) { return {
  loading: {title:t("environment.agentEnvironmentOnboarding.checkingTheRuntimeEnvironment"),description:t("environment.agentEnvironmentOnboarding.loadingYourPersonalEnvironmentWithoutCreatingResources")},
  unknown: {title:t("environment.agentEnvironmentOnboarding.environmentStatusIsCurrentlyUnknown"),description:t("environment.agentEnvironmentOnboarding.checkAgainYourExistingEnvironmentAndFiles")},
  missing: {title:t("product.skybot.enableTitle"),description:t("environment.agentEnvironmentOnboarding.setUpADedicatedEnvironmentWhereThe")},
  starting: {title:t("environment.agentEnvironmentOnboarding.settingThingsUpForYou"),description:t("environment.agentEnvironmentOnboarding.chatOpensHereWhenTheEnvironmentIs")},
  stopped: {title:t("environment.agentEnvironmentOnboarding.continueYourWork"),description:t("environment.agentEnvironmentOnboarding.yourEnvironmentIsPausedStartingItPreserves")},
  failed: {title:t("environment.agentEnvironmentOnboarding.theEnvironmentCannotRunRightNow"),description:t("environment.agentEnvironmentOnboarding.yourExistingEnvironmentIsPreservedRetryStartup")},
  recovering: {title:t("environment.agentEnvironmentOnboarding.yourPersonalEnvironmentNeedsRecovery"),description:t("environment.agentEnvironmentOnboarding.checkStorageAndRecoveryStatusInAgent")},
  "service-unavailable": {title:t("environment.agentEnvironmentOnboarding.theSessionServiceIsTemporarilyUnavailable"),description:t("environment.agentEnvironmentOnboarding.theEnvironmentWasCreatedButTheSession")},
  checking: {title:t("environment.agentEnvironmentOnboarding.checkingTheSessionService"),description:t("environment.agentEnvironmentOnboarding.waitingForTheActualHealthCheckResult")},
  ready: {title:t("environment.agentEnvironmentOnboarding.theRuntimeEnvironmentIsReady"),description:t("environment.agentEnvironmentOnboarding.startYourFirstConversation")},
  "model-loading": {title:t("environment.agentEnvironmentOnboarding.checkingExecutionConfiguration"),description:t("environment.agentEnvironmentOnboarding.loadingRuntimeAndAvailableModelConfiguration")},
  "model-error": {title:t("environment.agentEnvironmentOnboarding.unableToLoadExecutionConfiguration"),description:t("environment.agentEnvironmentOnboarding.retryLoadingRuntimesAndModelsYourExisting")},
  "model-unavailable": {title:t("environment.agentEnvironmentOnboarding.anAvailableModelMustBeConfigured"),description:t("environment.agentEnvironmentOnboarding.switchRuntimesAndCheckAgainOrAsk")},
}; }

/** 首页初始化仅由点击触发。保存已提交的配置与 actionId，响应丢失后重试同一意图；列表始终由后端确定。 */
export function AgentEnvironmentOnboarding({ userId, workspaceId, environment, state, runtimeId, runtimes, onRuntimeChange, onRetryModels }: {
  userId: string; workspaceId: string; environment?: DevelopmentEnvironment; state: State;
  runtimeId?: string; runtimes?: AgentRuntimeDescriptor[];
  onRuntimeChange?: (id: string) => void; onRetryModels: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const environmentKey = usePersonalEnvironmentKey();
  const assertAccess = useConsoleStateGuard();
  const client = useQueryClient();
  const storageKey = `fusion:agent-setup:${userId}`;
  const [draft, setDraft] = useState(() => readDraft(storageKey, t));
  const [configOpen, setConfigOpen] = useState(false);
  const submission = useRef(false);
  const catalog = useQuery({ queryKey: ["sandbox-runtime-options"], queryFn: () => getSandboxRuntimeOptions(), enabled: state === "missing", retry: false, staleTime: 30_000 });
  const resolved = catalog.data ? resolvePersonalEnvironmentConfig(draft.config, catalog.data) : null;
  const config = !catalog.isError && resolved && !validatePersonalEnvironmentConfig(resolved, catalog.data, t) ? resolved : null;
  const image = catalog.data?.development.images.find(item => item.id === config?.imageTemplateId);
  const size = catalog.data?.development.sizes.find(item => item.id === config?.size);
  const diskGiB = selectedPersonalEnvironmentDiskGiB(config?.size, catalog.data, config?.tier);
  function remember(value: SetupDraft) {
    setDraft(value);
    try { sessionStorage.setItem(storageKey, JSON.stringify(value)); } catch { /* 内存仍保留本次请求意图；存储不可用不阻断主动创建。 */ }
  }
  async function refreshEnvironment() {
    const values = await listDevelopmentEnvironments();
    assertAccess();
    client.setQueryData(environmentKey, values);
    return values[0];
  }
  const prepare = useMutation({
    mutationFn: async () => {
      // 创建前重新确认，兼容另一标签页刚创建的环境，且不把读取失败当成没有环境。
      const current = await refreshEnvironment();
      if (current) {
        if (current.deletedAt || ["deleted", "recovery_failed", "legacy_unrecoverable"].includes(current.status)) throw new LocalizedError("environment.agentEnvironmentOnboarding.recoverThisEnvironmentInAgentSandboxA");
        if (current.desiredState === "stopped" || current.status === "stopped" || ["failed", "succeeded"].includes(current.status)) return startDevelopmentEnvironment(current.id);
        return current;
      }
      if ((!config && !draft.intent) || !userId) throw new LocalizedError("environment.agentEnvironmentOnboarding.checkAndApplyAValidRuntimeConfiguration");
      const intent = draft.intent ?? { actionId: `onboarding-${createRequestId()}`, config: { ...config! } };
      remember({config:intent.config,intent});
      try {
        return await createDevelopmentEnvironment({ ...intent.config, actionId:intent.actionId });
      } catch (error) {
        // POST 可能成功但响应丢失；先回读用户唯一环境，绝不以网络异常推断创建失败。
        const recovered = await refreshEnvironment();
        if (recovered) return recovered;
        // 明确的配置/权限拒绝且确认没有环境，允许修正参数。网络或服务端异常保留同一意图。
        const status = error && typeof error === "object" && "status" in error ? error.status : undefined;
        if (status === 400 || status === 403 || status === 404 || status === 422) remember({config:intent.config});
        throw error;
      }
    },
    onSuccess: async value => {
      assertAccess();
      client.setQueryData(environmentKey, [value]);
      remember({config:draft.intent?.config ?? config ?? draft.config});
      await Promise.all([client.invalidateQueries({queryKey:["personal-development-environment"]}), onRetryModels()]);
    },
  });
  const check = useMutation({mutationFn: async () => {
    if (environment?.ready && !environment.deletedAt) {
      const value = await recheckDevelopmentEnvironmentServices(environment.id);
      assertAccess();
      client.setQueryData(environmentKey, [value]);
    } else await refreshEnvironment();
    await Promise.all([onRetryModels(), catalog.refetch()]);
  }});
  const pending = prepare.isPending || check.isPending;
  const copy = prepare.isPending ? presentation(t).starting : presentation(t)[state];
  const fixedModelDescriptions: Partial<Record<State, string>> = {
    "model-loading": t("environment.agentEnvironmentOnboarding.loadingFixedModelConfiguration"),
    "model-error": t("environment.agentEnvironmentOnboarding.retryFixedModelConfiguration"),
    "model-unavailable": t("environment.agentEnvironmentOnboarding.configureFixedModel"),
  };
  const description = !onRuntimeChange && !prepare.isPending ? fixedModelDescriptions[state] ?? copy.description : copy.description;
  const preparing = prepare.isPending || state === "starting" || state === "checking" || state === "model-loading";
  const failed = prepare.isError || check.isError;
  const primaryRef = useRef<HTMLButtonElement>(null);
  function start() {
    if (submission.current || pending) return;
    submission.current = true;
    void prepare.mutateAsync().catch(() => {}).finally(() => {submission.current=false;});
  }
  const step = !environment ? 0 : !environment.ready ? 1 : 2;
  return <section className="flex min-h-0 flex-1 justify-center overflow-y-auto items-center px-12 py-14" aria-labelledby="agent-setup-title" data-slot="agent-environment-onboarding">
    <div className="w-full max-w-xl">
      <div className="mb-7 flex items-center gap-3"><AgentAvatar size={44} state={preparing ? "working" : "idle"} label={t("product.skybot")}/><span className="text-3xs font-medium tracking-[0.15em] text-muted-foreground">{t("product.skybot")}</span></div>
      <h1 id="agent-setup-title" className="font-semibold tracking-tight text-3xl">{copy.title}</h1>
      <p className="mt-3 max-w-md text-sm leading-7 text-muted-foreground">{description}</p>
      {state === "missing" && !prepare.isPending && <>
        <div className="mt-8 divide-y divide-border border-y border-border">
          <div className="flex items-start gap-4 py-5"><Cloud size={19} className="mt-0.5 shrink-0 text-muted-foreground"/><div className="min-w-0 flex-1"><p className="break-words text-sm font-medium">{draft.config.name || t("environment.agentEnvironmentOnboarding.personalAgentSandbox")}</p>{config && image && size ? <><p className="mt-2 text-xs leading-6 text-muted-foreground">{image.name} · {size.cpuLimitMillis / 1000} {t("environment.agentEnvironmentOnboarding.cores")}{" "}{size.memoryLimitMiB / 1024} GiB{diskGiB !== undefined ? <> · {diskGiB} {t("environment.agentEnvironmentOnboarding.gibStorage")}</> : null}</p><p className="text-xs leading-6 text-muted-foreground">{config.idleTimeoutMinutes === null ? t("environment.agentEnvironmentOnboarding.automaticPauseDisabled") : t("environment.agentEnvironmentOnboarding.pauseAfterValueIdleMinutes", { value1: config.idleTimeoutMinutes })}</p></> : <p className="mt-2 text-xs leading-6 text-muted-foreground">{catalog.isPending ? t("environment.agentEnvironmentOnboarding.loadingPlatformDefaults") : catalog.isError ? t("environment.agentEnvironmentOnboarding.unableToLoadRuntimeConfigurationCheckAgain") : t("environment.agentEnvironmentOnboarding.theSelectedConfigurationOrPlatformDefaultsAre")}</p>}<Button variant="link" className="mt-3 text-xs" disabled={pending || Boolean(draft.intent)} onClick={() => setConfigOpen(true)}>{t("environment.agentEnvironmentOnboarding.editConfiguration")}<ChevronRight size={12}/></Button>{draft.intent && <p className="mt-2 text-xs leading-5 text-muted-foreground">{t("environment.agentEnvironmentOnboarding.yourPreviousConfigurationIsPreservedRetryingContinues")}</p>}</div></div>
          <div className="flex items-start gap-4 py-4"><ShieldCheck size={19} className="shrink-0 text-muted-foreground"/><div><p className="text-sm font-medium">{t("environment.agentEnvironmentOnboarding.readyToUse")}</p><p className="mt-1 text-xs leading-5 text-muted-foreground">{t("environment.agentEnvironmentOnboarding.setUpRuntimeToolsAndModelsYou")}</p></div></div>
        </div>
        <div className="mt-7 flex flex-wrap items-center gap-3"><Button ref={primaryRef} disabled={(!config && !draft.intent) || !userId || pending} onClick={start}>{draft.intent ? t("environment.agentEnvironmentOnboarding.retrySetup") : t("product.skybot.enable")}<ArrowRight size={14}/></Button></div>
        <p className="mt-4 text-2xs leading-5 text-muted-foreground">{t("environment.agentEnvironmentOnboarding.setupIsOnlyNeededOnceYourExisting")}</p>
      </>}
      {preparing && <ol className="mt-8 border-y border-border py-2" aria-label={t("environment.agentEnvironmentOnboarding.environmentSetupProgress")} aria-live="polite">{[t("environment.agentEnvironmentOnboarding.createPersonalEnvironment"), t("environment.agentEnvironmentOnboarding.startRuntimeServices"), t("environment.agentEnvironmentOnboarding.checkExecutionConfiguration")].map((label,index) => <li className="flex items-center gap-4 py-4" key={label}><span className="grid size-6 shrink-0 place-items-center rounded-full bg-muted text-xs">{index < step ? <Check size={13}/> : index === step ? <Loader2 size={13} className="motion-safe:animate-spin"/> : index+1}</span><span className="text-sm">{label}</span><span className="ml-auto text-xs text-muted-foreground">{index < step ? t("environment.agentEnvironmentOnboarding.completed") : index === step ? t("environment.agentEnvironmentOnboarding.inProgress") : t("environment.agentEnvironmentOnboarding.waiting")}</span></li>)}</ol>}
      {environment && <p className="mt-5 break-words text-xs leading-6 text-muted-foreground">{environment.name} · {(environment.cpuLimitMillis ?? environment.cpuMillis) / 1000} {t("environment.agentEnvironmentOnboarding.cores")}{" "}{(environment.memoryLimitMiB ?? environment.memoryMiB) / 1024} GiB · {environment.storageGiB} {t("environment.agentEnvironmentOnboarding.gibStorage")}</p>}
      {onRuntimeChange && ["model-unavailable", "model-error"].includes(state) && <div className="mt-4"><AgentRuntimeSelect variant="compact" runtimes={runtimes} runtimeId={runtimeId} frozen={false} loading={false} failed={false} disabled={pending} onChange={onRuntimeChange} onRetry={() => void onRetryModels()}/></div>}
      {failed && <p role="alert" className="mt-5 text-sm leading-6 text-destructive">{setupError(prepare.error ?? check.error, t)}</p>}
      {state !== "missing" && <div className="mt-6 flex flex-wrap gap-3">{["stopped", "failed"].includes(state) ? <Button ref={primaryRef} disabled={pending} onClick={start}>{pending ? t("environment.agentEnvironmentOnboarding.settingUp") : state === "stopped" ? t("environment.agentEnvironmentOnboarding.startAndContinue") : t("environment.agentEnvironmentOnboarding.retryStartup")}<ArrowRight size={14}/></Button> : !["recovering", "loading"].includes(state) && <Button variant="outline" disabled={pending} onClick={() => check.mutate()}><RotateCcw size={13}/>{pending ? t("environment.agentEnvironmentOnboarding.checking") : t("environment.agentEnvironmentOnboarding.checkAgain")}</Button>}<Button variant="ghost" asChild><Link to={`/w/${workspaceId}/development-environments`}>{t("environment.agentEnvironmentOnboarding.openAgentSandbox")}<ChevronRight size={13}/></Link></Button></div>}
      {state === "missing" && (catalog.isError || !config && !catalog.isPending) && <Button className="mt-3" variant="ghost" disabled={check.isPending} onClick={() => check.mutate()}>{t("environment.agentEnvironmentOnboarding.recheckConfiguration")}</Button>}
    </div>
    {configOpen && <PersonalEnvironmentConfigDialog title={t("environment.agentEnvironmentOnboarding.configureAgentSandbox")} description={t("environment.agentEnvironmentOnboarding.chooseYourRuntimeEnvironmentApplyTheConfiguration")} value={config ?? draft.config} onClose={() => setConfigOpen(false)} onApply={value => {remember({config:value});setConfigOpen(false);requestAnimationFrame(() => primaryRef.current?.focus());}}/>}
  </section>;
}
