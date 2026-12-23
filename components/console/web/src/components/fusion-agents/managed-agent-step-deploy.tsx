import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import type { AutopilotChannelConfig, AutopilotIMChannelBinding, AutopilotManagedAgent } from "../../api/generated/models";
import { listEnterpriseProviders, useCurrentIdentity } from "../../lib/auth-api";
import type { RunEnvironment } from "../../lib/fusion-agents/contract";
import { PageSection } from "../product/page";
import { Dialog } from "../ui/dialog";
import { useI18n } from "../use-i18n";
import { ChannelNavigation } from "./deploy/channel-navigation";
import { IMChannelForm, type ChannelDetail } from "./deploy/im-channel-form";
import { isEnterpriseIMEnabled } from "./deploy/im-platform-helpers";
import { IM_PLATFORMS } from "./deploy/im-platforms";
import { OpenApiChannelForm } from "./deploy/openapi-channel-form";
import { RuntimeSettings } from "./deploy/runtime-settings";

export function ManagedAgentStepDeploy({ workspaceId, draft, environments, onPatch, onAgentUpdated, onEnsureDraftSaved, onOpenEnvironmentDialog, detail }: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  environments: RunEnvironment[];
  onPatch: (patch: Partial<AutopilotManagedAgent>) => void;
  onAgentUpdated: (agent: AutopilotManagedAgent) => void;
  onEnsureDraftSaved?: () => Promise<AutopilotManagedAgent | null>;
  onOpenEnvironmentDialog: () => void;
  detail?: ChannelDetail;
}) {
  const { t } = useI18n();
  const [activeChannel, setActiveChannel] = useState("openapi");
  const [dialogChannel, setDialogChannel] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const identity = useCurrentIdentity();
  const organizationId = identity.data?.workspaceMemberships?.find((membership) => membership.workspaceId === workspaceId)?.organizationId ?? "";
  const enterpriseProviders = useQuery({
    queryKey: ["enterprise-providers", organizationId || "default"],
    queryFn: () => listEnterpriseProviders(organizationId),
    enabled: !identity.isPending, retry: false, staleTime: 60_000,
  });
  const bindings = new Map<string, AutopilotIMChannelBinding>((draft.channels.imBindings ?? []).map((binding) => [binding.provider, binding]));
  const enabledProviderIds = new Set((enterpriseProviders.data ?? []).filter(isEnterpriseIMEnabled).map((provider) => provider.id));
  const visiblePlatforms = IM_PLATFORMS.filter((platform) => enabledProviderIds.has(platform.id) || bindings.has(platform.id));
  const effectiveActiveChannel = activeChannel === "openapi" || visiblePlatforms.some((platform) => platform.id === activeChannel)
    ? activeChannel : "openapi";
  const selectedChannel = detail ? dialogChannel : effectiveActiveChannel;
  const platform = IM_PLATFORMS.find((item) => item.id === selectedChannel);
  const patchChannels = (patch: Partial<AutopilotChannelConfig>) => onPatch({ channels: { ...draft.channels, ...patch } });
  const formDetail = detail ? { dirty: detail.dirty, onBusyChange: (value: boolean) => { setBusy(value); detail.onBusyChange(value); }, onSaveDraft: detail.onSaveDraft, savePending: detail.savePending } : undefined;
  const imForm = <IMChannelForm workspaceId={workspaceId} draft={draft} platform={platform}
    binding={platform ? bindings.get(platform.id) : undefined} orgEnabled={Boolean(platform && enabledProviderIds.has(platform.id))}
    orgLoading={identity.isPending || enterpriseProviders.isPending || enterpriseProviders.isFetching}
    orgError={Boolean(identity.isError || enterpriseProviders.isError)} detail={formDetail}
    onPatchChannels={patchChannels} onEnsureDraftSaved={onEnsureDraftSaved} onAgentUpdated={onAgentUpdated} onUnavailableUnbound={() => setDialogChannel(null)} />;
  const navigation = <ChannelNavigation workspaceId={workspaceId} platforms={visiblePlatforms} bindings={bindings}
    enabledProviderIds={enabledProviderIds} openApiEnabled={Boolean(draft.channels.openApiEnabled)} activeChannel={effectiveActiveChannel}
    loading={identity.isPending || enterpriseProviders.isPending} error={enterpriseProviders.isError}
    onRetry={() => void enterpriseProviders.refetch()} detail={Boolean(detail)} busy={busy}
    onSelect={detail ? setDialogChannel : setActiveChannel} />;
  const runtime = <RuntimeSettings workspaceId={workspaceId} draft={draft} environments={environments} onPatch={onPatch}
    onOpenEnvironmentDialog={onOpenEnvironmentDialog} detail={Boolean(detail)} busy={busy} />;

  if (detail) {
    const title = dialogChannel === "openapi" ? t("autopilot.editor.openApiTab") : platform ? t(platform.labelKey) : "";
    return <div className="grid gap-6">
      {navigation}
      {runtime}
      {dialogChannel && <Dialog open title={t("managedChannels.dialogTitle", { name: title })} busy={busy} closeDisabled={busy}
        onClose={() => setDialogChannel(null)} className="w-[min(48rem,calc(100vw-2rem))]">
        {dialogChannel === "openapi"
          ? <OpenApiChannelForm workspaceId={workspaceId} draft={draft} onPatchChannels={patchChannels} nested />
          : imForm}
      </Dialog>}
    </div>;
  }
  return <div className="grid gap-6">
    <PageSection title={t("autopilot.editor.intakeTitle")} description={t("autopilot.editor.intakeDesc")}>
      <div className="grid gap-4 @3xl:grid-cols-[14rem_minmax(0,1fr)]">
        {navigation}
        <div className="grid content-start gap-4 rounded-lg border border-border bg-muted/10 p-4">
          {effectiveActiveChannel === "openapi" && <OpenApiChannelForm workspaceId={workspaceId} draft={draft} onPatchChannels={patchChannels} />}
          {imForm}
        </div>
      </div>
    </PageSection>
    {runtime}
  </div>;
}
