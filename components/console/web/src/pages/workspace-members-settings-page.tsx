import { LocalizedError } from "../lib/i18n-errors";
import { copyTextOrThrow } from "../lib/clipboard";
import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Eye, Plus, Search, Trash2, UserRound } from "lucide-react";
import { MemberAccountActions } from "./member-account-actions";
import { MemberDetailsDrawer, MemberWorkspaceMemberships, memberRoleLabels, memberStatusLabels, platformRoleLabels, type MemberEntry } from "./member-details-drawer";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { ResourceActionButton, ResourceActions } from "../components/resource-actions";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { listPlatformUsers } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { activeEdition } from "../edition";
import { hasAnyPlatformPermission, hasPlatformPermission, hasWorkspacePermission } from "../lib/permissions";
import { addExistingWorkspaceMember, createPlatformAccount, getWorkspaceAccess, listWorkspaceCandidates, revokeWorkspaceInvitation, type CreatedPlatformAccount, type WorkspaceRole } from "../lib/workspace-access";

type Scope = "platform" | "workspace";
const workspaceRoles = (t: Translator) => ([
  { value: "workspace_admin", label: t("settings.workspaceMembersSettingsPage.administrator") },
  { value: "workspace_member", label: t("settings.workspaceMembersSettingsPage.member") },
  { value: "workspace_viewer", label: t("settings.workspaceMembersSettingsPage.readOnly") },
]);
const statusOptions = (t: Translator) => ([
  { value: "all", label: t("settings.workspaceMembersSettingsPage.allStatuses") },
  { value: "active", label: t("settings.workspaceMembersSettingsPage.enabled") },
  { value: "disabled", label: t("settings.workspaceMembersSettingsPage.disabled") },
]);
const draftCopy = (t: Translator) => ({ title: t("settings.workspaceMembersSettingsPage.discardMemberChanges"), description: t("settings.workspaceMembersSettingsPage.leavingClearsUnsavedMemberSettingsAndTheInitialPassword"), leaveLabel: t("settings.workspaceMembersSettingsPage.discardAndLeave") });

/** scope 决定数据与操作权限边界：platform 管账号，workspace 只管当前成员关系。 */
export function WorkspaceMembersSettingsPage({ workspaceId, currentUserId, scope, includePlatformUsers, embedded = false }: { workspaceId: string; currentUserId: string; scope?: Scope; includePlatformUsers?: boolean; embedded?: boolean }) { const { locale, t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const [selection, setSelection] = useState<{ workspaceId: string; userId: string } | null>(null);
  const [addOpen, setAddOpen] = useState(false);
  const [discard, setDiscard] = useState<"account" | "add" | null>(null);
  const [accountOpen, setAccountOpen] = useState(false);
  const [accountEmail, setAccountEmail] = useState("");
  const [accountName, setAccountName] = useState("");
  const [accountRole, setAccountRole] = useState<CreatedPlatformAccount["user"]["platformRole"]>("member");
  const [accountPassword, setAccountPassword] = useState("");
  const [accountPending, setAccountPending] = useState(false);
  const [accountError, setAccountError] = useState<unknown>("");
  const accountSubmitting = useRef(false);
  const [copyStatus, setCopyStatus] = useState<unknown>("");
  const [created, setCreated] = useState<CreatedPlatformAccount | null>(null);
  const [candidateId, setCandidateId] = useState("");
  const [candidateRole, setCandidateRole] = useState<WorkspaceRole>("workspace_member");
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("all");
  const createTriggerRef = useRef<HTMLButtonElement>(null);
  const memberTriggerRef = useRef<HTMLButtonElement | null>(null);
  const platform = (scope ?? (includePlatformUsers ? "platform" : "workspace")) === "platform";
  const access = useQuery({ queryKey: ["workspace-access", workspaceId], queryFn: () => getWorkspaceAccess(workspaceId), enabled: !platform, retry: false });
  const users = useQuery({ queryKey: ["admin", "platform-users"], queryFn: listPlatformUsers, enabled: platform, retry: false });
  const identity = useCurrentIdentity();
  const canGovernTeam = hasAnyPlatformPermission(identity.data, ["platform.users:read", "platform.users:manage"]);
  const canMutateMembers = platform ? hasPlatformPermission(identity.data, "platform.users:manage") : hasWorkspacePermission(identity.data, workspaceId, "workspace.members:manage");
  const candidatesQuery = useQuery({ queryKey: ["workspace-candidates", workspaceId], queryFn: () => listWorkspaceCandidates(workspaceId), enabled: !platform, retry: false });
  const refresh = async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["workspace-access", workspaceId] }),
      queryClient.invalidateQueries({ queryKey: ["admin", "platform-users"] }),
      queryClient.invalidateQueries({ queryKey: ["workspace-candidates", workspaceId] }),
      queryClient.invalidateQueries({ queryKey: ["auth", "me"] }),
    ]);
  };
  const add = useMutation({
    mutationFn: () => addExistingWorkspaceMember(workspaceId, candidateId, candidateRole),
    onSuccess: async () => { await refresh(); setAddOpen(false); setCandidateId(""); setCandidateRole("workspace_member"); },
  });
  const submitAccount = async () => {
    if (accountSubmitting.current) return;
    accountSubmitting.current = true;
    setAccountPending(true);
    setAccountError("");
    try {
      const result = await createPlatformAccount(accountEmail.trim(), accountName.trim(), accountRole, accountPassword);
      setCreated(result);
      await refresh();
    } catch (cause) { setAccountError(cause); }
    finally { accountSubmitting.current = false; setAccountPending(false); }
  };
  useSettingsDraftNavigation((accountOpen && (Boolean(created) || Boolean(accountEmail || accountName) || accountRole !== "member")) || (addOpen && (Boolean(candidateId) || candidateRole !== "workspace_member")), accountPending || add.isPending, draftCopy(t));
  const closeAccount = () => { setAccountOpen(false); setCreated(null); setAccountPassword(""); setCopyStatus(""); setAccountError(""); setAccountEmail(""); setAccountName(""); setAccountRole("member"); };
  const requestCloseAccount = () => { if (accountPending) return; if (created || accountEmail || accountName || accountRole !== "member") setDiscard("account"); else closeAccount(); };
  const closeAdd = () => { setAddOpen(false); setCandidateId(""); setCandidateRole("workspace_member"); };
  const requestCloseAdd = () => { if (add.isPending) return; if (candidateId || candidateRole !== "workspace_member") setDiscard("add"); else closeAdd(); };
  const copyAccount = async () => {
    try { await copyTextOrThrow(t("settings.workspaceMembersSettingsPage.accountInitialPassword", { value0: accountEmail.trim(), value1: accountPassword })); setCopyStatus(new LocalizedError("settings.workspaceMembersSettingsPage.loginDetailsCopied")); }
    catch { setCopyStatus(new LocalizedError("settings.workspaceMembersSettingsPage.copyingFailedCopyLoginDetailsManually")); }
  };
  const revoke = useMutation({ mutationFn: (id: string) => revokeWorkspaceInvitation(workspaceId, id), onSuccess: refresh });

  // 旧数据可能含机器身份；平台目录与 Workspace 列表都不能把它算作人类成员。
  const excludedIds = new Set([...(users.data ?? []), ...(access.data?.members ?? [])].filter((person) => person.kind === "service").map((person) => person.userId));
  const entries = new Map<string, MemberEntry>();
  if (platform) {
    for (const person of users.data ?? []) if (!excludedIds.has(person.userId)) entries.set(person.userId, { ...person, platform: person });
  } else {
    for (const member of access.data?.members ?? []) {
      if (excludedIds.has(member.userId)) continue;
      const person = users.data?.find((item) => item.userId === member.userId);
      entries.set(member.userId, { ...member, status: person?.status ?? member.status, member, platform: person });
    }
  }
  const allEntries = [...entries.values()];
  const normalizedSearch = search.trim().toLocaleLowerCase();
  const visible = allEntries.filter((entry) =>
    (status === "all" || (status === "active" ? entry.status === "active" : entry.status !== "active")) &&
    `${entry.displayName} ${entry.email} ${entry.userId}`.toLocaleLowerCase().includes(normalizedSearch));
  const candidates = (candidatesQuery.data ?? []).filter((person) => person.kind !== "service" && person.status === "active" && !entries.has(person.userId));
  const selected = selection?.workspaceId === workspaceId ? entries.get(selection.userId) : undefined;
  const dataReady = platform ? users.isSuccess : access.isSuccess;
  const dataError = platform ? users.isError : access.isError;

  return <section data-slot="workspace-members-settings" aria-label={platform ? t("settings.workspaceMembersSettingsPage.platformMemberManagement") : t("settings.workspaceMembersSettingsPage.workspaceMemberManagement")} className="@container min-w-0">
    <header data-slot="members-toolbar" className="mb-5 flex flex-wrap items-end justify-between gap-3">
      {!embedded && <div><h2 className="text-lg font-semibold text-foreground">{platform ? t("settings.workspaceMembersSettingsPage.platformMembers") : t("settings.workspaceMembersSettingsPage.member")}</h2><p className="mt-1.5 text-xs leading-6 text-muted-foreground">{platform ? t("settings.workspaceMembersSettingsPage.managePlatformAccountsRolesAndStatusAndViewWorkspace") : t("settings.workspaceMembersSettingsPage.addExistingPlatformAccountsAndManageAccessRolesIn")}</p></div>}
      {canMutateMembers && <Button className={embedded ? "ml-auto" : undefined} ref={createTriggerRef} type="button" onClick={() => { if (platform) { setAccountError(""); setCreated(null); setAccountPassword(generateInitialPassword()); setAccountOpen(true); } else { add.reset(); setCandidateId(""); setAddOpen(true); } }}><Plus size={14} />{platform ? t("settings.workspaceMembersSettingsPage.createAccount") : t("settings.workspaceMembersSettingsPage.addMember")}</Button>}
    </header>
    {!platform && candidatesQuery.isError && <p role="alert" className="mb-4 text-sm text-destructive">{t("settings.workspaceMembersSettingsPage.unableToLoadPlatformAccountsExistingMembersRemainVisible")}<Button variant="ghost" size="sm" onClick={() => void candidatesQuery.refetch()}>{t("settings.workspaceMembersSettingsPage.retry")}</Button></p>}
    {dataError && <p role="alert" className="py-5 text-sm text-destructive">{t("settings.workspaceMembersSettingsPage.unableToLoad")}{platform ? t("settings.workspaceMembersSettingsPage.platformAccounts") : t("settings.workspaceMembersSettingsPage.workspaceMembers")}。<Button variant="ghost" size="sm" onClick={() => void (platform ? users.refetch() : access.refetch())}>{t("settings.workspaceMembersSettingsPage.retry")}</Button></p>}
    {!dataReady && !dataError && <p role="status" className="py-8 text-center text-sm text-muted-foreground">{t("settings.workspaceMembersSettingsPage.loadingMembers")}</p>}
    {dataReady && <>
      <div className="mb-4 flex flex-wrap items-center gap-2"><div className="relative w-72"><Search aria-hidden="true" size={14} className="pointer-events-none absolute left-3 top-3 text-muted-foreground"/><Input aria-label={t("settings.workspaceMembersSettingsPage.searchMembers")} className="pl-9" placeholder={t("settings.workspaceMembersSettingsPage.searchByNameAccountOrId")} value={search} onChange={(event) => setSearch(event.target.value)} /></div><SelectControl width="auto" ariaLabel={t("settings.workspaceMembersSettingsPage.accountStatusFilter")} value={status} placeholder={t("settings.workspaceMembersSettingsPage.allStatuses")} options={statusOptions(t)} onChange={setStatus} /><span data-slot="member-summary" className="ml-auto text-xs text-muted-foreground">{t("catalog.sentences.workspace_members_settings_page.value78", { value0: allEntries.length, value1: platform ? t("settings.workspaceMembersSettingsPage.platformMembersText") : t("settings.workspaceMembersSettingsPage.workspaceMembers") })}</span></div>
      <Table aria-label={platform ? t("settings.workspaceMembersSettingsPage.platformMemberList") : t("settings.workspaceMembersSettingsPage.workspaceMemberList")} className="w-full min-w-200 table-fixed"><TableHeader><TableRow><TableHead scope="col" className={platform ? "w-1/4" : undefined}>{t("settings.workspaceMembersSettingsPage.memberAccount")}</TableHead><TableHead scope="col" className="w-28 table-cell">{platform ? t("settings.workspaceMembersSettingsPage.platformRole") : t("settings.workspaceMembersSettingsPage.workspaceRole")}</TableHead><TableHead scope="col" className="w-20">{t("settings.workspaceMembersSettingsPage.accountStatus")}</TableHead><TableHead scope="col" className={platform ? undefined : "w-48"}>{platform ? t("settings.console.workspaceMemberships") : t("settings.workspaceMembersSettingsPage.joinedAt")}</TableHead><TableHead scope="col" className="text-right w-40">{t("settings.workspaceMembersSettingsPage.actions")}</TableHead></TableRow></TableHeader><TableBody>{visible.map((entry) => <TableRow data-slot="member-row" data-state={entry.status} key={entry.userId}>
        <TableCell className="min-w-0 py-3"><div className="flex min-w-0 items-center gap-2"><span aria-hidden="true" className="size-8 shrink-0 place-items-center rounded-full bg-muted text-muted-foreground grid"><UserRound size={15} /></span><div className="min-w-0"><Button variant="ghost" size="sm" className="max-w-full justify-start px-0" aria-label={t("settings.workspaceMembersSettingsPage.viewDetails", { value0: entry.email })} onClick={(event) => { memberTriggerRef.current = event.currentTarget; setSelection({ workspaceId, userId: entry.userId }); }}><span className="truncate">{entry.displayName}</span></Button>{entry.userId === currentUserId && <span className="ml-2 text-xs text-muted-foreground">{t("settings.workspaceMembersSettingsPage.you")}</span>}<p className="truncate text-xs text-muted-foreground" title={entry.email}>{entry.email}</p></div></div></TableCell>
        <TableCell className="text-xs table-cell">{platform ? entry.platform ? (activeEdition().renderMemberRolesCell({ scope: "platform", workspaceId, userId: entry.userId, displayName: entry.displayName, roles: entry.platform.platformRoles, fallbackLabel: platformRoleLabels(t)[entry.platform.platformRole], canAssign: hasPlatformPermission(identity.data, "platform.roles:manage"), onUpdated: refresh }) ?? platformRoleLabels(t)[entry.platform.platformRole]) : t("settings.workspaceMembersSettingsPage.unavailable") : entry.member ? (activeEdition().renderMemberRolesCell({ scope: "workspace", workspaceId, userId: entry.userId, displayName: entry.displayName, roles: entry.member.roles, fallbackLabel: memberRoleLabels(t)[entry.member.role], canAssign: hasWorkspacePermission(identity.data, workspaceId, "workspace.members:manage"), onUpdated: refresh }) ?? memberRoleLabels(t)[entry.member.role]) : "—"}</TableCell>
        <TableCell className="text-xs"><span data-slot="member-status" data-state={entry.status} className="rounded-full bg-muted px-2 py-1">{memberStatusLabels(t)[entry.status]}</span></TableCell>
        <TableCell className={platform ? "min-w-0 whitespace-normal py-3" : "max-w-72 whitespace-normal text-xs text-muted-foreground"}>{platform ? <MemberWorkspaceMemberships memberships={entry.platform?.workspaceMemberships ?? []} workspaceId={workspaceId} /> : entry.member ? formatDate(locale, entry.member.joinedAt, t) : "—"}</TableCell>
        <TableCell className="text-right">{platform && canMutateMembers ? <MemberAccountActions entry={entry} currentUserId={currentUserId} onRefresh={refresh} onDeleted={() => setSelection(null)} fallbackFocusRef={createTriggerRef} /> : <TableActions><TableActionButton onClick={(event) => { memberTriggerRef.current = event.currentTarget; setSelection({ workspaceId, userId: entry.userId }); }}><Eye aria-hidden="true" />{t("settings.workspaceMembersSettingsPage.view")}</TableActionButton></TableActions>}</TableCell>
      </TableRow>)}</TableBody></Table>
      {visible.length === 0 && <div className="flex min-h-40 flex-col items-center justify-center gap-3"><UserRound size={22} /><p className="text-sm">{allEntries.length ? t("settings.workspaceMembersSettingsPage.noMatchingMembers") : platform ? t("settings.workspaceMembersSettingsPage.noPlatformAccounts") : t("settings.workspaceMembersSettingsPage.noMembersInThisWorkspace")}</p>{allEntries.length > 0 && <Button variant="outline" size="sm" onClick={() => { setSearch(""); setStatus("all"); }}>{t("settings.workspaceMembersSettingsPage.clearFilters")}</Button>}</div>}
      <p className="mt-5 text-xs leading-6 text-muted-foreground">{platform ? t("settings.workspaceMembersSettingsPage.platformAndWorkspaceRolesAreManagedIndependentlyDisablingAn") : t("settings.workspaceMembersSettingsPage.accountStatusIsManagedByPlatformMemberAdministrationRemoving")}</p>
      {!platform && access.data && access.data.invitations.length > 0 && <section data-slot="pending-invitations" className="mt-6 border-t border-border"><h3 className="py-3 text-sm font-semibold">{t("settings.workspaceMembersSettingsPage.pendingInvitations")}</h3>{access.data.invitations.map((item) => <div data-slot="pending-invitation-row" key={item.id} className="flex flex-wrap items-center justify-between gap-3 border-t border-border py-3"><span className="min-w-0"><strong className="block break-all text-sm">{item.email}</strong><small className="block text-xs text-muted-foreground">{t("catalog.sentences.workspace_members_settings_page.value79", { value0: memberRoleLabels(t)[item.role], value1: formatDate(locale, item.expiresAt, t) })}</small></span><ResourceActions><ResourceActionButton aria-label={t("settings.workspaceMembersSettingsPage.revokeInvitationFor", { value0: item.email })} disabled={revoke.isPending} onClick={() => revoke.mutate(item.id)}><Trash2 size={14} />{t("settings.workspaceMembersSettingsPage.revoke")}</ResourceActionButton></ResourceActions></div>)}{revoke.isError && <p role="alert" className="text-sm text-destructive">{t("catalog.sentences.workspace_members_settings_page.invitation80", { value0: formatError(revoke.error) })}</p>}</section>}
    </>}
    <Dialog open={addOpen} title={t("settings.workspaceMembersSettingsPage.addWorkspaceMember")} busy={add.isPending} closeDisabled={add.isPending} onClose={requestCloseAdd} fallbackFocusRef={createTriggerRef} footer={<><Button variant="outline" disabled={add.isPending} onClick={requestCloseAdd}>{t("settings.workspaceMembersSettingsPage.cancel")}</Button><Button disabled={!candidateId || add.isPending || candidatesQuery.isError} onClick={() => add.mutate()}>{add.isPending ? t("settings.workspaceMembersSettingsPage.adding") : t("settings.workspaceMembersSettingsPage.addMember")}</Button></>}>
      <div className="grid gap-4"><p className="text-sm text-muted-foreground">{t("settings.workspaceMembersSettingsPage.selectAnExistingPlatformAccountAndGrantAccessTo")}</p><label className="grid gap-2 text-xs font-semibold">{t("settings.workspaceMembersSettingsPage.platformAccounts")}<SelectControl ariaLabel={t("settings.workspaceMembersSettingsPage.platformAccounts")} value={candidateId} placeholder={candidatesQuery.isPending ? t("settings.workspaceMembersSettingsPage.loadingPlatformAccounts") : candidates.length === 0 ? t("settings.workspaceMembersSettingsPage.noPlatformAccountsToAdd") : t("settings.workspaceMembersSettingsPage.selectPlatformAccount")} options={candidates.map((person) => ({ value: person.userId, label: `${person.displayName} · ${person.email}` }))} disabled={add.isPending || candidatesQuery.isPending || candidatesQuery.isError || candidates.length === 0} triggerClassName="w-full" onChange={setCandidateId} /></label>{candidatesQuery.isSuccess && candidates.length === 0 && <p className="text-xs text-muted-foreground">{t("settings.workspaceMembersSettingsPage.noEnabledAccountsAvailableToAddCreateOrEnable")}{canGovernTeam && <Link className="ml-1.5 font-medium text-primary underline underline-offset-2" to={`/w/${encodeURIComponent(workspaceId)}/settings?section=platform-members`} onClick={closeAdd}>{t("settings.workspaceMembersSettingsPage.goToPlatformMembers")}</Link>}</p>}<label className="grid gap-2 text-xs font-semibold">{t("settings.workspaceMembersSettingsPage.workspaceRole")}<SelectControl ariaLabel={t("settings.workspaceMembersSettingsPage.workspaceRole")} value={candidateRole} placeholder={t("settings.workspaceMembersSettingsPage.selectRole")} options={workspaceRoles(t)} disabled={add.isPending} triggerClassName="w-full" onChange={(value) => setCandidateRole(value as WorkspaceRole)} /></label>{add.isError && <p role="alert" className="text-sm text-destructive">{t("catalog.sentences.workspace_members_settings_page.adding81", { value0: formatError(add.error) })}</p>}</div>
    </Dialog>
    <Dialog open={accountOpen} title={t("settings.workspaceMembersSettingsPage.createPlatformAccount")} busy={accountPending} closeDisabled={accountPending} onClose={requestCloseAccount} fallbackFocusRef={createTriggerRef} footer={created ? <><Button asChild variant="outline" onClick={closeAccount}><Link to={`/w/${encodeURIComponent(workspaceId)}/settings?section=platform-workspaces`}>{t("settings.workspaceMembersSettingsPage.assignWorkspace")}</Link></Button><Button onClick={closeAccount}>{t("settings.workspaceMembersSettingsPage.done")}</Button></> : <><Button variant="outline" disabled={accountPending} onClick={requestCloseAccount}>{t("settings.workspaceMembersSettingsPage.cancel")}</Button><Button disabled={accountPending || !accountEmail.trim() || !accountName.trim()} onClick={() => void submitAccount()}>{accountPending ? t("settings.workspaceMembersSettingsPage.creating") : t("settings.workspaceMembersSettingsPage.createAccount")}</Button></>}>
      <div className="grid gap-4">{created ? <p role="status" className="text-sm">{t("settings.workspaceMembersSettingsPage.accountCreatedWithoutWorkspaceMembershipSaveTheLoginDetails")}</p> : <><label className="grid gap-2 text-xs font-semibold">{t("settings.workspaceMembersSettingsPage.name")}<Input value={accountName} disabled={accountPending} onChange={(event) => setAccountName(event.target.value)} /></label><label className="grid gap-2 text-xs font-semibold">{t("settings.workspaceMembersSettingsPage.accountEmail")}<Input type="email" value={accountEmail} disabled={accountPending} onChange={(event) => setAccountEmail(event.target.value)} /></label><label className="grid gap-2 text-xs font-semibold">{t("settings.workspaceMembersSettingsPage.platformRole")}<SelectControl ariaLabel={t("settings.workspaceMembersSettingsPage.platformRole")} value={accountRole} placeholder={t("settings.workspaceMembersSettingsPage.platformRole")} options={Object.entries(platformRoleLabels(t)).map(([value, label]) => ({ value, label }))} disabled={accountPending} triggerClassName="w-full" onChange={(value) => setAccountRole(value as CreatedPlatformAccount["user"]["platformRole"])} /></label></>}{accountPassword && <><label className="grid gap-2 text-xs font-semibold">{t("settings.workspaceMembersSettingsPage.initialPassword")}<Input readOnly value={accountPassword} /></label><Button variant="outline" size="sm" disabled={accountPending} onClick={() => void copyAccount()}><Copy size={14} />{t("settings.workspaceMembersSettingsPage.copyLoginDetails")}</Button>{Boolean(copyStatus) && <p role="status" className="text-xs">{formatError(copyStatus)}</p>}</>}{Boolean(accountError) && <p role="alert" className="text-sm text-destructive">{t("catalog.sentences.workspace_members_settings_page.creation82", { value0: formatError(accountError) })}</p>}</div>
    </Dialog>
    <Dialog open={discard !== null} layer="nested" title={t("settings.workspaceMembersSettingsPage.discardUnsavedMemberChanges")} onClose={() => setDiscard(null)} footer={<><Button variant="outline" onClick={() => setDiscard(null)}>{t("settings.workspaceMembersSettingsPage.continueEditing")}</Button><Button onClick={() => { if (discard === "account") closeAccount(); else if (discard === "add") closeAdd(); setDiscard(null); }}>{t("settings.workspaceMembersSettingsPage.discardChanges")}</Button></>}><p className="text-sm text-muted-foreground">{t("settings.workspaceMembersSettingsPage.closingClearsThisInputAndTheInitialPassword")}</p></Dialog>
    {selected && <MemberDetailsDrawer key={`${scope}:${workspaceId}:${selected.userId}`} entry={selected} workspaceId={workspaceId} currentUserId={currentUserId} showPlatform={platform} platformReadable={users.isSuccess} onRefresh={refresh} onClose={() => setSelection(null)} triggerRef={memberTriggerRef} fallbackRef={createTriggerRef} />}
  </section>;
}

function formatDate(locale: string, value: string, t: Translator) {
  const date = typeof value === "string" && value.trim() ? new Date(value) : new Date(NaN);
  return Number.isFinite(date.getTime()) ? new Intl.DateTimeFormat(locale, { year: "numeric", month: "2-digit", day: "2-digit" }).format(date) : t("workspaceSettings.timeUnknown");
}

function generateInitialPassword() {
  const bytes = crypto.getRandomValues(new Uint8Array(32));
  let binary = "";
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
}
