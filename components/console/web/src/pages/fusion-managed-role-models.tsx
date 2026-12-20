import { ModelIcon } from "../components/model-icon";
import { useI18n } from "../components/use-i18n";
import { useQuery } from "@tanstack/react-query";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { listManagedRoleModels } from "../lib/http-api";
import type { FusionManagedRole } from "./fusion-managed-role";

export function FusionManagedRoleModels({ workspaceId, role, onChange, showHeading = true }: {
  workspaceId: string;
  role: FusionManagedRole;
  onChange: (value: FusionManagedRole) => void;
  showHeading?: boolean;
}) { const { t } = useI18n();
  const models = useQuery({
    queryKey: ["managed-role-default-models", workspaceId],
    queryFn: () => listManagedRoleModels(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const key = role.defaultModel ? JSON.stringify([role.defaultModel.gatewayId, role.defaultModel.model]) : "none";
  const options = (models.data?.models ?? []).map((item) => ({
    value: JSON.stringify([item.modelRef.gatewayId, item.modelRef.model]),
    label: item.displayName,
    icon: <ModelIcon modelId={item.modelId} iconBrand={item.iconBrand} />,
  }));
  const unavailable = Boolean(role.defaultModel && models.data && !options.some((item) => item.value === key));
  return <section className="grid min-w-0 gap-4" aria-label={t("catalog.fusionManagedRoleModels.modelSuggestions")}>
    {showHeading && <h3 className="text-sm font-semibold">{t("catalog.fusionManagedRoleModels.modelSuggestions")}</h3>}
    <div className="grid w-full min-w-0 max-w-xl gap-2">
      <span className="text-xs font-medium">{t("catalog.fusionManagedRoleModels.generalDefaultModel")}</span>
      <SelectControl
        ariaLabel={t("catalog.fusionManagedRoleModels.generalDefaultModel")}
        placeholder={t("catalog.fusionManagedRoleModels.selectGeneralModel")}
        value={key}
        disabled={models.isPending || models.isError}
        options={[{ value: "none", label: t("catalog.fusionManagedRoleModels.unspecifiedUseTheExecutionContextSDefault") }, ...options, ...(role.defaultModel && !options.some((item) => item.value === key) ? [{ value: key, label: t("catalog.fusionManagedRoleModels.configured", { value0: role.defaultModel.model }) }] : [])]}
        onChange={(selected) => {
          const model = models.data?.models.find((item) => JSON.stringify([item.modelRef.gatewayId, item.modelRef.model]) === selected);
          onChange({ ...role, defaultModel: model?.modelRef });
        }}
      />
      {models.isPending && <p role="status" className="text-xs text-muted-foreground">{t("catalog.fusionManagedRoleModels.loadingGeneralModels")}</p>}
      {unavailable && <p role="status" className="text-xs text-warning">{t("catalog.fusionManagedRoleModels.theConfiguredGeneralModelIsUnavailableChangeOrClear")}</p>}
      {models.isError && <div className="flex flex-wrap items-center gap-2"><p role="alert" className="text-xs text-destructive">{t("catalog.fusionManagedRoleModels.unableToLoadGeneralModelsSavedSuggestionsArePreserved")}</p><Button type="button" variant="outline" size="sm" onClick={() => void models.refetch()}>{t("catalog.fusionManagedRoleModels.retryLoadingGeneralModels")}</Button></div>}
    </div>
  </section>;
}
