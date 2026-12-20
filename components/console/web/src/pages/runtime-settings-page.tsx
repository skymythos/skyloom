import { formatTranslatedError, LocalizedError } from "../lib/i18n-errors";
import { useSettingsMutation } from "../lib/settings-mutation";
import { SaveButton } from "../components/ui/save-button";
import { useI18n } from "../components/use-i18n";
import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { Plus, Settings2 } from "lucide-react";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { editableRuntimeCatalog, replaceRuntimeImages, type RuntimeImage } from "./runtime-settings-model";
import { useSettingsDraftGuard } from "../components/settings-draft-guard";
import {
  getSandboxRuntime,
  listSandboxProviderDefinitions,
  listSandboxProviderInstances,
  saveSandboxRuntime,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type {
  SandboxProviderInstance,
  SandboxRuntimeCatalog,
} from "../lib/types";
import {
  ProviderClusterDrawer,
  RuntimeProviderCatalog,
} from "./runtime-provider-catalog";
import { RuntimeClusterMembers } from "./runtime-cluster-members";
import { AutomationConcurrencySettings } from "./automation-concurrency-settings";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { RuntimeConfiguration } from "./runtime-configuration";
import { RuntimeImageCatalog } from "./runtime-image-catalog";
import {
  runtimeKindLabel,
  runtimeTab,
  validRuntimeCatalog,
  type RuntimeTab,
} from "./runtime-environment-model";

export type RuntimeSettingsTab = RuntimeTab;
const runtimeKey = ["admin", "sandbox-runtime", "platform"];

/** 平台运行环境的配置工作台。URL 控制分区，草稿与已保存的用途投影保持各自归属。 */
export function RuntimeSettingsPage({
  workspaceId: _workspaceId,
}: {
  workspaceId: string;
}) {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const active = runtimeTab(params.get("runtimeTab"));
  const concurrencyTab = active === "agents" && params.get("automationTab") === "concurrency";
  const selectedKind = active === "clusters" || active === "images" ? undefined : active;
  useEffect(() => {
    if (params.get("runtimeTab")) return;
    const search = new URLSearchParams(params);
    search.set("runtimeTab", "clusters");
    setParams(search, { replace: true });
  }, [params, setParams]);
  const client = useQueryClient();
  const identity = useCurrentIdentity();
  const canManage =
    identity.data?.platformRole === "admin" || identity.data?.platformRole === "operations" || identity.data?.isSystemAdmin === true || identity.data?.isAdmin === true;
  const runtime = useQuery({
    queryKey: runtimeKey,
    queryFn: () => getSandboxRuntime(),
    enabled: canManage,
    retry: false,
  });
  const definitions = useQuery({
    queryKey: ["sandbox-catalog", "definitions"],
    queryFn: listSandboxProviderDefinitions,
    enabled: canManage && active !== "images",
    retry: false,
  });
  const clusters = useQuery({
    queryKey: ["sandbox-catalog", "instances"],
    queryFn: listSandboxProviderInstances,
    enabled: canManage && active !== "images",
    retry: false,
  });
  const [draft, setDraft] = useState<SandboxRuntimeCatalog | null>(null);
  const [pendingTab, setPendingTab] = useState<RuntimeTab | null>(null);
  const [drawer, setDrawer] = useState<{
    cluster: SandboxProviderInstance | null;
    editing: boolean;
  } | null>(null);
  const clusterToolbar = useRef<HTMLButtonElement>(null);
  const value = draft ?? runtime.data;
  const dirty = Boolean(
    draft &&
    runtime.data &&
    JSON.stringify(draft) !== JSON.stringify(runtime.data),
  );
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () => {
      if (!draft || !validRuntimeCatalog(draft, runtime.data, selectedKind))
        throw new LocalizedError("runtime.runtimeSettingsPage.checkDefaultClustersImagesAndResourceConfiguration");
      return saveSandboxRuntime({
        catalog: draft,
        expectedRevision: draft.revision,
      });
    },
    onSuccess: (catalog) => {
      client.setQueryData(runtimeKey, catalog);
      void client.invalidateQueries({ queryKey: ["sandbox-runtime-options"] });
      setDraft(null);
    },
  });
  const discard = () => {
    setDraft(null);
    save.reset();
  };
  const guard = useSettingsDraftGuard(dirty, save.isPending, discard);
  const updateTab = (next: RuntimeTab) => {
    const search = new URLSearchParams(params);
    search.set("runtimeTab", next);
    setParams(search);
  };
  const selectTab = (next: RuntimeTab) => {
    if (save.isPending || next === active) return;
    if (dirty) setPendingTab(next);
    else {
      discard();
      updateTab(next);
    }
  };
  const beginEdit = () => {
    if (runtime.data) setDraft(editableRuntimeCatalog(runtime.data, selectedKind ?? "development"));
    save.reset();
  };
  const change = (catalog: SandboxRuntimeCatalog) => {
    if (save.isPending) return;
    setDraft(catalog);
    save.reset();
  };
  const refresh = () => active === "images" ? runtime.refetch() :
    Promise.all([runtime.refetch(), definitions.refetch(), clusters.refetch()]);
  const configurationTab = active !== "clusters" && active !== "images";
  const saveImages = async (images: RuntimeImage[], expectedRevision: number) => {
    if (!runtime.data) throw new LocalizedError("runtime.runtimeSettingsPage.unableToLoadCompleteRuntimeConfigurationOr");
    const catalog = await saveSandboxRuntime({ catalog: replaceRuntimeImages(runtime.data, images), expectedRevision });
    client.setQueryData(runtimeKey, catalog);
    void client.invalidateQueries({ queryKey: ["sandbox-runtime-options"] });
  };
  if (identity.isPending)
    return (
      <><p role="status" className="py-6 text-sm text-muted-foreground">
        {t("runtime.runtimeSettingsPage.checkingAdministratorPermissions")}</p></>
    );
  if (identity.isError)
    return (
      <><p role="alert" className="py-6 text-sm">
        {t("runtime.runtimeSettingsPage.unableToVerifyAdministratorPermissionsSignIn")}</p></>
    );
  if (!canManage)
    return (
      <><p role="alert" className="py-6 text-sm">
        {t("runtime.runtimeSettingsPage.onlyPlatformAdministratorsCanManageRuntimeEnvironments")}</p></>
    );
  const ready = runtime.data && (active === "images" || (definitions.data && clusters.data));
  const content = (
    <>
      {(active !== "images" || draft) && <div
        data-slot="runtime-toolbar"
        className="sticky top-0 z-20 flex min-w-0 flex-wrap items-center justify-between gap-x-6 gap-y-2 border-b border-border bg-background py-2"
      >
        <span className="text-xs text-muted-foreground">{runtime.data ? t("environment.environmentBindingSelect.configurationVValue", { value1: String(runtime.data.revision) }) : ""}</span>
        <div className="flex shrink-0 items-center gap-2">
          {active === "clusters" ? (
            <Button
              ref={clusterToolbar}
              size="sm"
              disabled={!ready || !definitions.data?.length}
              onClick={() => setDrawer({ cluster: null, editing: true })}
            >
              <Plus size={14} />
              {t("runtime.runtimeProviderCatalog.connectCluster")}</Button>
          ) : draft ? (
            <>
              <span className="text-xs text-muted-foreground">
                {dirty ? t("runtime.runtimeSettingsPage.unsaved") : t("runtime.runtimeSettingsPage.editing")}
              </span>
              <Button
                variant="outline"
                size="sm"
                disabled={save.isPending}
                onClick={guard.requestClose}
              >
                {t("environment.environmentDetail.cancel")}</Button>
              <SaveButton
                size="sm"
                pending={save.isPending}
                disabled={!dirty || !validRuntimeCatalog(draft, runtime.data, selectedKind)}
                onClick={() => save.mutate()}
              >
                {t("runtime.runtimeSettingsPage.saveConfiguration")}
              </SaveButton>
            </>
          ) : active !== "images" ? (
            <>
              <Button
                variant="outline"
                size="sm"
                disabled={!ready || (configurationTab && !runtime.data?.agents)}
                onClick={beginEdit}
              >
                <Settings2 size={14} />
                {t("runtime.runtimeSettingsPage.editConfiguration")}</Button>
            </>
          ) : null}
        </div>
      </div>}
      {runtime.isPending || (active !== "images" && (definitions.isPending || clusters.isPending)) ? (
        <p role="status" className="py-8 text-sm text-muted-foreground">
          {t("runtime.runtimeSettingsPage.loadingRuntimeEnvironments")}</p>
      ) : runtime.isError ||
        (active !== "images" && (definitions.isError || clusters.isError)) ||
        !ready ||
        !value ||
        !value.agents ? (
        <div role="alert" className="flex items-center gap-3 py-6 text-sm">
          <span>{t("runtime.runtimeSettingsPage.unableToLoadCompleteRuntimeConfigurationOr")}</span>
          <Button variant="outline" size="sm" onClick={() => void refresh()}>
            {t("task.taskConversationArchive.reload")}</Button>
        </div>
      ) : active === "clusters" ? (
        <RuntimeProviderCatalog
          clusters={clusters.data ?? []}
          definitions={definitions.data ?? []}
          catalog={runtime.data}
          onCluster={(cluster, editing = false) =>
            setDrawer({ cluster, editing })
          }
          onRuntime={selectTab}
        />
      ) : active === "images" ? (
        <RuntimeImageCatalog value={value} onSave={saveImages} />
      ) : (
        <div className="grid min-w-0 gap-6">
          <RuntimeClusterMembers
            kind={active}
            catalog={value}
            clusters={clusters.data ?? []}
            editing={Boolean(draft)}
            pending={save.isPending}
            onBeginEdit={beginEdit}
            onChange={change}
            onCluster={(cluster) =>
              setDrawer({ cluster, editing: false })
            }
          />
          <RuntimeConfiguration
            kind={active}
            value={value}
            editing={Boolean(draft)}
            pending={save.isPending}
            onChange={change}
            onImages={() => selectTab("images")}
          />
          <p className="border-t border-border pt-4 text-xs text-muted-foreground">
            {active === "agents"
              ? t("runtime.runtimeSettingsPage.appliesToNewCloudInstancesForFusion")
              : t("runtime.runtimeSettingsPage.valueConfigurationAppliesToNewInstancesExisting", { value1: runtimeKindLabel(active, t) })}
          </p>
        </div>
      )}
      {save.isError && (
        <div
          role="alert"
          className="flex flex-wrap items-center gap-3 text-sm text-destructive"
        >
          <span>
            {t("runtime.runtimeProviderCatalog.unableToSave")}{formatTranslatedError(t, save.error, "runtime.runtimeProviderCatalog.tryAgain")}
            {t("runtime.runtimeSettingsPage.yourCurrentDraftIsPreserved")}</span>
          <Button
            variant="outline"
            size="sm"
            disabled={save.isPending}
            onClick={() => {
              discard();
              void runtime.refetch();
            }}
          >
            {t("runtime.runtimeSettingsPage.discardDraftAndLoadLatestConfiguration")}</Button>
        </div>
      )}
      {drawer && (
        <ProviderClusterDrawer
          key={`${drawer.cluster?.id ?? "new"}:${drawer.editing}`}
          cluster={drawer.cluster}
          definitions={definitions.data ?? []}
          editingInitially={drawer.editing}
          fallbackFocusRef={clusterToolbar}
          onClose={() => setDrawer(null)}
          onSaved={(cluster) => {
            client.setQueryData<SandboxProviderInstance[]>(
              ["sandbox-catalog", "instances"],
              (rows) =>
                rows?.some((row) => row.id === cluster.id)
                  ? rows.map((row) => (row.id === cluster.id ? cluster : row))
                  : [...(rows ?? []), cluster],
            );
            void client.invalidateQueries({
              queryKey: ["sandbox-catalog", "instances"],
            });
          }}
        />
      )}
      <Dialog
        open={Boolean(pendingTab)}
        layer="nested"
        title={t("runtime.runtimeSettingsPage.discardUnsavedConfiguration")}
        closeDisabled={save.isPending}
        onClose={() => setPendingTab(null)}
        footer={
          <>
            <Button variant="outline" onClick={() => setPendingTab(null)}>
              {t("runtime.runtimeSettingsPage.keepEditing")}</Button>
            <Button
              onClick={() => {
                const next = pendingTab;
                setPendingTab(null);
                discard();
                if (next) updateTab(next);
              }}
            >
              {t("runtime.runtimeSettingsPage.discardChanges")}</Button>
          </>
        }
      >
        <p className="text-sm leading-6 text-muted-foreground">
          {t("runtime.runtimeSettingsPage.switchingTabsDiscardsTheCurrentDraftSaved")}</p>
      </Dialog>
      {guard.confirmation}
    </>
  );
  return <div data-slot="runtime-settings-page" data-runtime-tab={active} className={active === "images" ? "grid w-full min-w-0 gap-0" : "grid w-full min-w-0 gap-6"}>
    {active === "agents" ? <Tabs activationMode="manual" value={concurrencyTab ? "concurrency" : "environment"} className="grid min-w-0 gap-6" onValueChange={next => { const search = new URLSearchParams(params); if (next === "concurrency") search.set("automationTab", next); else search.delete("automationTab"); setParams(search); }}>
      <TabsList aria-label={t("product.automations")} variant="underline"><TabsTrigger value="environment" variant="underline">{t("agents.term.environment")}</TabsTrigger><TabsTrigger value="concurrency" variant="underline">{t("agents.flows.concurrencyPolicy")}</TabsTrigger></TabsList>
      <TabsContent value="environment" className="grid min-w-0 gap-6">{content}</TabsContent>
      <TabsContent value="concurrency"><AutomationConcurrencySettings /></TabsContent>
    </Tabs> : content}
  </div>;
}
