import { useRef, useState, type ReactNode } from "react";
import { AlertTriangle, ChevronDown, Globe2, PlugZap, Search, ShieldCheck, Sparkles, Users, X } from "lucide-react";
import { useI18n } from "./use-i18n";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { SelectionPopover, PopoverAnchor, SelectionPopoverContent, PopoverTrigger } from "./ui/popover";
import { Switch } from "./ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { PageFormField, PageFormGrid } from "./product/page";
import type { AgentCapabilityOption } from "../pages/agent-capability-data";
import type { FusionManagedCapabilityRef } from "../pages/fusion-managed-role";
import type { MarketplaceVisibility } from "../lib/types";
import {
  capabilityReferenceKey,
  capabilityRefsToStringRefs,
  directCapabilityRefs,
  directCapabilityValues,
  formatCapabilityRefString,
  resolveCapabilityOptionMatch,
  sameCapabilityReference,
  scopeLabel,
  stringRefsToCapabilityRefs,
  type CapabilityRefFormat,
  type DirectCapabilityRef,
} from "./capabilities/capability-reference-utils";

export {
  capabilityReferenceKey,
  capabilityRefsToStringRefs,
  directCapabilityRefs,
  directCapabilityValues,
  formatCapabilityRefString,
  resolveCapabilityOptionMatch,
  sameCapabilityReference,
  scopeLabel,
  stringRefsToCapabilityRefs,
  type CapabilityRefFormat,
  type DirectCapabilityRef,
};

type Kind = FusionManagedCapabilityRef["kind"];
type ScopeFilter = "all" | MarketplaceVisibility;

export const scopes: ScopeFilter[] = ["all", "workspace", "public"];
const scopeIcons = { workspace: Users, public: Globe2 };
export const kindLabels = { skill: "Skills", mcp: "MCP" };

export type CapabilitySelectionProps = {
  value: FusionManagedCapabilityRef[];
  onChange: (value: FusionManagedCapabilityRef[]) => void;
  disabled?: boolean;
};

export type SelectorProps = CapabilitySelectionProps & {
  kind: Kind;
  options: AgentCapabilityOption[];
  loading: boolean;
  failed: boolean;
  onRetry: () => void;
  idPrefix?: string;
  itemWarning?: (option: AgentCapabilityOption) => string | undefined;
};

export function AgentCapabilitySelect({
  kind,
  value,
  onChange,
  options,
  disabled,
  loading,
  failed,
  onRetry,
  idPrefix = "agent-capability",
  itemWarning,
}: SelectorProps) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [scope, setScope] = useState<ScopeFilter>("all");
  const trigger = useRef<HTMLButtonElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const selected = value.filter(ref => ref.kind === kind);
  const matches = options.filter(option =>
    option.kind === kind &&
    `${option.name} ${option.displayName} ${option.description} ${option.owner} ${option.builtin ? t("catalog.marketplacePublisher.builtin") : ""}`
      .toLocaleLowerCase()
      .includes(query.trim().toLocaleLowerCase()),
  );
  function changeOpen(next: boolean) {
    setOpen(next);
    if (!next) {
      setQuery("");
      setScope("all");
    }
  }
  function remove(ref: FusionManagedCapabilityRef) {
    onChange(value.filter(item => capabilityReferenceKey(item) !== capabilityReferenceKey(ref)));
    trigger.current?.focus({ preventScroll: true });
  }
  function select(ref: FusionManagedCapabilityRef, checked: boolean) {
    const matchedOption = resolveCapabilityOptionMatch(options, ref)?.option;
    const others = value.filter(item => {
      if (sameCapabilityReference(item, ref)) return false;
      if (matchedOption && resolveCapabilityOptionMatch([matchedOption], item)) return false;
      return true;
    });
    onChange(checked ? [...others, ref] : others);
  }
  return (
    <SelectionPopover open={open && !disabled} onOpenChange={changeOpen}>
      <PopoverAnchor asChild>
        <div
          data-slot="capability-multi-select"
          data-kind={kind}
          onClick={event => {
            if (!disabled && event.target === event.currentTarget) changeOpen(true);
          }}
          className="flex min-h-10 min-w-0 flex-wrap items-center gap-1 rounded-xl border border-input bg-background p-1"
        >
          {selected.map(ref => {
            const matched = resolveCapabilityOptionMatch(options, ref);
            return (
              <CapabilityTag
                key={capabilityReferenceKey(ref)}
                reference={ref}
                option={matched?.option}
                outdated={matched?.outdated}
                onSyncLatest={
                  !disabled && matched?.outdated && matched.option.reference
                    ? () => select(matched.option.reference!, true)
                    : undefined
                }
                disabled={disabled}
                onRemove={() => remove(ref)}
              />
            );
          })}
          <PopoverTrigger asChild>
            <Button
              ref={trigger}
              type="button"
              disabled={disabled}
              variant="ghost"
              size="sm"
              className="min-w-24 flex-1 justify-between"
              aria-label={t("agentCreate.selectCapability", { kind: kindLabels[kind] })}
            >
              <span className="truncate font-normal text-muted-foreground">
                {selected.length ? t("agentCreate.continue") : t("agentCreate.selectCapability", { kind: kindLabels[kind] })}
              </span>
              <ChevronDown aria-hidden="true" className="size-3.5" />
            </Button>
          </PopoverTrigger>
        </div>
      </PopoverAnchor>
      <SelectionPopoverContent
        align="start"
        side="bottom"
        aria-label={t("agentCreate.selectCapability", { kind: kindLabels[kind] })}
        className="flex w-112 flex-col gap-0 overflow-hidden p-0"
        onOpenAutoFocus={event => {
          event.preventDefault();
          search.current?.focus();
        }}
      >
        <div className="relative shrink-0 border-b border-border p-2">
          <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-4 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            ref={search}
            aria-label={t("agentCreate.searchCapability", { kind: kindLabels[kind] })}
            placeholder={t("agentCreate.searchCapability", { kind: kindLabels[kind] })}
            className="pl-8"
            value={query}
            onChange={event => setQuery(event.target.value)}
          />
        </div>
        <CapabilityScopeOptions
          kind={kind}
          scope={scope}
          onScopeChange={setScope}
          options={matches}
          value={value}
          onSelect={select}
          loading={loading}
          failed={failed}
          onRetry={onRetry}
          idPrefix={idPrefix}
          itemWarning={itemWarning}
        />
        <footer className="flex shrink-0 items-center justify-between gap-3 border-t border-border px-3 py-2">
          <span role="status" className="text-xs text-muted-foreground">
            {t("agentCreate.selectedCount", { count: selected.length })}
          </span>
          <Button type="button" variant="ghost" size="sm" onClick={() => changeOpen(false)}>
            {t("agentCreate.done")}
          </Button>
        </footer>
      </SelectionPopoverContent>
    </SelectionPopover>
  );
}

export function StackedCapabilitySelectors({
  options,
  value,
  onChange,
  disabled,
  loading,
  failed,
  onRetry,
  idPrefix = "capability",
  skillHint,
  mcpHint,
  itemWarning,
}: CapabilitySelectionProps & {
  options: AgentCapabilityOption[];
  loading: boolean;
  failed: boolean;
  onRetry: () => void;
  idPrefix?: string;
  skillHint?: ReactNode;
  mcpHint?: ReactNode;
  itemWarning?: (option: AgentCapabilityOption) => string | undefined;
}) {
  const hints: Record<Kind, ReactNode | undefined> = { skill: skillHint, mcp: mcpHint };
  return (
    <PageFormGrid columns={1}>
      {(["skill", "mcp"] as const).map(kind => (
        <PageFormField key={kind} label={kindLabels[kind]} hint={hints[kind]}>
          <AgentCapabilitySelect
            kind={kind}
            options={options}
            value={value}
            onChange={onChange}
            disabled={disabled}
            loading={loading}
            failed={failed}
            onRetry={onRetry}
            idPrefix={idPrefix}
            itemWarning={itemWarning}
          />
        </PageFormField>
      ))}
    </PageFormGrid>
  );
}

function CapabilityTag({
  reference,
  option,
  outdated,
  onSyncLatest,
  disabled,
  onRemove,
}: {
  reference: FusionManagedCapabilityRef;
  option?: AgentCapabilityOption;
  outdated?: boolean;
  onSyncLatest?: () => void;
  disabled?: boolean;
  onRemove: () => void;
}) {
  const { t } = useI18n();
  const Icon = option ? scopeIcons[option.scope] : ShieldCheck;
  const name = option?.displayName ?? reference.name;
  const title = option
    ? `${name} · ${scopeLabel(t, option.scope)} · ${option.owner}${outdated && option.reference ? ` · ${reference.version} → ${option.reference.version}` : ""}`
    : t("agentCreate.unavailable");
  return (
    <Badge tone="muted" className="max-w-full min-w-0 gap-1 pr-0.5 font-normal" title={title}>
      <Icon aria-hidden="true" className="size-3 shrink-0" />
      <span className="truncate">{name}</span>
      {outdated && option?.reference && (
        <span className="shrink-0 text-3xs text-muted-foreground">{reference.version}</span>
      )}
      {onSyncLatest && (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="h-5 px-1 text-3xs text-primary"
          onClick={onSyncLatest}
        >
          {t("environment.bindings.updateCapabilityLatest")}
        </Button>
      )}
      {!option && <AlertTriangle className="size-3 shrink-0 text-warning" aria-label={t("agentCreate.unavailable")} />}
      <Button
        type="button"
        variant="ghost"
        size="xs"
        disabled={disabled}
        aria-label={t("agentCreate.removeCapability", { kind: kindLabels[reference.kind], name })}
        onClick={onRemove}
      >
        <X aria-hidden="true" className="size-3" />
      </Button>
    </Badge>
  );
}

function CapabilityScopeOptions({
  kind,
  scope,
  onScopeChange,
  options,
  value,
  onSelect,
  loading,
  failed,
  onRetry,
  idPrefix,
  itemWarning,
}: {
  kind: Kind;
  scope: ScopeFilter;
  onScopeChange: (scope: ScopeFilter) => void;
  options: AgentCapabilityOption[];
  value: FusionManagedCapabilityRef[];
  onSelect: (ref: FusionManagedCapabilityRef, checked: boolean) => void;
  loading: boolean;
  failed: boolean;
  onRetry: () => void;
  idPrefix: string;
  itemWarning?: (option: AgentCapabilityOption) => string | undefined;
}) {
  const { t } = useI18n();
  return (
    <Tabs value={scope} onValueChange={next => onScopeChange(next as ScopeFilter)} className="flex min-h-0 flex-1 flex-col">
      <TabsList variant="underline" aria-label={t("agentCreate.capabilityScopes", { kind: kindLabels[kind] })} className="w-full shrink-0 gap-4 px-3">
        {scopes.map(item => (
          <TabsTrigger variant="underline" key={item} value={item}>
            {scopeLabel(t, item)}
            <span className="text-2xs font-normal text-muted-foreground">{options.filter(option => item === "all" || option.scope === item).length}</span>
          </TabsTrigger>
        ))}
      </TabsList>
      {scopes.map(item => (
        <TabsContent key={item} value={item} className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          {loading ? (
            <p role="status" className="px-4 py-8 text-center text-xs text-muted-foreground">
              {t("agentCreate.capabilitiesLoading")}
            </p>
          ) : failed ? (
            <div className="grid justify-items-center gap-2 px-4 py-8">
              <p role="alert" className="text-xs text-destructive">
                {t("agentCreate.capabilitiesFailed")}
              </p>
              <Button type="button" variant="outline" size="sm" onClick={onRetry}>
                {t("agentCreate.retry")}
              </Button>
            </div>
          ) : (
            <>
              <div role="group" aria-label={`${scopeLabel(t, item)} ${kindLabels[kind]}`} className="grid max-h-64 overflow-y-auto overscroll-contain px-2">
                {options
                  .filter(option => item === "all" || option.scope === item)
                  .map(option => (
                    <CapabilityOptionRow
                      key={option.key}
                      option={option}
                      selected={Boolean(option.reference && value.some(ref => Boolean(resolveCapabilityOptionMatch([option], ref))))}
                      conflict={
                        option.kind === "skill" &&
                        value.some(
                          ref =>
                            ref.kind === "skill" &&
                            ref.name === option.name &&
                            !resolveCapabilityOptionMatch([option], ref),
                        )
                      }
                      onSelect={onSelect}
                      idPrefix={idPrefix}
                      warning={itemWarning?.(option)}
                    />
                  ))}
              </div>
              {!options.some(option => item === "all" || option.scope === item) && (
                <p role="status" className="px-4 py-8 text-center text-xs text-muted-foreground">
                  {t("agentCreate.capabilitiesEmpty")}
                </p>
              )}
            </>
          )}
        </TabsContent>
      ))}
    </Tabs>
  );
}

function CapabilityOptionRow({
  option,
  selected,
  conflict,
  onSelect,
  idPrefix,
  warning,
}: {
  option: AgentCapabilityOption;
  selected: boolean;
  conflict: boolean;
  onSelect: (ref: FusionManagedCapabilityRef, checked: boolean) => void;
  idPrefix: string;
  warning?: string;
}) {
  const { t } = useI18n();
  const Icon = option.kind === "skill" ? Sparkles : PlugZap;
  const reason =
    option.unavailableReason === "unsupported"
      ? "agentCreate.unsupported"
      : option.unavailableReason === "draft"
        ? "agentCreate.unreleased"
        : option.unavailableReason === "shadowed"
          ? "agentCreate.shadowed"
          : "agentCreate.unavailable";
  const inputId = `${idPrefix}-${option.key}`;
  return (
    <label htmlFor={inputId} className="flex min-w-0 cursor-pointer items-center gap-3 border-b border-border/60 px-1 py-3 last:border-b-0">
      <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground">
        <Icon aria-hidden="true" className="size-4" />
      </span>
      <span className="grid min-w-0 flex-1 gap-1">
        <span className="flex min-w-0 items-center gap-2">
          <strong className="truncate text-xs font-medium">{option.displayName}</strong>
          <span className="shrink-0 text-2xs text-muted-foreground">
            {scopeLabel(t, option.scope)} · {option.builtin ? t("catalog.marketplacePublisher.builtin") : option.owner}
          </span>
        </span>
        <span className="truncate text-2xs text-muted-foreground" title={option.description}>
          {option.description}
        </span>
        {option.personalParametersRequired && <span className="text-2xs text-warning">{t("agentCreate.parametersRequired")}</span>}
        {!option.reference && <span className="text-2xs text-warning">{t(reason)}</span>}
        {warning && <span className="text-2xs text-warning">{warning}</span>}
        {conflict && <span className="text-2xs text-warning">{t("agentCreate.skillConflict")}</span>}
      </span>
      <Switch
        id={inputId}
        size="sm"
        aria-label={option.displayName}
        disabled={!option.reference || conflict}
        checked={selected}
        onCheckedChange={checked => {
          if (option.reference) onSelect(option.reference, checked);
        }}
      />
    </label>
  );
}
