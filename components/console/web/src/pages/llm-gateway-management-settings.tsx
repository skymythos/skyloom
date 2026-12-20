import { useCallback, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMaaSNavigation } from "./use-maas-navigation";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { deleteLLMGateway, getLLMGateways } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { invalidateLLMModelConsumers } from "../lib/llm-gateway-cache";
import type { LLMGateway } from "../lib/types";
import { useI18n } from "../components/use-i18n";
import { PageField, PageFormField, PageSection, PageState } from "../components/product/page";
import { SelectControl } from "../components/ui/select";
import { AlertDialog } from "../components/ui/alert-dialog";
import { Button } from "../components/ui/button";
import { LLMGatewayConnectionEditor } from "./llm-gateway-connection-editor";
import { LLMGatewaySettingsPage } from "./llm-gateway-settings-page";
import { useOnboardingScope } from "./use-onboarding-scope";
import { BuiltinMaaSPlatformSection, useMaaSPlatformStatus } from "./maas-integration-section";

export function LLMGatewayManagementSettings({ visible = true }: { visible?: boolean } = {}) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const identity = useCurrentIdentity();
  const role = identity.data;
  const platformAdmin = role?.platformRole === "admin" || !role?.platformRole && Boolean(role?.isAdmin || role?.isSystemAdmin);
  const maas = useMaaSPlatformStatus(role?.userId ?? "", platformAdmin);
  const allowed = role?.platformRole === "admin" || role?.platformRole === "operations" || !role?.platformRole && (role?.isAdmin || role?.isSystemAdmin);
  const gateways = useQuery({ queryKey: ["admin", "llm-gateways"], queryFn: getLLMGateways, enabled: Boolean(allowed), retry: false });
  const { params, changeView } = useMaaSNavigation();
  const [editor, setEditor] = useState<LLMGateway | "new">();
  const [deleting, setDeleting] = useState<LLMGateway>();
  const [modelDirty, setModelDirty] = useState(false);
  const acceptModelDraft = useCallback((_id: string, dirty: boolean) => setModelDirty(dirty), []);
  const actionButton = useRef<HTMLButtonElement>(null);
  const bindScope = useOnboardingScope(role?.userId ?? "");
  const remove = useMutation({ mutationFn: async (gateway: LLMGateway) => {
    const guard = bindScope(); guard();
    if (client.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== role?.userId) throw new Error("onboarding_scope_changed");
    await deleteLLMGateway({ gatewayId: gateway.id, expectedRevision: gateway.revision });
    guard();
    if (client.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== role?.userId) throw new Error("onboarding_scope_changed");
    return gateway.id;
  }, onSuccess: id => {
    const remaining = (client.getQueryData<LLMGateway[]>(["admin", "llm-gateways"]) ?? []).filter(value => value.id !== id);
    client.setQueryData<LLMGateway[]>(["admin", "llm-gateways"], remaining);
    if (params.get("gatewayId") === id) changeView({ gatewayId: remaining[0]?.id ?? "" });
    invalidateLLMModelConsumers(client);
    setDeleting(undefined);
  } });
  if (identity.isPending || allowed && gateways.isPending) return <PageState kind="loading" title={t("common.loading")} />;
  if (!allowed || !role) return <PageState kind="error" title={t("settings.embeddingGatewaySettingsPage.platformOperationsPermissionRequired")} />;
  if (gateways.isError) return <PageState kind="error" title={t("settings.llmGatewaySettingsPage.unableToLoadLlmGatewayConfigurationTryAgainLater")} action={<Button variant="outline" onClick={() => void gateways.refetch()}>{t("common.retry")}</Button>} />;
  const values = gateways.data ?? [];
  const selected = params.get("gatewayId");
  const gateway = selected ? values.find(value => value.id === selected) : values[0];
  const managed = Boolean(maas.data?.selected && maas.data.gatewayId === gateway?.id);
  if (selected && !gateway) return <PageState kind="error" title={t("settings.console.gatewayUnavailable")} action={<Button variant="outline" onClick={() => changeView({ gatewayId: values[0]?.id ?? "" })}>{t("settings.maas.viewGateway")}</Button>} />;
  const deletionBlocked = Boolean(deleting && (deleting.models.length || modelDirty));
  const closeEditor = () => { setEditor(undefined); actionButton.current?.focus(); };
  return <div className="min-w-0" data-slot="llm-gateway-management">
    <BuiltinMaaSPlatformSection userId={role.userId} enabled={platformAdmin} draftDirty={modelDirty || Boolean(editor)} />
    {values.length > 1 && <PageFormField className="mb-5 max-w-md" label={t("maas.connections.gateway")}><SelectControl ariaLabel={t("maas.connections.gateway")} placeholder={t("maas.connections.gateway")} value={gateway?.id ?? ""} disabled={modelDirty || Boolean(editor)} options={values.map(value => ({ value: value.id, label: value.name }))} onChange={id => changeView({ gatewayId: id })} /></PageFormField>}
    {gateway ? <>
      <PageSection variant="plain" title={gateway.name} actions={<>
        <span className="text-xs text-muted-foreground">{t(gateway.enabled === false ? "settings.maas.disabledStatus" : "settings.maas.enabledStatus")}</span>
        <Button ref={actionButton} variant="outline" size="sm" disabled={modelDirty || managed} aria-label={t("settings.maas.editNamedGateway", { name: gateway.name })} onClick={() => setEditor(gateway)}><Pencil className="size-3.5" />{t("settings.maas.editGateway")}</Button>
        <Button variant="ghost" size="icon" disabled={managed} aria-label={t("settings.maas.deleteNamedGateway", { name: gateway.name })} onClick={() => { remove.reset(); setDeleting(gateway); }}><Trash2 className="size-3.5" /></Button>
      </>}>
        <PageField label={t("settings.llmGatewaySettingsPage.gatewayUrl")}><span className="whitespace-normal break-all font-mono">{gateway.baseUrl}</span></PageField>
        {modelDirty && <p className="mt-2 text-xs text-muted-foreground">{t("settings.maas.saveModelsBeforeConnection")}</p>}
      </PageSection>
      <LLMGatewaySettingsPage key={gateway.id} embedded gatewayId={gateway.id} gatewayView="models" allowEmptyModels onGatewayDraftChange={acceptModelDraft} />
    </> : <PageState kind="empty" title={t("settings.maas.noGateways")} description={t("settings.maas.addGatewayFirst")} action={<Button ref={actionButton} size="sm" onClick={() => setEditor("new")}><Plus className="size-3.5" />{t("settings.maas.addGateway")}</Button>} />}
    {editor && <LLMGatewayConnectionEditor visible={visible} key={editor === "new" ? "new" : editor.id} gateway={editor === "new" ? undefined : editor} ownerId={role.userId} onClose={closeEditor} onSaved={value => { changeView({ gatewayId: value.id }); closeEditor(); }} />}
    <AlertDialog open={Boolean(deleting) && visible} title={t("settings.maas.deleteGateway")} description={t(deletionBlocked ? "settings.maas.gatewayHasModels" : "settings.maas.deleteGatewayHelp")} cancelLabel={t("common.cancel")} actionLabel={t("settings.maas.deleteGateway")} busy={remove.isPending} actionDisabled={deletionBlocked} fallbackFocusRef={actionButton} onCancel={() => setDeleting(undefined)} onAction={() => { if (deleting && !deletionBlocked && !remove.isPending) remove.mutate(deleting); }}>
      {remove.isError && <p role="alert" className="text-xs text-destructive">{formatError(remove.error, "settings.maas.deleteFailed")}</p>}
    </AlertDialog>
  </div>;
}
