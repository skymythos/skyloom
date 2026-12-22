import { useI18n } from "../components/use-i18n";
import { updateGitServiceProvider, updateGitServiceURL } from "../lib/git-service-presets";
import { createRequestId } from "../lib/request-id";
import { useSettingsDraftGuard } from "../components/settings-draft-guard";
import { Disclosure } from "../components/ui/disclosure";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useSettingsMutation } from "../lib/settings-mutation";
import { SaveButton } from "../components/ui/save-button";
import { Check, Plus, ServerCog, ShieldAlert } from "lucide-react";
import { Button } from "../components/ui/button";
import {
  Drawer,
  DrawerClose,
  DrawerContent,
  DrawerDescription,
  DrawerTitle,
} from "../components/ui/drawer";
import { Switch } from "../components/ui/switch";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { getGitOAuthConfig, saveGitOAuthConfig, listAdminGitConnectors, saveGitConnector, listWorkspaceConnectorDefinitions, saveWorkspaceConnectorDefinition,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { hasPlatformPermission } from "../lib/permissions";
import type { GitConnector, GitOAuthConfigStatus, WorkspaceConnectorDefinition } from "../lib/types";
import { PageColumn, PageFormField, PageFormGrid, PageFrame, PageHeader, PageSection, PageState } from "../components/product/page";

const blankConnector = (): GitConnector => ({ id: "", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: false, revision: 0,
});

export function GitServicesSettingsPage({ embedded = false,
}: { embedded?: boolean } = {}) { const { t } = useI18n();
  const identity = useCurrentIdentity();
  const canManageGit = hasPlatformPermission(identity.data, "platform.git_providers:manage");
  const catalog = useQuery({ queryKey: ["admin", "git-connectors"], queryFn: listAdminGitConnectors, enabled: canManageGit, retry: false,
  });
  const PageContainer = embedded ? "div" : PageFrame;
  const pageClassName = "min-w-0 space-y-5";
  if (identity.isLoading) return embedded ? (
    <div className="min-w-0 space-y-5" data-slot="git-services-settings"><PageState kind="loading" title={t("settings.gitServicesSettingsPage.verifyingAdministratorIdentity")} /></div>
  ) : (
    <PageFrame data-slot="git-services-settings"><PageColumn variant="settings" className="gap-5"><PageState kind="loading" title={t("settings.gitServicesSettingsPage.verifyingAdministratorIdentity")} /></PageColumn></PageFrame>
  );
  if (!canManageGit) return (
      <PageContainer className={pageClassName} data-slot="git-services-settings">{!embedded && (
          <PageHeader breadcrumb={t("catalog.final.administrationSettings")} title={t("catalog.labels.gitServices")} description={t("settings.gitServicesSettingsPage.manageOrganizationApprovedGitServiceUrls")} />
        )}<Notice><strong className="font-semibold">{t("settings.gitServicesSettingsPage.administratorPermissionRequired")}</strong>{" "}
          {t("settings.gitServicesSettingsPage.onlySystemAdministratorsCanViewOrEditTheGlobal")}</Notice></PageContainer>
    );

  return (
    <GitConnectorEditor>{(openEditor) => <PageContainer className={pageClassName} data-slot="git-services-settings">
    {!embedded && (
        <PageHeader breadcrumb={t("catalog.final.administrationSettings")} title={t("catalog.labels.gitServices")} description={t("settings.gitServicesSettingsPage.manageOrganizationApprovedGitServices")} actions={<span className="inline-flex items-center gap-1 text-xs text-muted-foreground"><Check size={13} />{t("catalog.final.admin")}</span>} />
      )}
    {catalog.isError && <Notice>{t("settings.gitServicesSettingsPage.unableToLoadTheGlobalGitServiceCatalog")}</Notice>}
    <PageSection title={t("settings.gitServicesSettingsPage.globalGitServiceCatalog")} description={t("settings.gitServicesSettingsPage.membersAuthorizeCredentialsInPersonalConnections")} actions={<Button type="button" onClick={(event) => openEditor(event.currentTarget)}><Plus size={14} />{t("settings.gitServicesSettingsPage.addGitService")}</Button>} data-slot="git-catalog">
        {catalog.isLoading ? (
          <PageState kind="loading" title={t("settings.gitServicesSettingsPage.loadingGitServices")} />
        ) : catalog.isError ? null : (catalog.data ?? []).length === 0 ? (
          <PageState kind="empty" title={t("settings.gitServicesSettingsPage.noGitServicesYetAddAnOrganizationApprovedProvider")} />
        ) : (
          <div
            role="list"
            aria-label={t("settings.gitServicesSettingsPage.gitServiceCatalog")}
            className="divide-y divide-border border-y border-border"
          >{(catalog.data ?? []).map((item) => (
              <article
                key={item.id}
                role="listitem"
                className="flex flex-row items-center gap-3 py-4"
              >
                <div className="flex min-w-0 flex-1 items-center gap-3">
                  <span className="grid size-7 shrink-0 place-items-center text-muted-foreground"><ServerCog size={18} /></span>
                  <div className="min-w-0"><h3 className="truncate text-sm font-semibold text-foreground">{item.name}</h3><p className="mt-1 truncate text-xs text-muted-foreground">{item.provider} · {item.baseUrl}</p>
                  </div>
                </div>
                <div className="flex items-center gap-3">
                  <span className="text-xs text-muted-foreground">
                    {item.enabled ? t("settings.gitServicesSettingsPage.enabled") : t("settings.gitServicesSettingsPage.disabled")}
                  </span><Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={(event) => openEditor(event.currentTarget, item)}
                  >
                    {t("settings.gitServicesSettingsPage.edit")}</Button>
                </div>
              </article>
            ))}
          </div>)}</PageSection>
    </PageContainer>}</GitConnectorEditor>

  );
}
export function GitConnectorEditor({ children, workspaceId }: {
  workspaceId?: string;
  children: (openEditor: (trigger: HTMLElement, connector?: GitConnector) => void) => ReactNode;
}) {
  const queryClient = useQueryClient();
  const [editorOpen, setEditorOpen] = useState(false);
  const [isNew, setIsNew] = useState(false);
  const editorTriggerRef = useRef<HTMLElement | null>(null);
  const [draft, setDraft] = useState<GitConnector>(blankConnector);
  const initialDraftRef = useRef<GitConnector>(blankConnector());
  const governance = useQuery({ queryKey: ["governance", workspaceId, "connectors"], queryFn: () => listWorkspaceConnectorDefinitions(workspaceId ?? ""), enabled: Boolean(workspaceId), retry: false });
  const [exposed, setExposed] = useState(true);
  const [visibilityReady, setVisibilityReady] = useState(false);
  const policyRef = useRef<WorkspaceConnectorDefinition | undefined>(undefined);
  const initialExposedRef = useRef(true);
  const needsVisibilityCreation = useRef(false);
  const [globalSaved, setGlobalSaved] = useState(false);
  const [oauthClientId, setOAuthClientId] = useState("");
  const [oauthSecret, setOAuthSecret] = useState("");
  const oauthBase = useRef<GitOAuthConfigStatus | undefined>(undefined);
  const [oauthStatus, setOAuthStatus] = useState<GitOAuthConfigStatus>();
  const oauthConfig = useQuery({ queryKey: ["admin", "git-oauth", draft.id], queryFn: () => getGitOAuthConfig(draft.id), enabled: editorOpen && Boolean(draft.id), retry: false });
  useEffect(() => {
    if (!editorOpen || oauthConfig.isFetching || oauthConfig.isError || !oauthConfig.data || oauthConfig.data.connectorId !== draft.id || oauthBase.current) return;
    oauthBase.current = oauthConfig.data;
    setOAuthStatus(oauthConfig.data);
    setOAuthClientId(oauthConfig.data.clientId);
  }, [editorOpen, oauthConfig.data, oauthConfig.isFetching, oauthConfig.isError, draft.id]);
  useEffect(() => {
    if (!editorOpen || !workspaceId || visibilityReady || !governance.data) return;
    const policy = governance.data.find((item) => item.id === `git-${draft.id}`);
    policyRef.current = policy;
    needsVisibilityCreation.current = !policy;
    initialExposedRef.current = policy?.exposed ?? draft.enabled;
    setExposed(initialExposedRef.current);
    setVisibilityReady(true);
  }, [editorOpen, workspaceId, visibilityReady, governance.data, draft.id, draft.enabled]);
  const closeEditor = () => {
    setEditorOpen(false);
    setOAuthSecret("");
    window.setTimeout(() => editorTriggerRef.current?.focus(), 0);
  };
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: async () => {
      let connector = initialDraftRef.current;
      const globalDirty = isNew || JSON.stringify(draft) !== JSON.stringify(connector);
      if (globalDirty) {
        setGlobalSaved(false);
        connector = await saveGitConnector({ connector: { id: draft.id.trim(), name: draft.name.trim(), provider: draft.provider, baseUrl: draft.baseUrl.trim(), apiBaseUrl: draft.apiBaseUrl.trim(), enabled: draft.enabled }, expectedRevision: connector.revision });
        // 每一步成功即推进其 CAS 基线；后续步骤失败时，重试不会重复写全局配置。
        initialDraftRef.current = connector;
        setDraft(connector);
        setIsNew(false);
        setGlobalSaved(true);
        queryClient.setQueryData<GitConnector[]>(["admin", "git-connectors"], (current) => [...(current ?? []).filter((item) => item.id !== connector.id), connector]);
        void queryClient.invalidateQueries({ queryKey: ["git-connectors"] });
      }
      const oauthBaseline = oauthBase.current;
      if (oauthBaseline && (oauthClientId.trim() !== oauthBaseline.clientId || oauthSecret)) {
        const saved = await saveGitOAuthConfig({ connectorId: connector.id, clientId: oauthClientId.trim(), ...(oauthSecret ? { clientSecret: oauthSecret } : {}), expectedRevision: oauthBaseline.revision });
        oauthBase.current = saved;
        setOAuthStatus(saved);
        setOAuthClientId(saved.clientId);
        setOAuthSecret("");
        setGlobalSaved(true);
        queryClient.setQueryData(["admin", "git-oauth", connector.id], saved);
      }
      if (workspaceId && (exposed !== initialExposedRef.current || needsVisibilityCreation.current)) {
        const policy = policyRef.current;
        const saved = await saveWorkspaceConnectorDefinition({ connector: { id: `git-${connector.id}`, workspaceId, name: connector.name, category: "git", description: connector.provider, environmentName: policy?.environmentName, authorizationUrl: policy?.authorizationUrl, custom: false, exposed }, expectedRevision: policy?.revision ?? 0 });
        policyRef.current = saved;
        needsVisibilityCreation.current = false;
        initialExposedRef.current = saved.exposed;
        setExposed(saved.exposed);
        queryClient.setQueryData<WorkspaceConnectorDefinition[]>(["governance", workspaceId, "connectors"], (current) => [...(current ?? []).filter((item) => item.id !== saved.id), saved]);
      }
    },
    onSuccess: closeEditor,
  });
  const editorBusy = save.isPending;
  const openEditor = (trigger: HTMLElement, connector?: GitConnector) => {
    if (editorOpen || save.isPending) return;
    setVisibilityReady(false);
    needsVisibilityCreation.current = !connector;
    if (workspaceId && governance.isError) void governance.refetch();
    setGlobalSaved(false);
    oauthBase.current = undefined;
    setOAuthStatus(undefined);
    setOAuthClientId("");
    setOAuthSecret("");
    policyRef.current = undefined;
    editorTriggerRef.current = trigger;
    setIsNew(!connector);
    const initial = connector ?? { ...blankConnector(), id: `git-${createRequestId().slice(0, 8)}` };
    initialDraftRef.current = initial;
    setDraft(initial);
    save.reset();
    setEditorOpen(true);
  };
  const connectorDirty = JSON.stringify(draft) !== JSON.stringify(initialDraftRef.current);
  const ready = !workspaceId || visibilityReady;
  const visibilityDirty = Boolean(workspaceId && visibilityReady && (exposed !== initialExposedRef.current || needsVisibilityCreation.current && (isNew || connectorDirty || globalSaved)));
  const oauthDirty = Boolean(oauthBase.current && (oauthClientId.trim() !== oauthBase.current.clientId || oauthSecret));
  const oauthValid = !oauthDirty || Boolean(oauthClientId.trim() && (oauthBase.current?.secretConfigured || oauthSecret));
  const dirty = editorOpen && (isNew || connectorDirty || visibilityDirty || oauthDirty);
  const guard = useSettingsDraftGuard(dirty, editorBusy, closeEditor);
  return <>{children(openEditor)}
    <GitConnectorDrawer open={editorOpen} isNew={isNew} draft={draft} onDraftChange={setDraft}
      pending={editorBusy} saveError={save.isError} dirty={dirty} oauth={{ clientId: oauthClientId, secret: oauthSecret, status: oauthStatus, ready: Boolean(oauthStatus), failed: oauthConfig.isError, valid: oauthValid, onClientId: setOAuthClientId, onSecret: setOAuthSecret, retry: () => void oauthConfig.refetch() }}
      workspaceVisibility={workspaceId ? { exposed, onChange: setExposed, ready, failed: governance.isError } : undefined} partialSave={save.isError && globalSaved}
      onSave={() => { if (ready) save.mutate(); }} onRequestClose={guard.requestClose} />
    {guard.confirmation}</>;

}
type GitConnectorDrawerProps = {
  open: boolean;
  isNew: boolean;
  draft: GitConnector;
  onDraftChange: (draft: GitConnector) => void;
  pending: boolean;
  saveError: boolean;
  dirty: boolean;
  oauth: { clientId: string; secret: string; status?: GitOAuthConfigStatus; ready: boolean; failed: boolean; valid: boolean; onClientId: (value: string) => void; onSecret: (value: string) => void; retry: () => void };
  workspaceVisibility?: { exposed: boolean; onChange: (value: boolean) => void; ready: boolean; failed: boolean };
  partialSave?: boolean;
  onSave: () => void;
  onRequestClose: () => void;
};

function GitConnectorDrawer({ open, isNew, draft, onDraftChange, pending, saveError,
  dirty, onSave, onRequestClose, workspaceVisibility, partialSave, oauth }: GitConnectorDrawerProps) {
  const { t } = useI18n();
  return (
      <Drawer
        open={open}
        onOpenChange={(open) => {
          if (!open) onRequestClose();
        }}
      >
        <DrawerContent
          className="@container flex w-[min(42rem,94vw)] flex-col"
          aria-describedby="git-service-drawer-description"
          data-slot="git-service-drawer"
        onOpenAutoFocus={(event) => {
          const input = document.querySelector<HTMLInputElement>('[data-slot="git-service-drawer"] input:not(:disabled)');
          if (input) { event.preventDefault(); input.focus(); }
        }}
        onEscapeKeyDown={(event) => {
            if (pending) event.preventDefault();
          }}
          onPointerDownOutside={(event) => {
            if (pending) event.preventDefault();
          }}
        >
          <header className="flex shrink-0 items-start justify-between gap-4 border-b border-border px-5 py-4">
            <div>
              <DrawerTitle className="text-base font-semibold text-foreground">
                {isNew ? t("settings.gitServicesSettingsPage.addGitService") : t("settings.gitServicesSettingsPage.editText", { value0: draft.name || t("settings.gitServicesSettingsPage.gitServiceCatalog") })}
              </DrawerTitle>
              <DrawerDescription
                id="git-service-drawer-description"
                className="mt-1 text-xs leading-5 text-muted-foreground"
              >
                {t("git.settings.presets")}</DrawerDescription>
            </div>
            <DrawerClose asChild>
              <Button variant="ghost" size="sm" disabled={pending}>
                {t("settings.gitServicesSettingsPage.close")}</Button>
            </DrawerClose>
          </header><div className="min-h-0 flex-1 overflow-y-auto px-5 py-5">
            <div className="space-y-5">
              <fieldset disabled={pending || Boolean(workspaceVisibility && !workspaceVisibility.ready)} className="min-w-0 space-y-5">
                <GitConnectorFields draft={draft} onDraftChange={onDraftChange} scoped={Boolean(workspaceVisibility)} />
                <section className="space-y-3 border-t border-border pt-5"><h3 className="text-sm font-semibold">{t("git.oauth.title")}</h3>
                  <p className="text-xs text-muted-foreground">{t("git.oauth.redirectHelp")}</p>
                  <PageFormGrid><PageFormField label={t("git.oauth.clientId")} htmlFor="git-oauth-client-id"><Input id="git-oauth-client-id" disabled={!oauth.ready} value={oauth.clientId} onChange={event => oauth.onClientId(event.target.value)} /></PageFormField>
                    <PageFormField label={t("git.oauth.clientSecret")} htmlFor="git-oauth-secret" hint={t(oauth.status?.secretConfigured ? "git.oauth.secretConfigured" : "git.oauth.secretRequired")}><Input id="git-oauth-secret" disabled={!oauth.ready} type="password" autoComplete="new-password" value={oauth.secret} onChange={event => oauth.onSecret(event.target.value)} /></PageFormField>
                    <PageFormField label={t("git.oauth.redirectUri")}><span className="break-all text-sm">{oauth.status?.redirectUri || t("git.oauth.redirectUnavailable")}</span></PageFormField></PageFormGrid>
                  {oauth.failed && <div role="alert" className="text-xs text-destructive">{t("git.oauth.loadFailed")} <Button variant="outline" size="sm" onClick={oauth.retry}>{t("common.retry")}</Button></div>}
                </section>
                {workspaceVisibility && <PageSection title={t("settings.gitUnified.workspaceScope")}><label className="flex items-center justify-between gap-3 text-sm"><span>{t("settings.gitUnified.workspaceVisible")}</span><Switch aria-label={t("settings.gitUnified.workspaceVisible")} checked={workspaceVisibility.exposed} onCheckedChange={workspaceVisibility.onChange} /></label></PageSection>}
              </fieldset>
              {workspaceVisibility?.failed && <p role="alert" className="text-xs text-destructive">{t("settings.gitUnified.visibilityLoadFailed")}</p>}
              {saveError && (
                <p className="text-xs text-foreground" role="alert">{t(partialSave ? "settings.gitUnified.partialSaveFailed" : "settings.gitServicesSettingsPage.savingFailedCheckTheConfigurationOrRefreshAndTry")}</p>
              )}
            </div>
          </div>
          <footer className="flex shrink-0 gap-3 border-t border-border px-5 py-4 flex-row items-center justify-between"><span className="text-xs text-muted-foreground">{dirty || isNew ? t("settings.gitServicesSettingsPage.unsavedChanges") : t("settings.modelSettings.noChanges")}</span><div className="flex flex-wrap gap-2"><SaveButton type="button" pending={pending} disabled={!validConnector(draft) || !dirty || !oauth.ready || !oauth.valid || Boolean(workspaceVisibility && !workspaceVisibility.ready)} onClick={onSave}>{t("settings.gitServicesSettingsPage.saveGitService")}</SaveButton></div></footer></DrawerContent>
      </Drawer>
  );
}

function GitConnectorFields({ draft, onDraftChange, scoped = false }: {
  scoped?: boolean;
  draft: GitConnector;
  onDraftChange: (draft: GitConnector) => void;
}) {
  const { t } = useI18n();
  return <>
              <section className="space-y-3">
                <h3 className="text-sm font-semibold text-foreground">
                  {t("settings.gitServicesSettingsPage.service")}</h3>
                <PageFormGrid columns={2}>
                  <PageFormField label={t("settings.gitServicesSettingsPage.name")} htmlFor="git-service-name">
                    <Input id="git-service-name" value={draft.name} onChange={(event) => onDraftChange({ ...draft, name: event.target.value })} />
                  </PageFormField>
                  <PageFormField label={t("settings.gitServicesSettingsPage.serviceType")}>
                    <SelectControl ariaLabel={t("catalog.final.provider")} value={draft.provider} placeholder={t("settings.gitServicesSettingsPage.selectProvider")} options={[{ value: "github", label: "GitHub" }, { value: "gitlab", label: "GitLab" }]}
                      onChange={(value) => onDraftChange(updateGitServiceProvider(draft, value as GitConnector["provider"]))} />
                  </PageFormField>
                  <PageFormField label={t(scoped ? "settings.gitUnified.platformEnabled" : "settings.gitServicesSettingsPage.status")}>
                    <SelectControl ariaLabel={t(scoped ? "settings.gitUnified.platformEnabled" : "catalog.labels.status")} value={draft.enabled ? "enabled" : "disabled"} placeholder={t("settings.gitServicesSettingsPage.selectStatus")}
                      options={[{ value: "enabled", label: t("settings.gitServicesSettingsPage.enable") }, { value: "disabled", label: t("settings.gitServicesSettingsPage.disable") }]}
                      onChange={(value) => onDraftChange({ ...draft, enabled: value === "enabled" })} />
                  </PageFormField>
                </PageFormGrid>
              </section>
              <section className="space-y-3 border-t border-border pt-5"><h3 className="text-sm font-semibold text-foreground">
                  {t("settings.gitServicesSettingsPage.connectionUrl")}</h3>
                <p className="text-xs leading-5 text-muted-foreground">
                  {t("settings.gitServicesSettingsPage.useHttpsForPrivateDeploymentsAdjustTheApiUrl")}</p>
                <PageFormGrid>
                  <PageFormField label={t("settings.gitServicesSettingsPage.instanceUrl")} htmlFor="git-service-base-url">
                    <Input id="git-service-base-url" inputMode="url" value={draft.baseUrl}
                      onChange={(event) => onDraftChange(updateGitServiceURL(draft, event.target.value))} />
                  </PageFormField>
                  <Disclosure title={t("settings.gitServicesSettingsPage.advancedSettings")}>
                    <PageFormField label={t("settings.gitServicesSettingsPage.apiUrl")} htmlFor="git-service-api-url" hint={t("git.settings.apiPreset")}>
                      <Input id="git-service-api-url" inputMode="url" value={draft.apiBaseUrl}
                        onChange={(event) => onDraftChange({ ...draft, apiBaseUrl: event.target.value })} />
                    </PageFormField>
                  </Disclosure>
                </PageFormGrid>
              </section>
  </>;
}

function Notice({ children }: { children: ReactNode }) {
  return (
    <div
      className="flex items-center gap-2 border-y border-border py-3 text-sm text-foreground"
      role="alert"
    >
      <ShieldAlert size={16} />
      <span>{children}</span>
  </div>
  );
}

function validConnector(value: GitConnector) { try { const base = new URL(value.baseUrl); const api = new URL(value.apiBaseUrl); return (
      /^[a-z][a-z0-9-]{0,62}$/.test(value.id.trim()) && Boolean(value.name.trim()) && base.protocol === "https:" && api.protocol === "https:"
    ); } catch { return false; } }
