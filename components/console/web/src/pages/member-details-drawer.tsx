import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { MemberAccountActions } from "./member-account-actions";
import { Link } from "react-router-dom";
import { useState, type RefObject } from "react";
import { useMutation } from "@tanstack/react-query";
import { Trash2, X } from "lucide-react";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import { Dialog } from "../components/ui/dialog";
import { Drawer, DrawerClose, DrawerContent, DrawerDescription, DrawerTitle } from "../components/ui/drawer";
import { SelectControl } from "../components/ui/select";
import { ResourceActionButton } from "../components/resource-actions";
import { setPlatformUserRole } from "../lib/http-api";
import { formatWorkspaceName } from "../lib/workspace-name";
import type { PlatformUser } from "../lib/types";
import { removeWorkspaceMember, updateWorkspaceMember, type WorkspaceMember, type WorkspaceRole } from "../lib/workspace-access";

export const memberRoleLabels: (t: Translator) => Record<WorkspaceRole, string> = (t: Translator) => ({ workspace_admin: t("settings.memberDetailsDrawer.administrator"), workspace_member: t("settings.memberDetailsDrawer.member"), workspace_viewer: t("settings.memberDetailsDrawer.readOnly") });
export const platformRoleLabels = (t: Translator): Record<PlatformUser["platformRole"], string> => ({ admin: t("settings.console.platformAdmin"), operations: t("settings.console.platformOperations"), member: t("settings.console.platformMember") });
export const memberStatusLabels: (t: Translator) => Record<PlatformUser["status"], string> = (t: Translator) => ({ active: t("settings.memberDetailsDrawer.active"), suspended: t("settings.memberDetailsDrawer.disabled"), deactivated: t("settings.memberDetailsDrawer.disabled") });
const workspaceRoles = (t: Translator) => (Object.entries(memberRoleLabels(t)).map(([value, label]) => ({ value, label })));
const platformRoles = (t: Translator) => Object.entries(platformRoleLabels(t)).map(([value, label]) => ({ value, label }));

export function MemberWorkspaceMemberships({ memberships, workspaceId, detailed = false }: { memberships: PlatformUser["workspaceMemberships"]; workspaceId: string; detailed?: boolean }) {
  const { t } = useI18n();
  const roles: Record<WorkspaceRole, string> = { workspace_admin: t("settings.console.workspaceAdmin"), workspace_member: t("settings.console.workspaceMember"), workspace_viewer: t("settings.console.workspaceViewer") };
  if (!memberships.length) return <span className="text-xs text-muted-foreground">{t("settings.memberDetailsDrawer.noWorkspaceMemberships")}</span>;
  return <ul role="list" data-slot="member-workspace-memberships" className={detailed ? "grid min-w-0 gap-3" : "flex min-w-0 flex-wrap items-start gap-2"}>
    {memberships.map(membership => {
      const name = formatWorkspaceName(t, membership.workspaceName, membership.workspacePublic);
      const label = `${name || t("settings.console.workspaceNameUnavailable")} / ${roles[membership.role]}`;
      return <li key={membership.workspaceId} className="min-w-0 max-w-full text-xs">
        <Link aria-label={`${label} (${membership.workspaceId})`} className="inline-block max-w-full rounded-full align-top outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-console-focus" to={`/w/${encodeURIComponent(workspaceId)}/settings?section=platform-workspace-members&targetWorkspace=${encodeURIComponent(membership.workspaceId)}`}>
          <Badge className="max-w-full whitespace-normal py-1 font-normal leading-5"><span className="min-w-0 break-all">{label}</span></Badge>
        </Link>
        {(detailed || !name) && <p className="mt-1 break-all whitespace-normal font-mono text-3xs text-muted-foreground">{membership.workspaceId}</p>}
      </li>;
    })}
  </ul>;
}

export type MemberEntry = Pick<WorkspaceMember, "userId" | "email" | "displayName" | "status"> & { member?: WorkspaceMember; platform?: PlatformUser };

export function MemberDetailsDrawer({ entry, workspaceId, currentUserId, showPlatform, platformReadable, onRefresh, onClose, triggerRef, fallbackRef }: {
  entry: MemberEntry;
  workspaceId: string;
  currentUserId: string;
  showPlatform: boolean;
  platformReadable: boolean;
  onRefresh: () => Promise<void>;
  onClose: () => void;
  triggerRef: RefObject<HTMLButtonElement | null>;
  fallbackRef: RefObject<HTMLButtonElement | null>;
}) { const { locale, t, formatError } = useI18n();
  const [confirmRemove, setConfirmRemove] = useState(false);
  const [accountBusy, setAccountBusy] = useState(false);
  const [feedback, setFeedback] = useState("");
  const saved = async () => { await onRefresh(); setFeedback(t("settings.memberDetailsDrawer.saved")); };
  const update = useMutation({ mutationFn: (role: WorkspaceRole) => updateWorkspaceMember(workspaceId, entry.userId, role), onSuccess: saved });
  const role = useMutation({ mutationFn: (value: PlatformUser["platformRole"]) => setPlatformUserRole(entry.userId, value), onSuccess: saved });
  const remove = useMutation({ mutationFn: () => removeWorkspaceMember(workspaceId, entry.userId), onSuccess: async () => { await onRefresh(); onClose(); } });
  const pending = accountBusy || update.isPending || role.isPending || remove.isPending;
  const self = entry.userId === currentUserId;
  const platform = platformReadable ? entry.platform : undefined;
  const error = update.error ?? role.error;
  const beginChange = () => { setFeedback(""); update.reset(); role.reset(); };

  return <Drawer open onOpenChange={(open) => { if (!open && !pending && !confirmRemove) onClose(); }}>
    <DrawerContent className="flex flex-col" data-slot="member-details-drawer" onCloseAutoFocus={(event) => { event.preventDefault(); const target = triggerRef.current?.isConnected ? triggerRef.current : fallbackRef.current; target?.focus(); }} onEscapeKeyDown={(event) => { if (pending || confirmRemove) event.preventDefault(); }} onPointerDownOutside={(event) => { if (pending || confirmRemove) event.preventDefault(); }}>
      <header className="flex shrink-0 items-start justify-between gap-4 border-b border-border-soft px-5 py-4">
        <div><DrawerTitle className="text-base font-semibold">{t("settings.memberDetailsDrawer.memberDetails")}</DrawerTitle><DrawerDescription className="mt-1 text-xs leading-5 text-muted-foreground">{t("settings.memberDetailsDrawer.viewMemberIdentityRolesAndWorkspaceMemberships")}</DrawerDescription></div>
        <DrawerClose asChild><Button size="icon" variant="ghost" aria-label={t("settings.memberDetailsDrawer.closeMemberDetails")} disabled={pending}><X size={17} /></Button></DrawerClose>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto p-5">
        <h3 className="break-all text-lg font-semibold">{entry.displayName}{self && <span className="ml-2 text-xs font-normal text-muted-foreground">{t("settings.memberDetailsDrawer.you")}</span>}</h3>
        <p className="mt-1 break-all text-sm text-muted-foreground">{entry.email}</p>
        <dl className="mt-5 grid gap-3 text-sm">
          <div className="grid grid-cols-[5rem_minmax(0,1fr)] gap-3"><dt className="text-muted-foreground">{t("settings.memberDetailsDrawer.memberId")}</dt><dd className="break-all font-mono text-xs leading-5">{entry.userId}</dd></div>
          <div className="grid grid-cols-[5rem_minmax(0,1fr)] gap-3"><dt className="text-muted-foreground">{t("settings.memberDetailsDrawer.accountStatus")}</dt><dd>{memberStatusLabels(t)[entry.status]}</dd></div>
        </dl>
        {showPlatform && <section className="mt-6 grid gap-4 border-t border-border-soft pt-5" aria-label={t("settings.memberDetailsDrawer.platformPermissions")}>
          <h3 className="text-sm font-semibold">{t("settings.memberDetailsDrawer.platformPermissions")}</h3>
          {platform ? <>
            <label className="grid gap-2 text-xs font-semibold">{t("settings.memberDetailsDrawer.platformRole")}<SelectControl ariaLabel={t("settings.memberDetailsDrawer.setSPlatformRole", { value0: entry.email })} value={platform.platformRole} placeholder={t("settings.memberDetailsDrawer.platformRole")} options={platformRoles(t)} disabled={self || pending} triggerClassName="w-full" onChange={(value) => { beginChange(); role.mutate(value as PlatformUser["platformRole"]); }} /></label>
            <p className="text-xs leading-5 text-muted-foreground">{t("settings.memberDetailsDrawer.platformRolesApplyToAllWorkspacesOperationsProvidesPlatform")}{self && t("settings.memberDetailsDrawer.youCannotChangeYourOwnPlatformRoleOrAccount")}</p>
          </> : <p className="text-sm text-muted-foreground">{t("settings.memberDetailsDrawer.platformInformationIsUnavailablePlatformRolesAndAccountStatus")}</p>}
        </section>}
        {!showPlatform && <section className="mt-6 grid gap-4 border-t border-border-soft pt-5" aria-label={t("settings.memberDetailsDrawer.currentWorkspacePermissions")}>
          <div><h3 className="text-sm font-semibold">{t("settings.memberDetailsDrawer.currentWorkspace")}</h3><p className="mt-1 break-all font-mono text-xs text-muted-foreground">{workspaceId}</p></div>
          {entry.member ? <>
            <label className="grid gap-2 text-xs font-semibold">{t("settings.memberDetailsDrawer.workspaceRole")}<SelectControl ariaLabel={t("settings.memberDetailsDrawer.setSRole", { value0: entry.email })} value={entry.member.role} placeholder={t("settings.memberDetailsDrawer.selectRole")} options={workspaceRoles(t)} disabled={self || pending} triggerClassName="w-full" onChange={(value) => { beginChange(); update.mutate(value as WorkspaceRole); }} /></label>
            <p className="text-xs text-muted-foreground">{t("catalog.sentences.member_details_drawer.joined63", { value0: new Date(entry.member.joinedAt).toLocaleDateString(locale) })}</p>
            <div><ResourceActionButton aria-label={t("settings.memberDetailsDrawer.remove", { value0: entry.email })} disabled={self || pending} onClick={() => { remove.reset(); setConfirmRemove(true); }}><Trash2 size={14} />{t("settings.memberDetailsDrawer.removeFromCurrentWorkspace")}</ResourceActionButton></div>
          </> : <p className="text-sm text-muted-foreground">{t("settings.memberDetailsDrawer.notAMemberOfThisWorkspace")}</p>}
        </section>}
        {platform && <section className="mt-6 border-t border-border-soft pt-5" aria-label={t("settings.memberDetailsDrawer.workspaceMemberships")}>
          <h3 className="text-sm font-semibold">{t("catalog.sentences.member_details_drawer.workspace64", { value0: platform.workspaceMemberships.length })}</h3>
          <div className="mt-3"><MemberWorkspaceMemberships memberships={platform.workspaceMemberships} workspaceId={workspaceId} detailed /></div>
        </section>}
        {error && <p className="mt-4 text-sm text-destructive" role="alert">{t("catalog.sentences.member_details_drawer.operation65", { value0: formatError(error) })}</p>}
        {(pending || feedback) && <p className="mt-4 text-sm text-muted-foreground" role="status">{pending ? t("settings.memberDetailsDrawer.saving") : feedback}</p>}
      </div>
      {showPlatform && platform && <MemberAccountActions entry={entry} currentUserId={currentUserId} onRefresh={onRefresh} onDeleted={onClose} layout="detail" disabled={confirmRemove || update.isPending || role.isPending || remove.isPending} onBusyChange={setAccountBusy} fallbackFocusRef={fallbackRef} />}
      <Dialog open={confirmRemove} layer="nested" title={t("settings.memberDetailsDrawer.removeMember")} closeDisabled={remove.isPending} busy={remove.isPending} onClose={() => setConfirmRemove(false)} footer={<><Button variant="outline" disabled={remove.isPending} onClick={() => setConfirmRemove(false)}>{t("settings.memberDetailsDrawer.cancel")}</Button><Button variant="outline" disabled={remove.isPending} onClick={() => remove.mutate()}>{remove.isPending ? t("settings.memberDetailsDrawer.removing") : t("settings.memberDetailsDrawer.removeMember")}</Button></>}>
        <div className="grid gap-3"><p className="text-sm leading-6 text-muted-foreground">{t("settings.memberDetailsDrawer.removingThisMemberRevokesAccessToThisWorkspaceOnly")}</p><p className="break-all text-sm font-semibold">{entry.displayName} · {entry.email}</p><p className="break-all font-mono text-xs text-muted-foreground">{entry.userId}</p>{remove.isError && <p role="alert" className="text-sm text-destructive">{t("catalog.sentences.member_details_drawer.operation66", { value0: formatError(remove.error) })}</p>}</div>
      </Dialog>
    </DrawerContent>
  </Drawer>;
}
