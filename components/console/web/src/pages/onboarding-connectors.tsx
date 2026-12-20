import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { TrackerConnector } from "../api/generated/models";
import { PageSection, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { useI18n } from "../components/use-i18n";
import { listAdminTrackerConnectors, saveAdminTrackerConnector } from "../api/tracker-connectors";
import { listAdminGitConnectors, saveGitConnector } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { AuthIdentity, GitConnector } from "../lib/types";
import { ConnectorConfigurationCard } from "./platform-connector-card";
import type { OnboardingSaveAction } from "./onboarding-save-action";
import { useOnboardingScope } from "./use-onboarding-scope";

type Choice = { kind: "git"; connector: GitConnector } | { kind: "tracker"; connector: TrackerConnector };
type Draft = { choice: Choice; enabled: boolean };
const keyOf = (choice: Choice) => `${choice.kind}:${choice.connector.id}`;

export function OnboardingConnectors({ onOnboardingActionChange }: { onOnboardingActionChange: (action: OnboardingSaveAction | null) => void }) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  if (identity.isPending) return <PageState kind="loading" title={t("common.loading")} />;
  if (!identity.data?.isAdmin) return <PageState kind="error" title={t("settings.gitServicesSettingsPage.administratorPermissionRequired")} />;
  return <ConnectorSelection key={identity.data.userId} ownerId={identity.data.userId} onActionChange={onOnboardingActionChange} />;
}

function useConnectorSelection(ownerId: string) {
  const client = useQueryClient();
  const bind = useOnboardingScope(ownerId);
  const git = useQuery({ queryKey: ["admin", "git-connectors"], queryFn: listAdminGitConnectors, retry: false });
  const tracker = useQuery({ queryKey: ["admin", "tracker-connectors"], queryFn: listAdminTrackerConnectors, retry: false });
  const [drafts, setDrafts] = useState<Record<string, Draft>>({});
  const rows: Choice[] = [...(git.data ?? []).map(connector => ({ kind: "git" as const, connector })), ...(tracker.data ?? []).map(connector => ({ kind: "tracker" as const, connector }))];
  const save = useMutation({ mutationFn: async () => {
    const scope = bind();
    const guard = () => { scope(); if (client.getQueryData<AuthIdentity>(["auth", "me"])?.userId !== ownerId) throw new Error("onboarding_scope_changed"); };
    for (const [key, draft] of Object.entries(drafts)) {
      guard();
      const choice = draft.choice;
      const saved = choice.kind === "git"
        ? await saveGitConnector({ connector: { ...choice.connector, enabled: draft.enabled }, expectedRevision: choice.connector.revision })
        : await saveAdminTrackerConnector({ connector: { ...choice.connector, enabled: draft.enabled }, expectedRevision: choice.connector.revision });
      guard();
      client.setQueryData<Array<GitConnector | TrackerConnector>>(["admin", `${choice.kind}-connectors`], current => (current ?? []).map(item => item.id === saved.id ? saved : item));
      // 已提交项立即推进基线；后续项失败时只重试剩余草稿。
      setDrafts(current => { const next = { ...current }; if (next[key] === draft) delete next[key]; return next; });
      void client.invalidateQueries({ queryKey: [`${choice.kind}-connectors`] });
    }
  } });
  const toggle = (choice: Choice) => setDrafts(current => {
    const key = keyOf(choice);
    const existing = current[key];
    const baseline = existing?.choice ?? choice;
    const enabled = !(existing?.enabled ?? choice.connector.enabled);
    const next = { ...current };
    if (enabled === baseline.connector.enabled) delete next[key];
    else next[key] = { choice: baseline, enabled };
    return next;
  });
  const dirty = Object.keys(drafts).length > 0;
  useSettingsDraftNavigation(dirty, save.isPending);
  return { git, tracker, rows, drafts, toggle, dirty, save, loaded: git.isSuccess && tracker.isSuccess, failed: git.isError || tracker.isError };
}

function ConnectorSelection({ ownerId, onActionChange }: { ownerId: string; onActionChange: (action: OnboardingSaveAction | null) => void }) {
  const { t } = useI18n();
  const setup = useConnectorSelection(ownerId);
  const { mutateAsync: save } = setup.save;
  useEffect(() => {
    onActionChange({ section: "connectors", disabled: !setup.loaded || setup.failed || setup.save.isPending, submit: async () => { if (setup.dirty) await save(); } });
    return () => onActionChange(null);
  }, [onActionChange, setup.loaded, setup.failed, setup.save.isPending, setup.dirty, save]);
  if (setup.failed) return <PageState kind="error" title={t("onboarding.connectors.loadError")} action={<Button variant="outline" onClick={() => void Promise.all([setup.git.refetch(), setup.tracker.refetch()])}>{t("common.retry")}</Button>} />;
  if (!setup.loaded) return <PageState kind="loading" title={t("common.loading")} />;
  return <PageSection variant="plain">
    {setup.rows.length ? <div role="list" aria-label={t("onboarding.connectors.catalog")} className="grid min-w-0 grid-cols-2 gap-4" data-slot="onboarding-connector-list">
      {setup.rows.map(choice => {
        const key = keyOf(choice);
        const item = { ...choice.connector, enabled: setup.drafts[key]?.enabled ?? choice.connector.enabled };
        return <ConnectorConfigurationCard key={key} item={item} summary={{ kind: choice.kind, provider: item.provider, type: t(choice.kind === "git" ? "settings.connector.git" : "settings.platformSettingsPages.trackerServices"), fields: [{ label: t("settings.connector.serviceUrl"), value: item.baseUrl }] }} pending={setup.save.isPending} onToggle={() => setup.toggle(choice)} />;
      })}
    </div> : <PageState kind="empty" title={t("onboarding.connectors.empty")} />}
    <p role="status" className="mt-4 text-xs text-muted-foreground">{t(setup.dirty ? "settings.modelSettings.unsaved" : "onboarding.connectors.later")}</p>
  </PageSection>;
}
