import { useState, type ReactNode } from "react";
import { ChevronDown, Search } from "lucide-react";
import { useI18n } from "../components/use-i18n";
import { ModelIcon } from "../components/model-icon";
import { PageDisclosureSection, PageSearch } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Checkbox } from "../components/ui/checkbox";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../components/ui/disclosure";
import { modelBrand, modelIconBrandOptions } from "../lib/model-brand";
import type { ModelProtocol } from "../lib/types";

export type OnboardingCatalogItem = { modelId: string; selected: boolean; protocols: ModelProtocol[] };

export function gatewayModelSeries(modelId: string): string {
  const brand = modelBrand(modelId);
  if (brand === "openai" && /(?:^|\/)gpt-/i.test(modelId)) return "GPT";
  return modelIconBrandOptions.find(option => option.value === brand)?.label ?? "other";
}

export function OnboardingGatewayCatalog({ items, search, onSearch, disabled, loading, discovered, openModel, onOpenModel, onToggle, renderFields, manual }: {
  items: OnboardingCatalogItem[];
  search: string;
  onSearch: (value: string) => void;
  disabled: boolean;
  loading: boolean;
  discovered: boolean;
  openModel: string | null;
  onOpenModel: (id: string | null) => void;
  onToggle: (modelId: string) => void;
  renderFields: (modelId: string) => ReactNode;
  manual: ReactNode;
}) {
  const { t } = useI18n();
  const [closed, setClosed] = useState<string[]>([]);
  const query = search.trim().toLowerCase();
  const groups = new Map<string, OnboardingCatalogItem[]>();
  for (const item of items) {
    const series = gatewayModelSeries(item.modelId);
    if (query && !`${series} ${item.modelId}`.toLowerCase().includes(query)) continue;
    const models = groups.get(series);
    if (models) models.push(item);
    else groups.set(series, [item]);
  }
  return <div className="grid gap-3" data-slot="onboarding-gateway-catalog">
    {items.length > 0 && <PageSearch className="w-full" label={t("settings.llmGatewaySettingsPage.searchModels")} placeholder={t("settings.llmGatewaySettingsPage.searchModelIds")} value={search} disabled={disabled} onChange={event => onSearch(event.target.value)} />}
    {items.length === 0 ? <div role="status" className="flex items-start gap-3 bg-muted/40 px-4 py-5 text-xs leading-5 text-muted-foreground"><Search className="mt-0.5 size-4 shrink-0" aria-hidden="true" /><p>{t(loading ? "settings.modelSettings.discoveringModels" : discovered ? "settings.modelSettings.noDiscoveredModels" : "onboarding.gateway.empty")}</p></div> : <div role="region" aria-label={t("settings.modelSettings.candidateModels")} tabIndex={0} className="max-h-128 overflow-y-auto overscroll-contain border-y border-border outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">
      {[...groups].sort(([left], [right]) => left === "other" ? 1 : right === "other" ? -1 : left.localeCompare(right)).map(([series, models]) => <DisclosureRoot key={series} open={!!query || !closed.includes(series)} onOpenChange={open => setClosed(current => open ? current.filter(value => value !== series) : [...current, series])}>
        <DisclosureTrigger disabled={!!query} className="group sticky top-0 z-10 flex min-h-10 w-full items-center justify-between gap-3 border-b border-border bg-muted px-3 text-xs outline-none hover:bg-surface-hover focus-visible:ring-3 focus-visible:ring-focus-soft">
          <span className="flex items-center gap-2"><strong className="font-semibold">{series === "other" ? t("chat.modelSettings.other") : series}</strong><span className="text-muted-foreground">{t("onboarding.gateway.modelCount", { count: models.length })}</span></span><ChevronDown className="size-3.5 group-data-[state=open]:rotate-180" aria-hidden="true" />
        </DisclosureTrigger>
        <DisclosureContent>{[...models.filter(model => model.selected), ...models.filter(model => !model.selected)].map(model => <div key={model.modelId} className="border-b border-border last:border-b-0">
          <div className="flex min-h-12 items-center gap-3 px-3 py-2">
            <Checkbox aria-label={t("settings.modelSettings.selectCandidate", { modelId: model.modelId })} checked={model.selected} disabled={disabled} onCheckedChange={() => onToggle(model.modelId)} />
            <ModelIcon modelId={model.modelId} />
            <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-1"><span className="break-all font-mono text-xs">{model.modelId}</span><span className={`text-xs ${model.selected && model.protocols.length === 0 ? "text-destructive" : "text-muted-foreground"}`}>{model.protocols.join(" · ") || t("modelRuntime.protocolsRequired")}</span></span>
            {model.selected && <Button type="button" variant="ghost" disabled={disabled} aria-expanded={openModel === model.modelId} aria-label={t("settings.llmGatewaySettingsPage.editModel", { value0: model.modelId })} onClick={() => onOpenModel(openModel === model.modelId ? null : model.modelId)}>{t("settings.modelSettings.configure")}<ChevronDown className={`size-3.5 ${openModel === model.modelId ? "rotate-180" : ""}`} aria-hidden="true" /></Button>}
          </div>
          {model.selected && openModel === model.modelId && <div className="border-t border-border bg-muted/20 px-4 py-3">{renderFields(model.modelId)}</div>}
        </div>)}</DisclosureContent>
      </DisclosureRoot>)}
      {groups.size === 0 && <p role="status" className="px-3 py-5 text-xs text-muted-foreground">{t("settings.llmGatewaySettingsPage.noMatchingDisabledModels")}</p>}
    </div>}
    <p className="text-xs text-muted-foreground">{t("onboarding.gateway.discoveryNotice")}</p>
    <PageDisclosureSection title={t("onboarding.gateway.manual")} summary={t("onboarding.gateway.manualHelp")}>{manual}</PageDisclosureSection>
  </div>;
}
