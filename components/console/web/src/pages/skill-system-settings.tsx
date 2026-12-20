import { useI18n } from "../components/use-i18n";
import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, LockKeyhole } from "lucide-react";
import { Button } from "../components/ui/button";
import { Switch } from "../components/ui/switch";
import { ApiClientError } from "../api/errors";
import { getSkillSystemSetting, saveSkillSystemSetting, type SkillSystemSetting } from "../lib/skill-system-api";

import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";

type Draft = { system: boolean; enabled: boolean; baseRevision: number };

export function SkillSystemSettings({ capabilityId, displayName, description, canManage, onViewFiles }: {
  capabilityId: string;
  displayName: string;
  description: string;
  canManage: boolean;
  onViewFiles: () => void;
}) { const { t } = useI18n();
  const client = useQueryClient();
  const queryKey = ["skill-system-setting", capabilityId] as const;
  const current = useQuery({ queryKey, queryFn: () => getSkillSystemSetting(capabilityId), retry: false });
  const [draft, setDraft] = useState<Draft | null>(null);
  const [latest, setLatest] = useState<SkillSystemSetting | null>(null);

  useEffect(() => {
    if (current.data && draft === null) setDraft({ system: current.data.system, enabled: current.data.enabled, baseRevision: current.data.revision });
  }, [current.data, draft]);

  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: (value: Draft) => saveSkillSystemSetting({ capabilityId, system: value.system, enabled: value.enabled, expectedRevision: value.baseRevision }),
    onSuccess: (saved) => {
      client.setQueryData(queryKey, saved);
      setDraft({ system: saved.system, enabled: saved.enabled, baseRevision: saved.revision });
      setLatest(null);
    },
  });
  const refresh = useMutation({ mutationFn: () => getSkillSystemSetting(capabilityId), onSuccess: setLatest });
  const conflict = save.error instanceof ApiClientError && save.error.status === 409;
  const dirty = !!current.data && !!draft && (draft.system !== current.data.system || draft.enabled !== current.data.enabled);

  if (current.isError) return <div role="alert" className="space-y-3 py-8 text-sm text-destructive"><p>{t("settings.skillSystemSettings.unableToLoadSystemSettings")}</p><Button variant="outline" onClick={() => void current.refetch()}>{t("settings.skillSystemSettings.retryLoading")}</Button></div>;
  if (current.isPending || !draft) return <p role="status" className="py-8 text-sm text-muted-foreground">{t("settings.skillSystemSettings.loadingSystemSettings")}</p>;

  return <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_15rem] gap-8 py-6">
    <section className="min-w-0">
      <h2 className="text-sm font-semibold">{t("settings.skillSystemSettings.automaticallyIncludeInstructions")}</h2>
      <p className="mt-2 text-xs leading-6 text-muted-foreground">{t("settings.skillSystemSettings.whenEnabledNewTurnsOfTheFusionAssistantMain")}</p>
      {!canManage && <p className="mt-4 flex items-center gap-2 rounded-lg bg-muted p-3 text-xs"><LockKeyhole size={14} />{t("settings.skillSystemSettings.thisViewIsReadOnlyOnlyPlatformAdministratorsCan")}</p>}
      <div className="mt-5 divide-y divide-border border-y border-border">
        <div className="flex items-center justify-between gap-5 py-5"><div><label htmlFor="skill-system" className="text-sm font-medium">{t("settings.skillSystemSettings.markAsSystemSkill")}</label><p className="mt-1.5 text-xs text-muted-foreground">{t("settings.skillSystemSettings.theSystemSuppliesUsageRulesAutomaticallyWithoutRepeatedManual")}</p></div><Switch id="skill-system" checked={draft.system} disabled={!canManage || save.isPending} onCheckedChange={(system) => { setDraft({ ...draft, system, enabled: system ? draft.enabled : false }); save.reset(); }} /></div>
        <div className="flex items-center justify-between gap-5 py-5"><div><label htmlFor="skill-enabled" className="text-sm font-medium">{t("settings.skillSystemSettings.enableAutomaticInclusion")}</label><p className="mt-1.5 text-xs text-muted-foreground">{t("settings.skillSystemSettings.whenDisabledTheNextTurnWillNoLongerReceive")}</p></div><Switch id="skill-enabled" checked={draft.enabled} disabled={!canManage || !draft.system || save.isPending} onCheckedChange={(enabled) => { setDraft({ ...draft, enabled }); save.reset(); }} /></div>
        <dl className="grid grid-cols-[8rem_minmax(0,1fr)] gap-3 py-5 text-xs"><dt className="text-muted-foreground">{t("settings.skillSystemSettings.previewVersion")}</dt><dd>{t("skill.lifecycle.currentContent")}</dd><dt className="text-muted-foreground">{t("settings.skillSystemSettings.newTurnsUse")}</dt><dd>{t("settings.skillSystemSettings.theLatestReleaseResolvedAtStartup")}</dd><dt className="text-muted-foreground">{t("settings.skillSystemSettings.automaticallyIncluded")}</dt><dd>{t("settings.skillSystemSettings.skillNamePurposeAndUsageConditions")}</dd><dt className="text-muted-foreground">{t("settings.skillSystemSettings.completeContent")}</dt><dd>{t("settings.skillSystemSettings.readPublishedFilesOnDemandThroughReadOnlyTools")}</dd></dl>
      </div>
      <section className="py-5"><div className="flex items-center justify-between gap-4"><h3 className="text-xs font-semibold">{t("settings.skillSystemSettings.usageRulesPreview")}</h3><Button variant="link" className="text-xs" onClick={onViewFiles}>{t("settings.skillSystemSettings.viewSkillMd")}<ArrowRight size={12} /></Button></div><div className="mt-3 rounded-lg bg-muted p-4 text-xs leading-7"><p className="font-semibold">{displayName}</p><p className="mt-1 whitespace-pre-wrap break-words">{description || t("skill.lifecycle.noDescription")}</p><p className="mt-3">{t("skill.lifecycle.systemUse")}</p></div><p className="mt-2 text-2xs leading-5 text-muted-foreground">{t("skill.lifecycle.previewHint")}</p></section>
      <footer className="flex flex-wrap items-center justify-between gap-3 border-t border-border py-4"><p role="status" className="text-xs text-muted-foreground">{dirty ? t("settings.skillSystemSettings.unsavedChanges") : t("settings.modelSettings.noChanges")}</p><div className="flex gap-2"><Button variant="ghost" disabled={!canManage || !dirty || save.isPending} onClick={() => { setDraft({ system: current.data.system, enabled: current.data.enabled, baseRevision: current.data.revision }); setLatest(null); save.reset(); }}>{t("settings.skillSystemSettings.revoke")}</Button><SaveButton type="button" pending={save.isPending} disabled={!canManage || !dirty || conflict} onClick={() => save.mutate(draft)}>{t("settings.skillSystemSettings.saveSystemSettings")}</SaveButton></div></footer>
      {save.isError && <div role="alert" className="mt-3 space-y-3 rounded-lg border border-destructive p-4 text-sm text-destructive"><p>{conflict ? t("settings.skillSystemSettings.configurationChangedElsewhereYourDraftRemainsLoadTheLatest") : t("settings.skillSystemSettings.savingFailedYourDraftRemainsTryAgainLater")}</p>{conflict && <Button variant="outline" disabled={refresh.isPending} onClick={() => refresh.mutate()}>{refresh.isPending ? t("settings.skillSystemSettings.loading") : t("settings.skillSystemSettings.loadLatestConfiguration")}</Button>}</div>}
      {refresh.isError && <p role="alert" className="mt-3 text-sm text-destructive">{t("settings.skillSystemSettings.unableToLoadLatestConfigurationYourDraftRemains")}</p>}
      {latest && <div className="mt-4 space-y-3 rounded-lg border border-border p-4 text-xs"><p className="font-semibold">{t("catalog.sentences.skill_system_settings.latest73", { value0: String(latest.revision) })}</p><p>{t("catalog.sentences.skill_system_settings.system74", { value0: latest.system ? t("settings.skillSystemSettings.yes") : t("settings.skillSystemSettings.no"), value1: latest.enabled ? t("settings.skillSystemSettings.enable") : t("settings.skillSystemSettings.disable") })}</p><Button variant="outline" onClick={() => { setDraft({ ...draft, baseRevision: latest.revision }); client.setQueryData(queryKey, latest); setLatest(null); save.reset(); }}>{t("settings.skillSystemSettings.keepDraftAndUseLatestRevision")}</Button></div>}
    </section>
    <aside className="min-w-0 text-xs leading-6 text-muted-foreground"><h3 className="font-semibold text-foreground">{t("settings.skillSystemSettings.maintainedByPlatformAdministratorsVisibleToMembers")}</h3><p className="mt-3">{t("settings.skillSystemSettings.platformAdministratorsManageTheSystemDesignationAndEnablement")}</p><div className="my-5 border-t border-border" /><h3 className="font-semibold text-foreground">{t("settings.skillSystemSettings.changesApplyFromTheNextTurn")}</h3><p className="mt-3">{t("skill.lifecycle.nextTurns")}</p></aside>
  </div>;
}
