import { useRef, useState, type ReactNode } from "react";
import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Navigate, useNavigate } from "react-router-dom";
import { Check, Circle, Code2, LoaderCircle, MessagesSquare, Sparkles } from "lucide-react";
import { BrandLogo } from "../components/brand-logo";
import { PageColumn, PageFormField, PageFrame, PageHeader } from "../components/product/page";
import { GuideSuppressionProvider } from "../components/user-guide/user-guide-provider";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { SelectControl } from "../components/ui/select";
import { useI18n } from "../components/use-i18n";
import { getUserGitCredentials, getUserLLMCredentials, listAllAvailableModels, listGitConnectors } from "../lib/http-api";
import { getHiddenOnboardingConnectors, getOnboardingState, onboardingKey, saveOnboardingState } from "../lib/onboarding-api";
import type { AuthIdentity, ModelProfile } from "../lib/types";
import { ConnectorCredentialDialog } from "./connector-credential-dialog";
import { ConnectorDraftProvider, connectorDraftKey, useConnectorDrafts } from "./connector-drafts";
import { ConnectorOAuthProvider } from "./connector-oauth";
import { connectorKeys, type OrdinaryConnector, type ConnectorStatus } from "./connector-types";
import { useOnboardingScope } from "./use-onboarding-scope";
import { MaaSAccountSection } from "./maas-integration-section";

type PersonalSetupProps = { identity: AuthIdentity; workspaceId: string; destination: string };
type CredentialEntry = Extract<OrdinaryConnector, { kind: "git" | "model" }>;
type QueryState = { isPending: boolean; isError: boolean };

function credentialState(query: QueryState, value?: { configured: boolean; needsReauthorization?: boolean }): ConnectorStatus {
  if (query.isError) return "unknown";
  if (query.isPending) return "loading";
  return value?.needsReauthorization ? "reauthorize" : value?.configured ? "connected" : "disconnected";
}

function groupModels(models: ModelProfile[]) {
  const groups = new Map<string, { gatewayId: string; name: string; models: string[] }>();
  for (const model of models) {
    const group = groups.get(model.gatewayId) ?? { gatewayId: model.gatewayId, name: model.gatewayName, models: [] };
    group.models.push(model.logicalName); groups.set(model.gatewayId, group);
  }
  return [...groups.values()];
}

function usePersonalCatalog({ identity, workspaceId }: PersonalSetupProps, enabled: boolean) {
  const userId = identity.userId;
  const policies = useQuery({ queryKey: ["onboarding", workspaceId, "hidden-connectors"], queryFn: () => getHiddenOnboardingConnectors(workspaceId), enabled, retry: false });
  const git = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors, enabled, retry: false });
  const models = useQuery({ queryKey: ["onboarding", "models", "available", workspaceId], queryFn: () => listAllAvailableModels(workspaceId), enabled, retry: false });
  const gitKeys = useQuery({ queryKey: connectorKeys.git(userId), queryFn: () => getUserGitCredentials(), enabled, retry: false });
  const modelKeys = useQuery({ queryKey: connectorKeys.model(userId, workspaceId), queryFn: () => getUserLLMCredentials(undefined, workspaceId), enabled, retry: false });
  const exposed = (id: string) => policies.isSuccess && !policies.data.ids.includes(id);
  const gitEntries: CredentialEntry[] = (git.data ?? []).filter(item => item.enabled && exposed(`git-${item.id}`)).map(site => {
    const credential = gitKeys.data?.find(item => item.connectorId === site.id);
    return { id: `git:${site.id}`, kind: "git", name: site.name, description: site.baseUrl, site, credential, status: policies.isError || git.isError ? "unknown" : credentialState(gitKeys, credential) };
  });
  const modelEntries: CredentialEntry[] = groupModels(models.data ?? []).filter(item => exposed(`llm-${item.gatewayId}`)).map(item => {
    const credential = modelKeys.data?.find(value => value.gatewayId === item.gatewayId);
    return { ...item, id: `model:${item.gatewayId}`, kind: "model", description: item.models.join(" · "), credential, status: policies.isError || models.isError ? "unknown" : credentialState(modelKeys, credential) };
  });
  const summary = (entries: CredentialEntry[], queries: QueryState[]): ConnectorStatus => {
    if (queries.some(query => query.isError)) return "unknown";
    if (queries.some(query => query.isPending)) return "loading";
    return entries.some(entry => entry.status === "connected") ? "connected" : entries.some(entry => entry.status === "reauthorize") ? "reauthorize" : "disconnected";
  };
  return { gitEntries, modelEntries, gitStatus: summary(gitEntries, [policies, git, gitKeys]), modelStatus: summary(modelEntries, [policies, models, modelKeys]),
    failed: [policies, git, models, gitKeys, modelKeys].some(query => query.isError) };
}

function useCompleteSetup(props: PersonalSetupProps) {
  const { identity, workspaceId } = props;
  const navigate = useNavigate();
  const client = useQueryClient();
  const bind = useOnboardingScope(`${identity.userId}:${workspaceId}`);
  const state = useQuery({ queryKey: onboardingKey(identity.userId), queryFn: getOnboardingState, retry: false });
  const submit = useMutation({ mutationFn: async ({ destination, guard }: { destination: string; guard: () => void }) => {
    guard();
    if (!state.data?.setupCompleted) {
      const latest = await state.refetch({ throwOnError: true });
      guard();
      if (!latest.data) throw new Error("onboarding_state_unavailable");
      if (!latest.data.setupCompleted) {
        const saved = await saveOnboardingState("complete-setup", latest.data.revision);
        guard();
        client.setQueryData(onboardingKey(identity.userId), saved);
        void client.invalidateQueries({ queryKey: ["onboarding", "readiness"] });
      }
    }
    guard(); navigate(destination, { replace: true });
  } });
  return { state, submit, enter: (destination: string) => { if (!submit.isPending) submit.mutate({ destination, guard: bind() }); } };
}

/** 清单只记录已看过引导；凭据按需独立保存，不创建或分配运行资源。 */
export function PersonalOnboardingPage(props: PersonalSetupProps) {
  return <GuideSuppressionProvider><ConnectorDraftProvider key={`${props.identity.userId}:${props.workspaceId}`} scope={`onboarding:${props.identity.userId}:${props.workspaceId}`}><ConnectorOAuthProvider><PersonalChecklist {...props} /></ConnectorOAuthProvider></ConnectorDraftProvider></GuideSuppressionProvider>;
}

function PersonalChecklist(props: PersonalSetupProps) {
  const { identity, destination, workspaceId } = props;
  const { t } = useI18n();
  const { state, submit, enter } = useCompleteSetup(props);
  const catalog = usePersonalCatalog(props, state.isSuccess && !state.data.setupCompleted);
  const [selected, setSelected] = useState<CredentialEntry | null>(null);
  const [imOpen, setIMOpen] = useState(false);
  const fallback = useRef<HTMLButtonElement>(null);
  if (state.isPending) return <div role="status" className="grid min-h-dvh place-items-center text-sm text-muted-foreground">{t("common.loading")}</div>;
  if (state.isError) return <div className="grid min-h-dvh place-content-center gap-4"><p role="alert">{t("onboarding.loadError")}</p><Button onClick={() => void state.refetch()}>{t("common.retry")}</Button></div>;
  // 本页完成后的导航目标由点击动作拥有；Router 提交前不能被缓存中的完成状态改写。
  if (state.data.setupCompleted && submit.isIdle) return <Navigate replace to={destination} />;
  return <div className="min-h-dvh bg-background text-foreground" data-slot="personal-onboarding-page">
    <header className="flex items-center justify-between border-b border-border px-7 py-4 xl:px-10"><BrandLogo /><span className="text-xs text-muted-foreground">{identity.displayName}</span></header>
    <PageFrame><PageColumn><PageHeader title={t("onboarding.checklist.title")} description={t("onboarding.checklist.intro")} />
      <MaaSAccountSection userId={identity.userId} compact />
      <div className="divide-y divide-border border-y border-border">
        <ChecklistRow icon={<Sparkles className="size-5" />} title={t("onboarding.checklist.model")} description={t("onboarding.optionalModelHelp")} action={t("common.view")} status={catalog.modelStatus} disabled={!catalog.modelEntries.length || submit.isPending} onConfigure={() => setSelected(catalog.modelEntries[0]!)} />
        <ChecklistRow icon={<Code2 className="size-5" />} title={t("onboarding.checklist.git")} description={t("onboarding.optionalGitHelp")} status={catalog.gitStatus} disabled={!catalog.gitEntries.length || submit.isPending} onConfigure={() => setSelected(catalog.gitEntries[0]!)} />
        <ChecklistRow icon={<MessagesSquare className="size-5" />} title={t("onboarding.checklist.im")} description={t("onboarding.checklist.imHelp")} action={t("onboarding.checklist.imAction")} onConfigure={() => setIMOpen(true)} disabled={submit.isPending} />
      </div>
      {catalog.failed && <p role="status" className="mt-4 text-xs text-muted-foreground">{t("onboarding.optionalLoadError")}</p>}
      <p className="mt-5 text-xs text-muted-foreground">{t("onboarding.optionalSandboxNotice")}</p>
      {submit.isError && <p role="alert" className="mt-4 text-xs text-destructive">{t("onboarding.checklist.finishError")}</p>}
      <footer className="mt-6 flex items-center justify-end gap-3"><Button variant="outline" disabled={submit.isPending} onClick={() => enter(`/w/${workspaceId}/connectors`)}>{t("onboarding.checklist.manage")}</Button><Button ref={fallback} disabled={submit.isPending} onClick={() => enter(destination)}>{submit.isPending && <LoaderCircle className="size-3.5 animate-spin" />}{t("onboarding.checklist.start")}</Button></footer>
      <Link className="mt-5 w-fit text-xs text-muted-foreground underline" to="/account/profile">{t("onboarding.account")}</Link>
    </PageColumn></PageFrame>
    {selected && <ChecklistCredential selected={selected} entries={selected.kind === "git" ? catalog.gitEntries : catalog.modelEntries} userId={identity.userId} workspaceId={workspaceId} fallbackFocusRef={fallback} onSelect={setSelected} onClose={() => setSelected(null)} />}
    <IMBindingGuide open={imOpen} onClose={() => setIMOpen(false)} />
  </div>;
}

function ChecklistRow({ icon, title, description, status, action, disabled, onConfigure }: { icon: ReactNode; title: string; description: string; status?: ConnectorStatus; action?: string; disabled: boolean; onConfigure: () => void }) {
  const { t } = useI18n();
  const key = status === "connected" ? "configured" : status === "reauthorize" ? "reauthorize" : status === "loading" ? "loading" : status === "unknown" ? "unknown" : "unconfigured";
  return <section className="flex items-center gap-4 py-6">
    <span className="text-muted-foreground">{icon}</span><div className="min-w-0 flex-1"><div className="flex items-center gap-3"><h2 className="text-sm font-medium">{title}</h2><Badge tone="muted">{t(status ? `onboarding.checklist.${key}` : "onboarding.checklist.imStatus")}</Badge></div><p className="mt-2 text-xs leading-5 text-muted-foreground">{description}</p></div>
    {status === "connected" ? <Check className="size-4 text-muted-foreground" aria-hidden="true" /> : <Circle className="size-4 text-muted-foreground" aria-hidden="true" />}<Button variant="outline" disabled={disabled} onClick={onConfigure} aria-label={`${action ?? t("onboarding.checklist.configure")} ${title}`}>{action ?? t("onboarding.checklist.configure")}</Button>
  </section>;
}

function ChecklistCredential({ selected, entries, userId, workspaceId, fallbackFocusRef, onSelect, onClose }: { workspaceId: string; selected: CredentialEntry; entries: CredentialEntry[]; userId: string; fallbackFocusRef: React.RefObject<HTMLElement | null>; onSelect: (entry: CredentialEntry) => void; onClose: () => void }) {
  const { t } = useI18n();
  const drafts = useConnectorDrafts();
  const pending = useIsMutating({ mutationKey: ["connector-write", drafts.scope] }) > 0;
  // 已选择目标从目录消失时保留身份并禁写，不自动把旧输入交给新的默认服务。
  const entry = entries.find(item => item.id === selected.id) ?? { ...selected, status: "unknown" as const };
  const change = (id: string) => {
    const next = entries.find(item => item.id === id);
    if (!next || pending) return;
    drafts.discard(connectorDraftKey(selected.kind, selected.id)); onSelect(next);
  };
  return <ConnectorCredentialDialog key={entry.id} entry={entry} userId={userId} workspaceId={workspaceId} onClose={onClose} fallbackFocusRef={fallbackFocusRef} selector={<PageFormField label={t(entry.kind === "git" ? "onboarding.selectGit" : "onboarding.selectLLM")}><SelectControl placeholder={t("onboarding.optionalSelect")} ariaLabel={t(entry.kind === "git" ? "onboarding.selectGit" : "onboarding.selectLLM")} disabled={pending} value={entry.id} options={entries.map(item => ({ value: item.id, label: item.name }))} onChange={change} /></PageFormField>} />;
}

function IMBindingGuide({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n();
  return <Dialog open={open} title={t("onboarding.checklist.imAction")} onClose={onClose} footer={<Button onClick={onClose}>{t("common.close")}</Button>}>
    <ol className="grid list-decimal gap-3 pl-5 text-sm leading-6"><li>{t("onboarding.checklist.imStep1")}</li><li>{t("onboarding.checklist.imStep2")}</li><li>{t("onboarding.checklist.imStep3")}</li></ol>
    <p className="mt-5 text-xs leading-5 text-muted-foreground">{t("onboarding.checklist.imBoundary")}</p>
  </Dialog>;
}
