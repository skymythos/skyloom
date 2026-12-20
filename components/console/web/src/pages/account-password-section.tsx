import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { PageFormField, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { useI18n } from "../components/use-i18n";
import { AccountPasswordError, getAccountPassword, setAccountPassword } from "../lib/account-password";

export function AccountPasswordSection({ blocked = false }: { blocked?: boolean }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const status = useQuery({ queryKey: ["account", "password"], queryFn: getAccountPassword, retry: false });
  const [open, setOpen] = useState(false);
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmation, setConfirmation] = useState("");
  const change = useSettingsMutation({ meta: { feedback: { success: "account.passwordSaved", error: "inline" } }, mutationFn: () => setAccountPassword({ currentPassword, newPassword }), onSuccess: () => {
    client.setQueryData(["account", "password"], { hasPassword: true });
    void client.invalidateQueries({ queryKey: ["account", "profile"] });
    void client.invalidateQueries({ queryKey: ["account", "identity-link"] });
    setOpen(false); clearPasswords();
  } });
  const clearPasswords = () => { setCurrentPassword(""); setNewPassword(""); setConfirmation(""); };
  const close = () => { setOpen(false); clearPasswords(); change.reset(); };
  const title = t(status.data?.hasPassword ? "account.passwordChange" : "account.passwordSet");
  const bytes = new TextEncoder().encode(newPassword).length;
  const invalidLength = newPassword !== "" && (bytes < 12 || bytes > 128);
  const mismatch = confirmation !== "" && confirmation !== newPassword;
  const valid = bytes >= 12 && bytes <= 128 && confirmation === newPassword && (!status.data?.hasPassword || currentPassword !== "");
  const error = change.error instanceof AccountPasswordError ? change.error.code : "unavailable";
  const errorKey = error === "current_password_invalid" ? "account.passwordCurrentInvalid" : error === "password_invalid" ? "account.passwordRules" : "account.passwordFailed";
  return <>
    {status.isError ? <PageState kind="error" title={t("account.passwordLoadFailed")} action={<Button variant="outline" onClick={() => void status.refetch()}>{t("common.retry")}</Button>} /> : status.data ?
      <div className="flex flex-wrap items-center justify-between gap-4 py-3 first:pt-0 last:pb-0">
        <div className="grid min-w-0 gap-1">
          <p className="text-sm font-medium text-foreground">{t("account.passwordLabel")}</p>
          <p className="text-sm text-muted-foreground">{t(status.data.hasPassword ? "account.passwordConfigured" : "account.passwordNotConfigured")}</p>
        </div>
        <Button type="button" variant="outline" disabled={blocked} aria-describedby={blocked ? "account-password-blocked" : undefined} onClick={() => { change.reset(); clearPasswords(); setOpen(true); }}>{title}</Button>
      </div> : <PageState kind="loading" title={t("account.loadingLoginMethods")} />}
    {blocked && <p id="account-password-blocked" className="text-xs text-muted-foreground">{t("account.passwordProfileDraft")}</p>}
    <Dialog open={open} title={title} busy={change.isPending} closeDisabled={change.isPending} onClose={close} footer={<>
      <Button type="button" variant="outline" disabled={change.isPending} onClick={close}>{t("common.cancel")}</Button>
      <SaveButton form="account-password-form" pending={change.isPending} disabled={!valid} />
    </>}>
      <form id="account-password-form" className="grid gap-5" onSubmit={event => { event.preventDefault(); if (valid && !change.isPending) change.mutate(); }}>
        {!status.data?.hasPassword && <p className="text-xs text-muted-foreground">{t("account.passwordFirstHint")}</p>}
        {status.data?.hasPassword && <PageFormField label={t("account.passwordCurrent")} htmlFor="account-current-password"><Input id="account-current-password" type="password" autoComplete="current-password" required value={currentPassword} disabled={change.isPending} onChange={event => { setCurrentPassword(event.target.value); change.reset(); }} /></PageFormField>}
        <PageFormField label={t("account.passwordNew")} htmlFor="account-new-password" hint={t("account.passwordRules")}><Input id="account-new-password" type="password" autoComplete="new-password" required value={newPassword} disabled={change.isPending} aria-invalid={invalidLength} aria-describedby="account-password-rules" onChange={event => { setNewPassword(event.target.value); change.reset(); }} /><p id="account-password-rules" className={invalidLength ? "text-xs text-destructive" : "sr-only"}>{t("account.passwordRules")}</p></PageFormField>
        <PageFormField label={t("account.passwordConfirm")} htmlFor="account-confirm-password"><Input id="account-confirm-password" type="password" autoComplete="new-password" required value={confirmation} disabled={change.isPending} aria-invalid={mismatch} aria-describedby={mismatch ? "account-password-mismatch" : undefined} onChange={event => { setConfirmation(event.target.value); change.reset(); }} />{mismatch && <p id="account-password-mismatch" className="text-xs text-destructive">{t("account.passwordMismatch")}</p>}</PageFormField>
        {change.isError && <p role="alert" className="text-xs text-destructive">{t(errorKey)}</p>}
      </form>
    </Dialog>
  </>;
}
