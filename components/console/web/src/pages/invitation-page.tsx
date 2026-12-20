import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Navigate, useNavigate, useParams } from "react-router-dom";
import { acceptWorkspaceInvitation, previewWorkspaceInvitation } from "../lib/workspace-access";

export function InvitationPage() { const { t } = useI18n();
  const { token = "" } = useParams();
  const navigate = useNavigate();
  const [displayName, setDisplayName] = useState("");
  const [password, setPassword] = useState("");
  const preview = useQuery({ queryKey: ["workspace-invitation", token], queryFn: () => previewWorkspaceInvitation(token), retry: false });
  const accept = useMutation({ mutationFn: () => acceptWorkspaceInvitation(token, displayName, password), onSuccess: ({ workspaceId }) => navigate(`/w/${workspaceId}/tasks`, { replace: true }) });
  const invitation = preview.data;
  if (!token) return <Navigate replace to="/login" />;
  return <main className="grid min-h-dvh place-items-center bg-muted p-8"><section className="flex w-full max-w-108 flex-col gap-3 rounded-2xl border border-border bg-surface-raised shadow-popover [&_h1]:text-2xl [&_h1]:font-semibold [&_h1]:tracking-[-.035em] [&_h1]:text-foreground [&_p]:text-sm [&_p]:leading-6 [&_p]:text-muted-foreground p-8"><div className="mb-3 text-3xs font-bold uppercase tracking-[.12em] text-muted-foreground">{t("product.skymythos")}</div>{preview.isLoading ? <p>{t("auth.invitationPage.verifyingInvitation")}</p> : preview.isError || !invitation ? <><h1>{t("auth.invitationPage.invitationUnavailable")}</h1><p>{t("auth.invitationPage.thisInvitationMayHaveExpiredBeenRevokedOrAlready")}</p><Button type="button" onClick={() => navigate("/login")}>{t("auth.invitationPage.backToLogin")}</Button></> : <><span className="font-mono text-2xs font-semibold tracking-[.08em] text-muted-foreground">{t("auth.invitationPage.workspaceInvitation")}</span><h1>{t("catalog.sentences.invitation_page.join40", { value0: invitation.workspaceId })}</h1><p>{t("auth.invitationPage.youWillJoinAs")}<strong>{roleLabel(t, invitation.role)}</strong> {t("auth.invitationPage.withAccountEmail")}<strong>{invitation.email}</strong>。</p><form className="grid gap-4" onSubmit={(event) => { event.preventDefault(); accept.mutate(); }}><label className="grid gap-1.5 text-xs font-semibold text-muted-foreground">{t("auth.invitationPage.displayName")}<Input className="w-full" autoFocus required value={displayName} onChange={(event) => setDisplayName(event.target.value)} placeholder={t("auth.invitationPage.yourName")} /></label><label className="grid gap-1.5 text-xs font-semibold text-muted-foreground">{t("auth.invitationPage.password")}<Input className="w-full" type="password" minLength={12} required value={password} onChange={(event) => setPassword(event.target.value)} placeholder={t("auth.invitationPage.atLeast12Characters")} /></label>{accept.isError && <div className="text-2xs text-destructive" role="alert">{t("auth.invitationPage.unableToAcceptTheInvitationExistingAccountsMustUse")}</div>}<Button type="submit" disabled={accept.isPending}>{accept.isPending ? t("auth.invitationPage.joining") : t("auth.invitationPage.acceptInvitationAndSignIn")}</Button></form></>}</section></main>;
}

function roleLabel(t: Translator, role: string) { return role === "workspace_admin" ? t("auth.invitationPage.administrator") : role === "workspace_viewer" ? t("auth.invitationPage.viewer") : t("auth.invitationPage.member"); }
