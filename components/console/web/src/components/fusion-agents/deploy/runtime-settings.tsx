import { useQuery } from "@tanstack/react-query";
import { Box, BrainCircuit, Plus } from "lucide-react";
import type { AutopilotManagedAgent } from "../../../api/generated/models";
import type { RunEnvironment } from "../../../lib/fusion-agents/contract";
import { getSandboxRuntimeOptions } from "../../../lib/http-api";
import { PageFormField, PageSection } from "../../product/page";
import { Button } from "../../ui/button";
import { SelectControl } from "../../ui/select";
import { Switch } from "../../ui/switch";
import { useI18n } from "../../use-i18n";

const NONE_ENV = "__none__";

export function RuntimeSettings({ workspaceId, draft, environments, onPatch, onOpenEnvironmentDialog, detail = false, busy = false }: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  environments: RunEnvironment[];
  onPatch: (patch: Partial<AutopilotManagedAgent>) => void;
  onOpenEnvironmentDialog: () => void;
  detail?: boolean;
  busy?: boolean;
}) {
  const { t } = useI18n();
  const runtimeCatalog = useQuery({
    queryKey: ["sandbox-runtime-options", workspaceId],
    queryFn: () => getSandboxRuntimeOptions(workspaceId),
    enabled: Boolean(workspaceId), retry: false, staleTime: 60_000,
  });
  const selectedEnv = environments.find((environment) => environment.id === draft.environmentId);
  const boundImage = selectedEnv?.runtimeImageId
    ? (runtimeCatalog.data?.images ?? []).find((image) => image.id === selectedEnv.runtimeImageId)
    : undefined;
  const environmentControl = (
    <SelectControl ariaLabel={t("autopilot.editor.environment")} placeholder={t("autopilot.editor.environmentNone")}
      value={draft.environmentId || NONE_ENV} disabled={busy}
      options={[
        { value: NONE_ENV, label: t("autopilot.editor.environmentNone") },
        ...environments.map((environment) => ({ value: environment.id, label: environment.name })),
      ]}
      onChange={(value) => onPatch({ environmentId: value === NONE_ENV ? "" : value })} />
  );
  const createEnvironment = (
    <Button type="button" variant="outline" size="sm" disabled={busy} onClick={onOpenEnvironmentDialog}>
      <Plus className="size-3.5" aria-hidden="true" />{t("autopilot.editor.envCreate")}
    </Button>
  );
  const imagePreview = selectedEnv?.runtimeImageId
    ? t("autopilot.editor.envBoundImagePreview", { image: boundImage?.image ?? selectedEnv.runtimeImageId })
    : t("autopilot.editor.envDefaultImagePreview");
  const memoryControl = (
    <Switch checked={Boolean(draft.memory.extractSharedInsights)} disabled={busy}
      aria-label={t("autopilot.editor.extractSharedInsights")}
      onCheckedChange={(value) => onPatch({ memory: { ...draft.memory, extractSharedInsights: value } })} />
  );

  if (detail) {
    return (
      <PageSection variant="plain" title={t("managedChannels.runtimeTitle")}>
        <div className="divide-y divide-border rounded-lg border border-border">
          <div className="flex items-start gap-3 p-4">
            <Box className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
            <div className="grid min-w-0 flex-1 gap-2">
              <span className="text-sm font-medium text-foreground">{t("autopilot.editor.environment")}</span>
              <div className="flex flex-wrap items-center gap-2"><div className="min-w-40 flex-1">{environmentControl}</div>{createEnvironment}</div>
              <p className="break-all font-mono text-xs text-muted-foreground">{imagePreview}</p>
            </div>
          </div>
          <div className="flex items-center gap-3 p-4">
            <BrainCircuit className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium text-foreground">{t("managedChannels.memoryTitle")}</p>
              <p className="text-xs text-muted-foreground">{t("managedChannels.memoryDescription")}</p>
            </div>
            {memoryControl}
          </div>
        </div>
      </PageSection>
    );
  }
  return (
    <PageSection title={t("autopilot.editor.envAndMemoryTitle")} description={t("autopilot.editor.envAndMemoryDesc")}>
      <div className="grid gap-4">
        <div className="grid gap-2">
          <div className="flex flex-wrap items-end gap-2">
            <div className="min-w-64 flex-1"><PageFormField label={t("autopilot.editor.environment")}>{environmentControl}</PageFormField></div>
            {createEnvironment}
          </div>
          <p className="font-mono text-xs text-muted-foreground">{imagePreview}</p>
        </div>
        <div className="flex items-center justify-between gap-4 border-t border-border pt-4">
          <span className="text-sm font-medium text-foreground">{t("autopilot.editor.extractSharedInsights")}</span>{memoryControl}
        </div>
      </div>
    </PageSection>
  );
}
