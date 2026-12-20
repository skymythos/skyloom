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
import type { MarketplaceAssetScope, MarketplaceVisibility } from "../lib/types";
import type { Translator } from "../lib/i18n";

type Kind = FusionManagedCapabilityRef["kind"];
type ScopeFilter = "all" | MarketplaceVisibility;
export type CapabilityRefFormat = "automation" | "worknode";

export const scopes: ScopeFilter[] = ["all", "workspace", "public"];
const scopeIcons = { workspace: Users, public: Globe2 };
export const kindLabels = { skill: "Skills", mcp: "MCP" };

export type CapabilitySelectionProps = {
  value: FusionManagedCapabilityRef[];
  onChange: (value: FusionManagedCapabilityRef[]) => void;
  disabled?: boolean;
};

/** 引用比较包含来源资产，切换筛选或目录短暂失效均不能丢弃原引用。 */
export function capabilityReferenceKey(ref: FusionManagedCapabilityRef): string {
  return JSON.stringify([ref.kind, ref.name, ref.version, ref.digest, "assetId" in ref ? ref.assetId : undefined]);
}

/** 托管智能体草稿反序列化仅保留 kind/assetId/version 时，仍应与目录完整引用匹配。 */
export function sameCapabilityReference(a: FusionManagedCapabilityRef, b: FusionManagedCapabilityRef): boolean {
  if (capabilityReferenceKey(a) === capabilityReferenceKey(b)) return true;
  if (a.kind !== b.kind || !a.assetId || a.assetId !== b.assetId || a.version !== b.version) return false;
  return !a.digest || !b.digest;
}

export function scopeLabel(t: Translator, scope: "all" | MarketplaceAssetScope): string {
  const keys = { all: "agentCreate.scopeAll", workspace: "agentCreate.scopeTeam", public: "agentCreate.scopePublic" } as const;
  return t(keys[scope]);
}

export function formatCapabilityRefString(ref: FusionManagedCapabilityRef, format: CapabilityRefFormat): string {
  if (format === "automation") {
    return `${ref.kind}/${ref.assetId ?? ref.name}@${ref.version}`;
  }
  if (ref.kind === "mcp" && ref.assetId) {
    return `${ref.assetId}@${ref.version}`;
  }
  return `${ref.name}@${ref.version}`;
}

function parseFallbackRef(raw: string, fallbackKind: Kind, format: CapabilityRefFormat): FusionManagedCapabilityRef {
  if (format === "automation") {
    const slash = raw.indexOf("/");
    const kind = slash > 0 && (raw.slice(0, slash) === "skill" || raw.slice(0, slash) === "mcp")
      ? (raw.slice(0, slash) as Kind)
      : fallbackKind;
    const body = slash > 0 ? raw.slice(slash + 1) : raw;
    const at = body.lastIndexOf("@");
    const id = at > 0 ? body.slice(0, at) : body;
    const version = at > 0 ? body.slice(at + 1) : "0.0.0";
    return { kind, assetId: id, name: id, version, digest: `sha256:${"0".repeat(64)}` };
  }
  const at = raw.lastIndexOf("@");
  const id = at > 0 ? raw.slice(0, at) : raw;
  const version = at > 0 ? raw.slice(at + 1) : "latest";
  const isUuid = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i.test(id);
  return { kind: fallbackKind, ...(fallbackKind === "mcp" && isUuid ? { assetId: id } : {}), name: id, version, digest: `sha256:${"0".repeat(64)}` };
}

export function stringRefsToCapabilityRefs(
  values: readonly string[] | undefined,
  kind: Kind,
  options: readonly AgentCapabilityOption[],
  format: CapabilityRefFormat,
): FusionManagedCapabilityRef[] {
  return (values ?? []).map(raw => {
    const matched = options.find(option => {
      if (option.kind !== kind || !option.reference) return false;
      if (format === "worknode" && kind === "mcp") {
        return (
          formatCapabilityRefString(option.reference, "worknode") === raw ||
          `${option.name}@${option.reference.version}` === raw ||
          `${option.reference.assetId ?? option.name}@latest` === raw ||
          option.name === raw
        );
      }
      return formatCapabilityRefString(option.reference, format) === raw;
    });
    return matched?.reference ?? parseFallbackRef(raw, kind, format);
  });
}

export function capabilityRefsToStringRefs(refs: readonly FusionManagedCapabilityRef[], format: CapabilityRefFormat): string[] {
  return [...new Set(refs.map(ref => formatCapabilityRefString(ref, format)))];
}

export type DirectCapabilityRef = FusionManagedCapabilityRef & { originalRef?: string; allowedTools?: string[] };

export function directCapabilityRefs(values: readonly string[], kind: Kind, options: readonly AgentCapabilityOption[], format: CapabilityRefFormat, allowed: Record<string, string[] | undefined> | undefined): DirectCapabilityRef[] {
  return stringRefsToCapabilityRefs(values, kind, options, format).map((reference, index) => ({
    ...reference,
    originalRef: values[index],
    ...(allowed?.[values[index]] !== undefined ? { allowedTools: allowed[values[index]] } : {}),
  }));
}

export function directCapabilityValues(refs: readonly DirectCapabilityRef[], format: CapabilityRefFormat) {
  const allowed: Record<string, string[]> = {};
  const strings = refs.map(ref => {
    const raw = ref.originalRef ?? formatCapabilityRefString(ref, format);
    if (ref.kind === "mcp" && ref.allowedTools !== undefined) allowed[raw] = ref.allowedTools;
    return raw;
  });
  return { strings: [...new Set(strings)], allowed: Object.keys(allowed).length ? allowed : undefined };
}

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
    const others = value.filter(item => capabilityReferenceKey(item) !== capabilityReferenceKey(ref));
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
          {selected.map(ref => (
            <CapabilityTag
              key={capabilityReferenceKey(ref)}
              reference={ref}
              option={options.find(option => option.reference && capabilityReferenceKey(option.reference) === capabilityReferenceKey(ref))}
              disabled={disabled}
              onRemove={() => remove(ref)}
            />
          ))}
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
  disabled,
  onRemove,
}: {
  reference: FusionManagedCapabilityRef;
  option?: AgentCapabilityOption;
  disabled?: boolean;
  onRemove: () => void;
}) {
  const { t } = useI18n();
  const Icon = option ? scopeIcons[option.scope] : ShieldCheck;
  const name = option?.displayName ?? reference.name;
  const title = option ? `${name} · ${scopeLabel(t, option.scope)} · ${option.owner}` : t("agentCreate.unavailable");
  return (
    <Badge tone="muted" className="max-w-full min-w-0 gap-1 pr-0.5 font-normal" title={title}>
      <Icon aria-hidden="true" className="size-3 shrink-0" />
      <span className="truncate">{name}</span>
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
                      selected={Boolean(option.reference && value.some(ref => capabilityReferenceKey(ref) === capabilityReferenceKey(option.reference!)))}
                      conflict={
                        option.kind === "skill" &&
                        value.some(ref => ref.kind === "skill" && ref.name === option.name && (!option.reference || capabilityReferenceKey(ref) !== capabilityReferenceKey(option.reference)))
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
