import { useState, type FormEvent } from "react";
import { useIsMutating, useQuery, useQueryClient } from "@tanstack/react-query";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { PageColumn, PageFormField, PageFormGrid, PageFrame, PageHeader, PageSection, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { useI18n } from "../components/use-i18n";
import { getAccountProfile, saveAccountProfile } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { AccountProfile } from "../lib/types";
import { AccountLoginMethodsSection } from "./account-login-methods-page";

export function AccountProfilePage() {
  const { t } = useI18n();
  const profile = useQuery({ queryKey: ["account", "profile"], queryFn: getAccountProfile, retry: false });
  const identity = useCurrentIdentity();
  return <PageFrame><PageColumn className="gap-6">
    <PageHeader breadcrumb={t("catalog.paired.productShell.personalAccount")} title={t("catalog.paired.productShell.profile")} description={t("account.profileDescription")} />
    {(profile.isError && !profile.data) || (identity.isError && !identity.data) ? <PageState kind="error" title={t("account.loadFailed")} action={<Button variant="outline" onClick={() => { void profile.refetch(); void identity.refetch(); }}>{t("common.retry")}</Button>} /> : profile.data && identity.data ?
      <ProfileForm key={profile.data.userId} value={profile.data} email={identity.data.email} /> : <PageState kind="loading" title={t("account.loading")} />}
    {(!profile.data || !identity.data) && <div id="login-methods" className="scroll-mt-6"><AccountLoginMethodsSection /></div>}
  </PageColumn></PageFrame>;
}

type ProfileFields = { displayName: string };
type ProfileDraft = { base: AccountProfile; fields: ProfileFields };

function fromProfile(profile: AccountProfile): ProfileFields {
  return { displayName: profile.displayName };
}

function normalizeFields(fields: ProfileFields): ProfileFields {
  return { displayName: fields.displayName.trim() };
}

function sameFields(left: ProfileFields, right: ProfileFields): boolean {
  return normalizeFields(left).displayName === normalizeFields(right).displayName;
}

function sameInputFields(left: ProfileFields, right: ProfileFields): boolean {
  return left.displayName === right.displayName;
}

function ProfileForm({ value, email }: { value: AccountProfile; email?: string }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const languagePending = useIsMutating({ mutationKey: ["account", "profile", "language"] }) > 0;
  const chatDetailModePending = useIsMutating({ mutationKey: ["account", "profile", "chat-detail-mode"] }) > 0;
  const preferencePending = languagePending || chatDetailModePending;
  const [draft, setDraft] = useState<ProfileDraft | null>(null);
  const fields = draft?.fields ?? fromProfile(value);
  const dirty = draft !== null && !sameFields(fields, fromProfile(draft.base));
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    scope: { id: "account-profile" },
    mutationFn: () => {
      if (!draft) throw new Error("profile draft is required");
      const current = client.getQueryData<AccountProfile>(["account", "profile"]);
      // 只有本表单编辑字段未被其他入口修改时，才能使用最新 revision 重放草稿。
      const base = current?.userId === draft.base.userId && sameFields(fromProfile(current), fromProfile(draft.base)) ? current : draft.base;
      return saveAccountProfile({ profile: { ...base, displayName: fields.displayName.trim() }, expectedRevision: base.revision, expectedUserRevision: base.userRevision });
    },
    onError: () => { void client.invalidateQueries({ queryKey: ["account", "profile"] }); },
    onSuccess: (saved) => {
      client.setQueryData(["account", "profile"], saved);
      void client.invalidateQueries({ queryKey: ["auth", "me"] });
      setDraft(null);
    },
  });
  const profileBlocked = draft !== null || save.isPending;
  const edit = (next: string) => {
    save.reset();
    setDraft(current => {
      const base = current?.base ?? value;
      const fields = { displayName: next };
      return sameInputFields(fields, fromProfile(base)) ? null : { base, fields };
    });
  };
  const submit = (event: FormEvent) => { event.preventDefault(); if (dirty && fields.displayName.trim() && !save.isPending && !preferencePending) save.mutate(); };
  return <div className="grid min-w-0 gap-6"><form id="account-profile-form" className="grid min-w-0 gap-6" onSubmit={submit} aria-label={t("account.profileForm")}>
    <PageSection title={t("settings.accountSettingsPage.basicProfile")}>
      <PageFormGrid columns={2}>
        <PageFormField label={t("settings.accountSettingsPage.displayName")} htmlFor="profile-display-name" hint={t("account.displayNameHint")}>
          <Input id="profile-display-name" autoComplete="nickname" required value={fields.displayName} disabled={save.isPending || preferencePending} onChange={event => edit(event.target.value)} />
        </PageFormField>
        <PageFormField label={t("account.email")} hint={t("account.emailHint")}>
          <p className="flex min-h-9 items-center break-all text-sm">{email || "—"}</p>
        </PageFormField>
      </PageFormGrid>
      <div className="mt-4 flex flex-wrap items-center justify-end gap-3">
        {save.isError && <p role="alert" className="mr-auto text-xs text-destructive">{t("account.profileSaveFailed")}</p>}
        <Button type="button" variant="outline" disabled={draft === null || save.isPending || preferencePending} onClick={() => { setDraft(null); save.reset(); }}>{t("account.resetChanges")}</Button>
        <SaveButton form="account-profile-form" pending={save.isPending} disabled={!dirty || !fields.displayName.trim() || preferencePending}>{t("account.saveProfile")}</SaveButton>
      </div>
    </PageSection>
  </form>
    <div id="login-methods" className="scroll-mt-6"><AccountLoginMethodsSection passwordBlocked={profileBlocked || preferencePending} /></div>
  </div>;
}
