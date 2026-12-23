import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { copyTextOrThrow } from "../lib/clipboard";
import { PageFormField, PageFormGrid } from "./product/page";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { useI18n } from "./use-i18n";
import { useSettingsDraftGuard } from "./settings-draft-guard";
import { activeEdition } from "../edition";
import { inviteWorkspaceMember, type WorkspaceRole } from "../lib/workspace-access";

export function WorkspaceMemberInvitation({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return <div className="flex justify-end"><Button variant="outline" onClick={() => setOpen(true)}>{t("workspaceSettings.invite")}</Button>{open && <InvitationEditor workspaceId={workspaceId} onClose={() => setOpen(false)} />}</div>;
}

function deriveLegacyWorkspaceRole(roleIds: string[]): WorkspaceRole {
  if (roleIds.includes("sys:workspace:workspace_admin")) return "workspace_admin";
  if (roleIds.length === 1 && roleIds[0] === "sys:workspace:workspace_viewer") return "workspace_viewer";
  return "workspace_member";
}

function InvitationEditor({ workspaceId, onClose }: { workspaceId: string; onClose: () => void }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<WorkspaceRole>("workspace_member");
  const [roleIds, setRoleIds] = useState<string[]>(["sys:workspace:workspace_member"]);
  const [link, setLink] = useState("");
  const [copyError, setCopyError] = useState(false);
  const customRbac = activeEdition().capabilities.customRbac;
  const shouldPassRoleIds = customRbac && !(roleIds.length === 1 && roleIds[0] === `sys:workspace:${role}`);
  const invite = useMutation({
    mutationFn: () => shouldPassRoleIds
      ? inviteWorkspaceMember(workspaceId, email.trim(), role, roleIds)
      : inviteWorkspaceMember(workspaceId, email.trim(), role),
    onSuccess: result => { setLink(new URL(`/invite/${encodeURIComponent(result.token)}`, window.location.origin).href); void client.invalidateQueries({ queryKey: ["workspace-access", workspaceId] }); },
  });
  const copy = useMutation({ mutationFn: () => copyTextOrThrow(link), onSuccess: () => setCopyError(false), onError: () => setCopyError(true) });
  const guard = useSettingsDraftGuard(Boolean(email) && !link, invite.isPending, onClose);
  const options = [{ value: "workspace_member", label: t("settings.workspaceMembersSettingsPage.member") }, { value: "workspace_viewer", label: t("settings.workspaceMembersSettingsPage.readOnly") }, { value: "workspace_admin", label: t("settings.workspaceMembersSettingsPage.administrator") }];
  return <><Dialog open title={t("workspaceSettings.invite")} onClose={guard.requestClose} footer={<><Button variant="outline" disabled={invite.isPending} onClick={guard.requestClose}>{t("workspaceSettings.cancel")}</Button>{link ? <Button disabled={copy.isPending} onClick={() => copy.mutate()}>{t("workspaceSettings.copyInvite")}</Button> : <Button type="submit" form="workspace-invitation" disabled={!email.trim() || invite.isPending}>{t("workspaceSettings.createInvite")}</Button>}</>}>
    {link ? <PageFormField label={t("workspaceSettings.inviteLink")} hint={t("workspaceSettings.inviteHint")}><Input readOnly aria-label={t("workspaceSettings.inviteLink")} value={link} />{copy.isSuccess && <p role="status" className="text-xs text-success">{t("workspaceSettings.inviteCopied")}</p>}{copyError && <p role="alert" className="text-xs text-destructive">{t("workspaceSettings.copyFailed")}</p>}</PageFormField> : <form id="workspace-invitation" onSubmit={event => { event.preventDefault(); if (email.trim() && !invite.isPending) invite.mutate(); }}><PageFormGrid>
      <PageFormField htmlFor="invitation-email" label={t("account.email")}><Input id="invitation-email" type="email" required autoComplete="email" maxLength={320} disabled={invite.isPending} value={email} onChange={event => setEmail(event.target.value)} /></PageFormField>
      {customRbac ? (activeEdition().renderInvitationRolesField({ workspaceId, value: roleIds, disabled: invite.isPending, onChange: (nextIds) => { setRoleIds(nextIds); setRole(deriveLegacyWorkspaceRole(nextIds)); } })) : <PageFormField label={t("settings.workspaceMembersSettingsPage.workspaceRole")}><SelectControl ariaLabel={t("settings.workspaceMembersSettingsPage.workspaceRole")} placeholder={t("settings.workspaceMembersSettingsPage.selectRole")} value={role} options={options} onChange={value => setRole(value as WorkspaceRole)} disabled={invite.isPending} /></PageFormField>}
    </PageFormGrid>{invite.isError && <p role="alert" className="mt-3 text-xs text-destructive">{t("workspaceSettings.saveFailed")}</p>}</form>}
  </Dialog>{guard.confirmation}</>;
}
