import { useId, useRef, useState, type RefObject } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { PageFormField, PageFormGrid } from "../components/product/page";
import { useSettingsDraftGuard } from "../components/settings-draft-guard";
import { AlertDialog } from "../components/ui/alert-dialog";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { SaveButton } from "../components/ui/save-button";
import { Textarea } from "../components/ui/textarea";
import { useI18n } from "../components/use-i18n";
import { HTTPClientError } from "../lib/http-error";
import { useSettingsMutation } from "../lib/settings-mutation";
import { getWorkspaceSettings, updateWorkspaceSettings, type WorkspaceMetadata } from "../lib/workspace-settings-api";
import { formatWorkspaceName } from "../lib/workspace-name";

export function WorkspaceRename({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const load = useMutation({
    mutationFn: () => getWorkspaceSettings(workspaceId),
    onSuccess: workspace => {
      if (workspace.status === "active") setOpen(true);
      else void client.invalidateQueries({ queryKey: ["admin", "workspaces"] });
    },
  });

  return <div className="flex items-center gap-2">
    {load.isError && <span role="alert" className="text-xs text-destructive">{t("workspaceSettings.loadFailed")}</span>}
    <Button ref={trigger} variant="outline" size="sm" disabled={load.isPending} aria-busy={load.isPending} onClick={() => load.mutate()}>{t("workspaceSettings.rename")}</Button>
    {load.data?.status === "active" && <WorkspaceBasicSettingsForm key={load.data.revision} workspace={load.data} rename={{ open, onClose: () => setOpen(false), trigger }} />}
  </div>;
}

type RenameDialog = { open: boolean; onClose: () => void; trigger: RefObject<HTMLButtonElement | null> };

function workspaceDraft(workspace: WorkspaceMetadata) {
  return { name: null as string | null, description: workspace.description ?? "", revision: workspace.revision };
}

export function WorkspaceBasicSettingsForm({ workspace, rename }: { workspace: WorkspaceMetadata; rename?: RenameDialog }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const id = useId();
  const [draft, setDraft] = useState(() => workspaceDraft(workspace));
  const [snapshot, setSnapshot] = useState(workspace);
  const [confirmRefresh, setConfirmRefresh] = useState(false);
  const baseline = rename ? snapshot : workspace;
  const baselineDisplayName = formatWorkspaceName(t, baseline.name, baseline.public);
  const nameValue = draft.name ?? baselineDisplayName;
  const trimmedInput = nameValue.trim();
  const nameDirty = draft.name !== null && draft.name !== baselineDisplayName;
  const dirty = nameDirty || draft.description !== (baseline.description ?? "");
  const submittedName = trimmedInput === baselineDisplayName ? baseline.name.trim() : trimmedInput;
  const applySnapshot = (value: WorkspaceMetadata) => {
    client.setQueryData(["workspace-settings", value.id], value);
    setSnapshot(value);
    setDraft(workspaceDraft(value));
  };
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () => updateWorkspaceSettings({ workspaceId: workspace.id, name: submittedName, description: draft.description.trim(), expectedRevision: draft.revision }),
    onSuccess: async value => {
      applySnapshot(value);
      await Promise.all([
        client.invalidateQueries({ queryKey: ["auth", "me"] }),
        client.invalidateQueries({ queryKey: ["admin", "workspaces"] }),
      ]);
      rename?.onClose();
    },
  });
  const refresh = useMutation({
    mutationFn: () => getWorkspaceSettings(workspace.id),
    onSuccess: value => {
      applySnapshot(value);
      save.reset();
    },
  });
  const busy = save.isPending || refresh.isPending;
  const conflict = save.error instanceof HTTPClientError && save.error.status === 409;
  const readOnly = !!rename && snapshot.status !== "active";
  const disabled = !dirty || !trimmedInput || busy || conflict || readOnly;
  const guard = useSettingsDraftGuard((rename?.open ?? true) && dirty, busy, () => {
    setDraft(workspaceDraft(baseline));
    save.reset();
    refresh.reset();
    rename?.onClose();
  });
  const form = <form className="grid gap-5" onSubmit={event => { event.preventDefault(); if (!disabled) save.mutate(); }}>
    <PageFormGrid>
      <PageFormField label={t("workspaceSettings.name")} htmlFor={`${id}-name`}><Input id={`${id}-name`} value={nameValue} maxLength={120} disabled={busy} readOnly={readOnly} onChange={event => setDraft({ ...draft, name: event.target.value })} /></PageFormField>
      {!rename && <PageFormField label={t("workspaceSettings.description")} htmlFor={`${id}-description`}><Textarea id={`${id}-description`} value={draft.description} maxLength={4000} disabled={busy} onChange={event => setDraft({ ...draft, description: event.target.value })} /></PageFormField>}
    </PageFormGrid>
    {save.isError && <p role="alert" className="text-xs text-destructive">{t(conflict ? "workspaceSettings.changed" : "workspaceSettings.saveFailed")}</p>}
    {refresh.isError && <p role="alert" className="text-xs text-destructive">{t("workspaceSettings.refreshFailed")}</p>}
    <div className="flex justify-end gap-3">
      {rename && <Button type="button" variant="outline" disabled={busy} onClick={guard.requestClose}>{t("common.cancel")}</Button>}
      {conflict && <Button type="button" variant="outline" disabled={busy} onClick={() => setConfirmRefresh(true)}>{t("workspaceSettings.refresh")}</Button>}
      <SaveButton pending={save.isPending} disabled={disabled} />
    </div>
    <AlertDialog open={confirmRefresh} title={t("workspaceSettings.refreshConfirmTitle")} description={t("workspaceSettings.refreshConfirmDescription")} cancelLabel={t("common.cancel")} actionLabel={t("workspaceSettings.refresh")} onCancel={() => setConfirmRefresh(false)} onAction={() => { setConfirmRefresh(false); refresh.mutate(); }} />
  </form>;

  if (!rename) return form;
  return <>
    <Dialog open={rename.open} title={t("workspaceSettings.rename")} busy={busy} closeDisabled={busy} fallbackFocusRef={rename.trigger} onClose={guard.requestClose}>{form}</Dialog>
    {guard.confirmation}
  </>;
}
