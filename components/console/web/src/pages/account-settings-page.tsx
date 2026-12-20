import { useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "../components/console-state-provider";
import { useEffect, useMemo, useState } from "react";
import { PageColumn, PageField, PageFormField, PageFormGrid, PageFrame, PageHeader, PageSection, PageState } from "../components/product/page";
import { AgentActionModeControl, useAgentActionModeSetting } from "../components/agent-action-mode-control";
import { Checkbox } from "../components/ui/checkbox";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { useConsolePreferences } from "../components/console-preferences";
import { useI18n } from "../components/use-i18n";
import { getAccountProfile, listDevelopmentEnvironments, listObservabilityRuns, saveAccountProfile } from "../lib/http-api";
import type { AccountProfile, AuthIdentity } from "../lib/types";

import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";

export type AccountSettingsSection = "organization" | "usage" | "preferences";

export function AccountSettingsPage({ section, workspaceId, identity }: { section: AccountSettingsSection; workspaceId: string; identity: AuthIdentity }) {
  const profile = useQuery({ queryKey: ["account", "profile"], queryFn: getAccountProfile, retry: false });
  const page = section === "usage" ? <AccountUsage workspaceId={workspaceId} identity={identity} /> : section === "organization" ? <AccountOrganization workspaceId={workspaceId} identity={identity} profile={profile.data} loading={profile.isLoading} /> : <AccountEditor workspaceId={workspaceId} value={profile.data} loading={profile.isLoading} failed={profile.isError} />;
  return <div data-slot="account-settings" className="min-w-0">{page}</div>;
}

function AccountEditor({ workspaceId, value, loading, failed }: { workspaceId: string; value?: AccountProfile; loading: boolean; failed: boolean }) {
  const queryClient = useQueryClient();
  const { theme, setLanguage, setTheme, setChatDetailMode } = useConsolePreferences();
  const { t } = useI18n();
  const [draft, setDraft] = useState<AccountProfile>();
  useEffect(() => { if (value) setDraft(value); }, [value]);
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => { if (!draft) throw new Error("profile is required"); return saveAccountProfile({ profile: draft, expectedRevision: draft.revision, expectedUserRevision: draft.userRevision }); }, onSuccess: (saved) => { queryClient.setQueryData(["account", "profile"], saved); queryClient.invalidateQueries({ queryKey: ["auth", "me"] }); setLanguage(saved.language); if (saved.chatDetailMode) setChatDetailMode(saved.chatDetailMode); } });
  return <PageFrame><PageColumn className="gap-6">
    <PageHeader breadcrumb={t("catalog.final.myAccount")} title={t("account.preferences")} description={t("account.preferencesDescription")} />
    {failed ? <PageState kind="error" title={t("account.loadFailed")} /> : loading || !draft ? <PageState kind="loading" title={t("account.loading")} /> : <PageSection title={t("account.platformPreferences")}>
      <div className="grid min-w-0 gap-5">
        <PageFormGrid columns={2}>
          <PageFormField label={t("language.label")}>
            <SelectControl ariaLabel={t("account.language")} value={draft.language} placeholder={t("account.selectLanguage")} options={[{ value: "zh-CN", label: t("language.zhCN") }, { value: "en", label: t("language.en") }]} onChange={(language) => setDraft({ ...draft, language: language as AccountProfile["language"] })} />
          </PageFormField>
          <PageFormField label={t("theme.label")}>
            <SelectControl ariaLabel={t("account.theme")} value={theme} placeholder={t("account.selectTheme")} options={[{ value: "light", label: t("theme.light") }, { value: "dark", label: t("theme.dark") }, { value: "system", label: t("theme.system") }]} onChange={(next) => setTheme(next as AccountProfile["theme"])} />
          </PageFormField>
          <PageFormField label={t("account.timezone")} htmlFor="account-settings-timezone">
            <Input id="account-settings-timezone" aria-label={t("account.timezone")} value={draft.timezone} onChange={(event) => setDraft({ ...draft, timezone: event.target.value })} />
          </PageFormField>
          <label className="flex items-center gap-2 text-sm text-foreground"><Checkbox checked={draft.taskNotifications} onCheckedChange={(checked) => setDraft({ ...draft, taskNotifications: checked === true })} /><span>{t("account.taskNotifications")}</span></label>
          <label className="flex items-center gap-2 text-sm text-foreground"><Checkbox checked={draft.approvalNotifications} onCheckedChange={(checked) => setDraft({ ...draft, approvalNotifications: checked === true })} /><span>{t("account.approvalNotifications")}</span></label>
        </PageFormGrid>
        {save.isError && <p role="alert" className="text-xs text-destructive">{t("account.saveFailed")}</p>}
        <div className="flex justify-end"><SaveButton type="button" pending={save.isPending} disabled={!draft.displayName.trim() || !draft.timezone.trim()} onClick={() => save.mutate()} /></div>
      </div>
    </PageSection>}
    <UserActionModeSettings workspaceId={workspaceId} />
  </PageColumn></PageFrame>;
}

function UserActionModeSettings({ workspaceId }: { workspaceId: string }) { const { t } = useI18n();
  const { query, selected, mutation } = useAgentActionModeSetting(workspaceId, "user_default");
  return <PageSection title={t("settings.accountSettingsPage.assistantDefaultActionAuthorization")} description={t("settings.accountSettingsPage.newSessionsUseThisModeByDefaultYouCan")}>
    <div className="grid gap-3">
      {query.isLoading || !selected ? <PageState kind="loading" title={t("settings.accountSettingsPage.loadingAuthorizationSettings")} /> : <AgentActionModeControl value={selected.mode} disabled={mutation.isPending} onValueChange={(mode) => mutation.mutate(mode)} />}
      {(query.isError || mutation.isError) && <p role="alert" className="text-xs text-destructive">{t("settings.accountSettingsPage.authorizationSettingsWereNotSavedRefreshAndTryAgain")}</p>}
    </div>
  </PageSection>;
}

function AccountOrganization({ workspaceId, identity, profile, loading }: { workspaceId: string; identity: AuthIdentity; profile?: AccountProfile; loading: boolean }) { const { t } = useI18n();
  const membership = identity.workspaceMemberships?.find((item) => item.workspaceId === workspaceId);
  const organization = identity.organizations?.find((item) => item.id === membership?.organizationId);
  const organizationRole = identity.organizationMemberships?.find((item) => item.organizationId === membership?.organizationId)?.role;
  const rows = [[t("settings.accountSettingsPage.organization"), organization?.name ?? "—"], [t("settings.accountSettingsPage.department"), profile?.department || "—"], [t("settings.accountSettingsPage.employeeId"), profile?.employeeId || "—"], [t("settings.accountSettingsPage.manager"), profile?.manager || "—"], [t("catalog.labels.workspace"), workspaceId], [t("settings.accountSettingsPage.seat"), membership?.role ?? organizationRole ?? "—"]];
  return <PageFrame><PageColumn className="gap-6"><PageHeader breadcrumb={t("catalog.final.myAccount")} title={t("settings.accountSettingsPage.organizationInformation")} description={t("settings.accountSettingsPage.yourOrganizationAndWorkspaceIdentity")} /><PageSection>{loading ? <PageState kind="loading" title={t("settings.accountSettingsPage.loadingOrganizationInformation")} /> : rows.map(([label, content]) => <PageField key={label} label={label}><strong className="font-medium text-foreground">{content}</strong></PageField>)}</PageSection></PageColumn></PageFrame>;
}

function AccountUsage({ workspaceId, identity }: { workspaceId: string; identity: AuthIdentity }) { const { locale, t } = useI18n();
  const machines = useQuery({ queryKey: ["personal-development-environment"], queryFn: () => listDevelopmentEnvironments() });
  const runs = useQuery({ queryKey: ["observability-runs", workspaceId], queryFn: () => listObservabilityRuns(workspaceId) });
  const mine = useMemo(() => (runs.data ?? []).filter((run) => run.ownerUserId === identity.userId), [identity.userId, runs.data]);
  const myMachines = machines.data ?? [];
  const tokens = mine.reduce((sum, run) => sum + run.inputTokens + run.outputTokens, 0);
  const cost = mine.reduce((sum, run) => sum + run.estimatedCostUsd, 0);
  const success = mine.filter((run) => run.status === "completed").length;
  const modelUsage = new Map<string, number>(); for (const run of mine) modelUsage.set(run.modelId || t("settings.accountSettingsPage.modelNotRecorded"), (modelUsage.get(run.modelId || t("settings.accountSettingsPage.modelNotRecorded")) ?? 0) + run.inputTokens + run.outputTokens);
  return <PageFrame><PageColumn variant="settings" className="@container gap-6"><PageHeader breadcrumb={t("catalog.final.myAccount")} title={t("settings.accountSettingsPage.usageDashboard")} description={t("settings.accountSettingsPage.actualTasksTokensAndCostsFromPersonalDevelopmentMachines")} /><div className="grid min-w-0 divide-y divide-border border-y border-border @2xl:grid-cols-4 @2xl:divide-x @2xl:divide-y-0"><Stat label={t("settings.accountSettingsPage.myDevelopmentMachines")} value={String(myMachines.length)} detail={t("settings.accountSettingsPage.running", { value0: myMachines.filter((item) => item.ready).length })} /><Stat label={t("settings.accountSettingsPage.aiTasksThisPeriod")} value={String(mine.length)} detail={t("settings.accountSettingsPage.succeededOther", { value0: success, value1: mine.length - success })} /><Stat label={t("settings.accountSettingsPage.tokenUsage")} value={formatCompact(locale, tokens)} detail={t("settings.accountSettingsPage.attributedToTaskOwner")} /><Stat label={t("settings.accountSettingsPage.estimatedCost")} value={formatUSD(locale, cost)} detail={t("settings.accountSettingsPage.basedOnFrozenModelPricing")} /></div><div className="grid min-w-0 gap-6 @3xl:grid-cols-[minmax(0,1.7fr)_minmax(16rem,1fr)]"><PageSection title={t("settings.accountSettingsPage.myRecentTasks")} actions={<span className="text-xs text-muted-foreground">{t("catalog.sentences.account_settings_page.value13", { value0: mine.length })}</span>}>{mine.length ? <div className="divide-y divide-border border-y border-border">{mine.slice(0, 10).map((run) => <div className="flex min-w-0 items-center justify-between gap-3 py-3" key={run.runId}><span className="grid min-w-0 gap-0.5"><strong className="truncate text-sm font-medium text-foreground">{run.title}</strong><small className="text-xs text-muted-foreground">{run.modelId || t("settings.accountSettingsPage.modelNotRecorded")} · {new Date(run.startedAt).toLocaleString(locale)}</small></span><em className="shrink-0 font-mono text-xs not-italic text-foreground">{formatUSD(locale, run.estimatedCostUsd)}</em></div>)}</div> : <PageState kind="empty" title={t("settings.accountSettingsPage.noTasksAttributedToThisAccount")} />}</PageSection><aside className="min-w-0"><PageSection title={t("settings.accountSettingsPage.modelUsage")} actions={<span className="text-xs text-muted-foreground">{t("settings.accountSettingsPage.byTokens")}</span>}>{modelUsage.size ? <div className="divide-y divide-border border-y border-border">{[...modelUsage.entries()].sort((a, b) => b[1] - a[1]).map(([model, value]) => <div className="flex min-w-0 items-center justify-between gap-3 py-3" key={model}><strong className="min-w-0 truncate text-sm font-medium text-foreground">{model}</strong><em className="shrink-0 font-mono text-xs not-italic text-foreground">{formatCompact(locale, value)}</em></div>)}</div> : <PageState kind="empty" title={t("settings.teamSettingsPages.noData")} />}</PageSection></aside></div></PageColumn></PageFrame>;
}

function Stat({ label, value, detail }: { label: string; value: string; detail: string }) { return <article className="grid min-w-0 content-start gap-1.5 px-4 py-3 first:pl-0"><span className="text-xs text-muted-foreground">{label}</span><strong className="font-mono text-2xl font-semibold tabular-nums text-foreground">{value}</strong><small className="text-xs text-muted-foreground">{detail}</small></article>; }
function formatCompact(locale: string, value: number) { return new Intl.NumberFormat(locale, { notation: value >= 10_000 ? "compact" : "standard", maximumFractionDigits: 1 }).format(value); }
function formatUSD(locale: string, value: number) { return new Intl.NumberFormat(locale, { style: "currency", currency: "USD" }).format(value); }
