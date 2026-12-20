import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "../components/console-state-provider";
import { lazy, Suspense, useState } from "react";
import { Check, ChevronLeft, ChevronRight, LoaderCircle } from "lucide-react";
import { Link, Navigate, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { BrandLogo } from "../components/brand-logo";
import { PageColumn, PageFrame, PageHeader } from "../components/product/page";
import { GuideSuppressionProvider } from "../components/user-guide/user-guide-provider";
import { Button } from "../components/ui/button";
import { Alert, AlertDescription, AlertTitle } from "../components/ui/alert";
import { DisclosureRoot, DisclosureTrigger, DisclosureContent } from "../components/ui/disclosure";
import { useI18n } from "../components/use-i18n";
import { logoutCurrentSession } from "../lib/auth";
import { listDevelopmentEnvironments } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { getOnboardingState, onboardingKey, saveOnboardingState } from "../lib/onboarding-api";
import { loadSetupReadiness, operatesPlatform, sandboxInitialized, setupSteps, type SetupStep } from "../lib/onboarding-readiness";
import { adaptivePollInterval, classifyError } from "../lib/query-feedback";
import { buildLoginRedirectHref } from "../lib/session-expiration";
import { PlatformWebhookService } from "./platform-webhook-service";
import { OnboardingPersonalConnectors } from "./onboarding-personal-connectors";
import { OnboardingSandboxSetup } from "./onboarding-sandbox-setup";
import { PersonalOnboardingPage } from "./personal-onboarding-page";
import { useOnboardingScope } from "./use-onboarding-scope";
import type { OnboardingSaveAction } from "./onboarding-save-action";
import type { AuthIdentity } from "../lib/types";

const LLMPanel = lazy(() => import("./llm-gateway-settings-page").then(module => ({ default: module.LLMGatewaySettingsPage })));
const EmbeddingPanel = lazy(() => import("./embedding-gateway-settings-page").then(module => ({ default: module.EmbeddingGatewaySettingsPage })));
const ConnectorPanel = lazy(() => import("./onboarding-connectors").then(module => ({ default: module.OnboardingConnectors })));
const PlatformSandboxPanel = lazy(() => import("./sandbox-runtime-settings-page").then(module => ({ default: module.SandboxRuntimeSettingsPage })));

export function setupDestination(workspaceId: string, next: string | null): string {
  const base = `/w/${encodeURIComponent(workspaceId)}/`;
  if (!next?.startsWith(base) || /\\|%2e|%2f|%5c/i.test(next)) return `${base}chat`;
  const target = new URL(next, "https://fusion.invalid");
  return target.pathname.startsWith(base) && !target.pathname.startsWith(`${base}onboarding`) ? `${target.pathname}${target.search}${target.hash}` : `${base}chat`;
}

export function OnboardingPage() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const location = useLocation();
  const [search] = useSearchParams();
  const identity = useCurrentIdentity();
  if (identity.isPending) return <div role="status" className="grid min-h-dvh place-items-center text-sm text-muted-foreground">{t("common.loading")}</div>;
  if (identity.isError && (classifyError(identity.error) === "unauthorized" || !identity.data)) return <Navigate replace to={buildLoginRedirectHref(location)} />;
  if (!identity.data.workspaceMemberships?.some(item => item.workspaceId === workspaceId)) return <Navigate replace to="/" />;
  if (!operatesPlatform(identity.data)) return <GuideSuppressionProvider><PersonalOnboardingPage key={`${identity.data.userId}:${workspaceId}`} identity={identity.data} workspaceId={workspaceId} destination={setupDestination(workspaceId, search.get("next"))} /></GuideSuppressionProvider>;
  return <GuideSuppressionProvider><SetupWorkspace key={`${identity.data.userId}:${workspaceId}`} identity={identity.data} workspaceId={workspaceId} destination={setupDestination(workspaceId, search.get("next"))} /></GuideSuppressionProvider>;
}

function useSetupFlow(identity: AuthIdentity, workspaceId: string, destination: string) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const bind = useOnboardingScope(`${identity.userId}:${workspaceId}`);
  const platform = operatesPlatform(identity);
  const state = useQuery({ queryKey: onboardingKey(identity.userId), queryFn: getOnboardingState, retry: false });
  const needsSetup = state.isSuccess && !state.data.setupCompleted;
  const config = useQuery({ queryKey: ["onboarding", "readiness", identity.userId, workspaceId, platform], queryFn: () => loadSetupReadiness(platform, workspaceId), enabled: needsSetup, retry: false });
  const steps = setupSteps(platform, config.data?.embeddingRequired);
  const sandbox = useQuery({ queryKey: ["personal-development-environment", identity.userId], queryFn: () => listDevelopmentEnvironments(), enabled: needsSetup, retry: false, refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000 }) });
  const [notice, setNotice] = useState<"incomplete" | "sandboxPending" | "configurationChanged" | null>(null);
  const complete = (step: SetupStep) => step === "sandbox" ? !sandbox.isError && sandboxInitialized(sandbox.data?.[0]) : !config.isError && Boolean(config.data?.[step]);
  const requested = search.get("step") as SetupStep | null;
  const missingPlatform = steps.find(item => item.startsWith("platform-") && !complete(item));
  // URL 可重看已完成的平台步骤，但不能跳过尚未就绪的平台配置进入个人清单。
  const allowed = requested && steps.includes(requested) && (!missingPlatform || steps.indexOf(requested) <= steps.indexOf(missingPlatform));
  const step = allowed ? requested : missingPlatform ?? steps.find(item => !complete(item)) ?? "sandbox";
  const index = steps.indexOf(step);
  const go = (next: SetupStep) => { const params = new URLSearchParams(search); params.set("step", next); setSearch(params, { replace: true }); setNotice(null); };
  const check = useMutation({
    mutationFn: async ({ guard, save }: { guard: () => void; save?: () => Promise<void> }) => {
      guard();
      setNotice(null);
      if (save) await save();
      guard();
      const [configuration, environment] = await Promise.all([config.refetch({ throwOnError: true }), sandbox.refetch({ throwOnError: true })]);
      guard();
      const ready = (item: SetupStep) => item === "sandbox" ? sandboxInitialized(environment.data?.[0]) : Boolean(configuration.data?.[item]);
      const checkedSteps = setupSteps(platform, configuration.data?.embeddingRequired);
      const checkedIndex = checkedSteps.indexOf(step);
      const changedPrerequisite = checkedSteps.find((item, position) => position < checkedIndex && item.startsWith("platform-") && !ready(item));
      if (changedPrerequisite) { go(changedPrerequisite); setNotice("configurationChanged"); return; }
      if (checkedIndex >= 0 && !ready(step)) { setNotice(step === "sandbox" ? "sandboxPending" : "incomplete"); return; }
      // 部署声明可能在保存期间变化；关闭 LightRAG 后从 Embedding 继续到 Connector。
      const next = checkedIndex < 0 ? checkedSteps.find(item => steps.indexOf(item) > index) : checkedSteps[checkedIndex + 1];
      if (next) { go(next); return; }
      const missing = checkedSteps.find(item => !ready(item));
      if (missing) { go(missing); setNotice("configurationChanged"); return; }
      const latest = await state.refetch({ throwOnError: true });
      guard();
      if (!latest.data) throw new Error("onboarding_state_unavailable");
      const saved = await saveOnboardingState("complete-setup", latest.data.revision);
      guard();
      client.setQueryData(onboardingKey(identity.userId), saved);
      navigate(destination, { replace: true });
    },
    onError: (_error, { guard }) => { try { guard(); void state.refetch(); } catch { /* 已离开的账号不再发起读取。 */ } },
  });
  const logout = useMutation({ mutationFn: logoutCurrentSession, onSuccess: () => { client.clear(); navigate("/login", { replace: true }); } });
  return { state, config, check, logout, platform, steps, step, index, go, notice, complete, bind };
}

function SetupWorkspace({ identity, workspaceId, destination }: { identity: AuthIdentity; workspaceId: string; destination: string }) {
  const { t, formatError } = useI18n();
  const [saveAction, setSaveAction] = useState<OnboardingSaveAction | null>(null);
  const { state, config, check, logout, platform, steps, step, index, go, notice, complete, bind } = useSetupFlow(identity, workspaceId, destination);
  if (state.isPending) return <div role="status" className="grid min-h-dvh place-items-center text-sm text-muted-foreground">{t("common.loading")}</div>;
  if (state.isError) return <div className="grid min-h-dvh place-content-center gap-4"><p role="alert">{t("onboarding.loadError")}</p><Button onClick={() => void state.refetch()}>{t("common.retry")}</Button></div>;
  // 同一清单组件保留完成动作的导航目标；首次重入由其完成状态守卫立即返回。
  if (state.data.setupCompleted) return <PersonalOnboardingPage identity={identity} workspaceId={workspaceId} destination={destination} />;
  if (platform && config.isPending) return <div role="status" className="grid min-h-dvh place-items-center text-sm text-muted-foreground">{t("common.loading")}</div>;
  if (!step.startsWith("platform-")) return <PersonalOnboardingPage identity={identity} workspaceId={workspaceId} destination={destination} />;
  const progress = steps.filter(item => item.startsWith("platform-") || item === "personal-git");
  const saveSection = step === "platform-llm" ? "gateway" : step === "platform-chat-agent" ? "chat-agent" : step === "platform-embedding" ? "embedding" : step === "platform-git" ? "connectors" : step === "platform-webhook" ? "webhook" : null;
  const unifiedSave = saveSection !== null;
  const activeAction = saveAction?.section === saveSection ? saveAction : null;
  const checkFailed = config.isError || check.isError || logout.isError;
  const feedbackKey = checkFailed ? "onboarding.checkError" : notice === "incomplete" && step === "platform-llm" ? "onboarding.llmIncomplete" : notice ? `onboarding.${notice}` as const : null;
  return <div className="min-h-dvh bg-background text-foreground" data-slot="onboarding-page">
    <header className="flex items-center justify-between border-b border-border px-7 py-4 xl:px-10">
      <BrandLogo /><div className="flex items-center gap-3"><span className="text-xs text-muted-foreground">{identity.displayName}</span><Button variant="ghost" asChild><Link to="/account/profile">{t("onboarding.account")}</Link></Button><Button variant="ghost" disabled={logout.isPending} onClick={() => logout.mutate()}>{t("onboarding.signOut")}</Button></div>
    </header>
    <PageFrame><PageColumn variant="with-navigation" className="pt-5">
        <aside><p className="mb-2 text-sm font-semibold">{t("onboarding.gateway.welcome")}</p><p className="mb-7 text-xs leading-5 text-muted-foreground">{t("onboarding.gateway.intro")}</p><ol className="grid gap-4" aria-label={t("onboarding.progress")}>{progress.map((item, position) => <li key={item} aria-current={item === step ? "step" : undefined} className="flex items-center gap-3 text-xs">
          <span className={`grid size-7 shrink-0 place-items-center rounded-full ${item === step ? "bg-primary text-primary-foreground" : "bg-muted text-muted-foreground"}`}>{complete(item) ? <Check className="size-3.5" aria-hidden="true" /> : position + 1}</span>
          <span className={item === step ? "font-semibold text-foreground" : "text-muted-foreground"}>{t(item === "personal-git" ? "onboarding.optionalPersonal" : `onboarding.${item}`)}</span>
        </li>)}</ol><p className="mt-8 text-xs leading-6 text-muted-foreground">{t("onboarding.savedNotice")}</p></aside>
        <section className="min-w-0" aria-labelledby="setup-step-title"><PageColumn className="mx-0">
          <PageHeader title={<span id="setup-step-title">{t(step === "platform-llm" ? "onboarding.gateway.title" : `onboarding.${step}`)}</span>} description={t(`onboarding.${step}.help`)} meta={t("onboarding.step", { current: index + 1, total: progress.length })} />
          <fieldset disabled={check.isPending} className="min-w-0"><Suspense fallback={<p role="status">{t("common.loading")}</p>}><SetupPanel step={step} workspaceId={workspaceId} platform={platform} userId={identity.userId} onActionChange={setSaveAction} /></Suspense></fieldset>
          {feedbackKey && <Alert id="setup-check-feedback" variant="destructive" className="mt-5">
            <AlertTitle>{t(!checkFailed && notice === "incomplete" ? "onboarding.incompleteTitle" : "onboarding.checkFailedTitle")}</AlertTitle>
            <AlertDescription>
              {checkFailed && <p>{formatError(check.error ?? config.error ?? logout.error)}</p>}
              <p>{t(feedbackKey)}</p>
            </AlertDescription>
          </Alert>}
          <footer className="mt-8 flex items-center justify-between gap-4 border-t border-border pt-5">
            <Button className={index === 0 ? "invisible" : undefined} variant="outline" disabled={index === 0 || check.isPending} onClick={() => go(steps[index - 1])}><ChevronLeft className="size-3.5" />{t("onboarding.previous")}</Button>
            <Button aria-describedby={feedbackKey ? "setup-check-feedback" : undefined} disabled={check.isPending || unifiedSave && (!activeAction || activeAction.disabled) || step === "sandbox" && !complete("sandbox")} onClick={() => check.mutate({ guard: bind(), save: unifiedSave ? activeAction?.submit : undefined })}>{check.isPending ? <LoaderCircle className="size-3.5 motion-safe:animate-spin" /> : <ChevronRight className="size-3.5" />}{t(check.isPending ? "onboarding.checking" : step === "sandbox" ? "onboarding.finish" : unifiedSave ? "onboarding.gateway.saveAndContinue" : "onboarding.continue")}</Button>
          </footer>
        </PageColumn></section>
    </PageColumn></PageFrame>
  </div>;
}

function SetupPanel({ step, workspaceId, platform, userId, onActionChange }: { step: SetupStep; workspaceId: string; platform: boolean; userId: string; onActionChange: (action: OnboardingSaveAction | null) => void }) {
  if (step === "platform-llm" || step === "platform-chat-agent") return <LLMPanel key={step} embedded mode="onboarding" onOnboardingActionChange={onActionChange} section={step === "platform-llm" ? "gateway" : "chat-agent"} />;
  if (step === "platform-embedding") return <EmbeddingPanel embedded mode="onboarding" onOnboardingActionChange={onActionChange} />;
  if (step === "platform-git") return <ConnectorPanel onOnboardingActionChange={onActionChange} />;
  if (step === "platform-webhook") return <PlatformWebhookService onActionChange={onActionChange} />;
  if (step === "sandbox") return <SetupSandboxPanel platform={platform} workspaceId={workspaceId} userId={userId} />;
  return <OnboardingPersonalConnectors key={step} kind={step === "personal-git" ? "git" : "llm"} workspaceId={workspaceId} />;
}

/** 平台运行目录缺失时，管理员可在首次流程内修复，避免被入口门禁锁在配置外。 */
function SetupSandboxPanel({ platform, workspaceId, userId }: { platform: boolean; workspaceId: string; userId: string }) {
  const { t } = useI18n();
  return <>
    {platform && <DisclosureRoot className="mb-6 border-y border-border py-4">
      <DisclosureTrigger asChild><Button variant="outline">{t("onboarding.runtimeDefaults")}</Button></DisclosureTrigger>
      <DisclosureContent className="mt-4">
        <p className="mb-4 text-xs leading-5 text-muted-foreground">{t("onboarding.runtimeDefaultsHelp")}</p>
        <Suspense fallback={<p role="status">{t("common.loading")}</p>}><PlatformSandboxPanel embedded configurationOnly workspaceId={workspaceId} /></Suspense>
      </DisclosureContent>
    </DisclosureRoot>}
    <OnboardingSandboxSetup userId={userId} />
  </>;
}
