import { useId, useRef, useState, type ReactNode } from "react";
import { AlertTriangle, PlugZap, Sparkles } from "lucide-react";
import { useI18n } from "../use-i18n";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Input } from "../ui/input";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "../ui/popover";
import { SelectControl } from "../ui/select";
import { Tabs, TabsList, TabsTrigger } from "../ui/tabs";
import {
  capabilityReferenceKey,
  sameCapabilityReference,
  scopeLabel,
  scopes,
  kindLabels,
  type CapabilitySelectionProps,
  type DirectCapabilityRef,
} from "../capability-multi-select";
import type { AgentCapabilityOption } from "../../pages/agent-capability-data";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";
import type { MarketplaceVisibility } from "../../lib/types";

type Kind = FusionManagedCapabilityRef["kind"];
type ScopeFilter = "all" | MarketplaceVisibility;

export function CapabilityPicker({
  value,
  onChange,
  options,
  loading,
  failed,
  onRetry,
  disabled,
  kinds = ["skill", "mcp"],
  initialKind,
  renderMcpTools,
  itemWarning,
}: CapabilitySelectionProps & {
  options: AgentCapabilityOption[];
  loading: boolean;
  failed: boolean;
  onRetry: () => void;
  kinds?: Array<"skill" | "mcp">;
  initialKind?: "skill" | "mcp";
  renderMcpTools?: (reference: FusionManagedCapabilityRef, update: (next: FusionManagedCapabilityRef) => void) => ReactNode;
  itemWarning?: (option: AgentCapabilityOption) => string | undefined;
}) {
  const { t } = useI18n();
  const idPrefix = useId();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<FusionManagedCapabilityRef[]>([]);
  const [kind, setKind] = useState<Kind>(initialKind && kinds.includes(initialKind) ? initialKind : (kinds[0] ?? "skill"));
  const [query, setQuery] = useState("");
  const [scope, setScope] = useState<ScopeFilter>("all");
  const [selectedOnly, setSelectedOnly] = useState(false);
  const search = useRef<HTMLInputElement>(null);
  const removed = useRef<FusionManagedCapabilityRef[]>([]);
  const selectedRef = (reference: FusionManagedCapabilityRef) => draft.find((ref) => sameCapabilityReference(ref, reference));
  const conflict = (option: AgentCapabilityOption, refs = draft) =>
    option.kind === "skill" &&
    refs.some(
      (ref) =>
        ref.kind === "skill" &&
        ref.name === option.name &&
        (!option.reference || !sameCapabilityReference(ref, option.reference)),
    );
  const matches = options.filter(
    (option) =>
      option.kind === kind &&
      (scope === "all" || option.scope === scope) &&
      `${option.name} ${option.displayName} ${option.description} ${option.owner}`
        .toLocaleLowerCase()
        .includes(query.trim().toLocaleLowerCase()) &&
      (!selectedOnly || Boolean(option.reference && selectedRef(option.reference))),
  );
  const missing = draft.filter(
    (ref) =>
      ref.kind === kind &&
      !options.some((option) => option.reference && sameCapabilityReference(ref, option.reference)) &&
      `${ref.name} ${ref.assetId ?? ""}`.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()) &&
      scope === "all",
  );
  const restore = (reference: FusionManagedCapabilityRef) =>
    removed.current.find((ref) => sameCapabilityReference(ref, reference)) ??
    value.find((ref) => sameCapabilityReference(ref, reference)) ??
    reference;
  const setSelection = (reference: FusionManagedCapabilityRef, checked: boolean) =>
    setDraft((current) => {
      if (checked)
        return current.some((ref) => sameCapabilityReference(ref, reference)) ? current : [...current, restore(reference)];
      const existing = current.find((ref) => sameCapabilityReference(ref, reference));
      if (existing) removed.current = [existing, ...removed.current.filter((ref) => !sameCapabilityReference(ref, reference))];
      return current.filter((ref) => !sameCapabilityReference(ref, reference));
    });
  function changeOpen(next: boolean) {
    if (next) {
      setDraft(value);
      removed.current = [];
      setKind(initialKind && kinds.includes(initialKind) ? initialKind : (kinds[0] ?? "skill"));
      setQuery("");
      setScope("all");
      setSelectedOnly(false);
    }
    setOpen(next);
  }
  const selectable = matches.filter(
    (option) => option.reference && (Boolean(selectedRef(option.reference)) || !conflict(option)),
  );
  const selectedCount = selectable.filter((option) => option.reference && selectedRef(option.reference)).length;
  const bulkChecked = selectedCount === 0 ? false : selectedCount === selectable.length ? true : "indeterminate";
  const visibleValue = value.filter((ref) => kinds.includes(ref.kind));
  return (
    <div className="grid min-w-0 justify-items-start gap-2">
      {visibleValue.length > 0 && (
        <div className="flex min-w-0 flex-wrap gap-1">
          {visibleValue.map((ref) => {
            const option = options.find((item) => item.reference && sameCapabilityReference(item.reference, ref));
            const allowedTools = (ref as DirectCapabilityRef).allowedTools;
            const policies = ref.toolPolicies && Object.keys(ref.toolPolicies).length;
            const detail =
              ref.kind !== "mcp"
                ? ""
                : allowedTools !== undefined
                  ? ` · ${allowedTools.length ? t("mcp.allowedTools.badgeCount", { count: allowedTools.length }) : t("mcp.allowedTools.badgeNone")}`
                  : policies
                    ? ` · ${t("agentCreate.customPolicies", { count: policies })}`
                    : "";
            return (
              <Badge
                key={capabilityReferenceKey(ref)}
                tone="muted"
                title={option ? `${scopeLabel(t, option.scope)} · ${option.owner}` : t("agentCreate.unavailable")}
              >
                {option?.displayName ?? ref.name}
                {detail}
                {!option && <AlertTriangle className="ml-1 size-3 text-warning" aria-label={t("agentCreate.unavailable")} />}
              </Badge>
            );
          })}
        </div>
      )}
      <SelectionPopover open={open && !disabled} onOpenChange={changeOpen}>
        <PopoverTrigger asChild>
          <Button
            type="button"
            variant="outline"
            disabled={disabled}
            aria-label={
              kinds.length === 1
                ? t("agentCreate.selectCapability", { kind: kindLabels[kinds[0]] })
                : t("agentCreate.capabilities")
            }
          >
            {kinds.length === 1
              ? t("agentCreate.selectCapability", { kind: kindLabels[kinds[0]] })
              : t("agentCreate.capabilities")}{" "}
            · {t("agentCreate.selectedCount", { count: visibleValue.length })}
          </Button>
        </PopoverTrigger>
        <SelectionPopoverContent
          align="start"
          className="flex w-160 max-w-full flex-col gap-0 overflow-hidden p-0"
          aria-label={t("agentCreate.capabilities")}
          onOpenAutoFocus={(event) => {
            event.preventDefault();
            search.current?.focus();
          }}
        >
          <div className="grid shrink-0 gap-2 border-b border-border p-3">
            <div className="flex min-w-0 items-center gap-2">
              <Input
                ref={search}
                aria-label={t("agentCreate.searchCapability", { kind: kindLabels[kind] })}
                placeholder={t("agentCreate.searchCapability", { kind: kindLabels[kind] })}
                value={query}
                onChange={(event) => setQuery(event.target.value)}
              />
              <SelectControl
                ariaLabel={t("agentCreate.sourceFilter")}
                placeholder={t("agentCreate.sourceFilter")}
                value={scope}
                options={scopes.map((item) => ({ value: item, label: scopeLabel(t, item) }))}
                onChange={(next) => setScope(next as ScopeFilter)}
                width="auto"
                triggerClassName="min-w-28 shrink-0"
              />
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              {kinds.length > 1 ? (
                <Tabs value={kind} onValueChange={(next) => setKind(next as Kind)}>
                  <TabsList>
                    {kinds.map((item) => (
                      <TabsTrigger key={item} value={item}>
                        {kindLabels[item]} · {draft.filter((ref) => ref.kind === item).length}
                      </TabsTrigger>
                    ))}
                  </TabsList>
                </Tabs>
              ) : (
                <strong className="text-xs">{kindLabels[kind]}</strong>
              )}
              <label className="flex items-center gap-1 text-xs">
                <Checkbox checked={selectedOnly} onCheckedChange={(checked) => setSelectedOnly(checked === true)} />
                {t("agentCreate.selectedOnly")}
              </label>
            </div>
            <label className="flex items-center gap-2 text-xs">
              <Checkbox
                checked={bulkChecked}
                disabled={loading || failed || selectable.length === 0}
                onCheckedChange={(checked) =>
                  setDraft((current) => {
                    if (checked !== true) {
                      const selected = current.filter((ref) =>
                        selectable.some((option) => option.reference && sameCapabilityReference(ref, option.reference)),
                      );
                      removed.current = [
                        ...selected,
                        ...removed.current.filter((ref) => !selected.some((item) => sameCapabilityReference(ref, item))),
                      ];
                      return current.filter((ref) => !selected.some((item) => sameCapabilityReference(ref, item)));
                    }
                    const next = [...current];
                    for (const option of selectable)
                      if (
                        option.reference &&
                        !next.some((ref) => sameCapabilityReference(ref, option.reference!)) &&
                        !conflict(option, next)
                      )
                        next.push(restore(option.reference));
                    return next;
                  })
                }
              />
              {t("agentCreate.selectVisible")}
            </label>
          </div>
          <div className="min-h-0 overflow-y-auto overscroll-contain px-3">
            {loading ? (
              <p role="status" className="p-4 text-xs">
                {t("agentCreate.capabilitiesLoading")}
              </p>
            ) : failed ? (
              <div className="grid gap-2 p-4">
                <p role="alert" className="text-xs text-destructive">
                  {t("agentCreate.capabilitiesFailed")}
                </p>
                <Button type="button" size="sm" onClick={onRetry}>
                  {t("agentCreate.retry")}
                </Button>
              </div>
            ) : (
              <>
                {matches.map((option) => {
                  const reference = option.reference && selectedRef(option.reference);
                  const blocked = !reference && conflict(option);
                  const reason =
                    option.unavailableReason === "unsupported"
                      ? "agentCreate.unsupported"
                      : option.unavailableReason === "draft"
                        ? "agentCreate.unreleased"
                        : option.unavailableReason === "shadowed"
                          ? "agentCreate.shadowed"
                          : "agentCreate.unavailable";
                  const Icon = option.kind === "skill" ? Sparkles : PlugZap;
                  return (
                    <div key={option.key} className="border-b border-border/60 py-3">
                      <label className="flex min-w-0 items-start gap-3">
                        <Checkbox
                          id={`${idPrefix}-${option.key}`}
                          aria-label={option.displayName}
                          checked={Boolean(reference)}
                          disabled={!option.reference || blocked}
                          onCheckedChange={(checked) => option.reference && setSelection(option.reference, checked === true)}
                        />
                        <Icon aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                        <span className="grid min-w-0 flex-1 gap-1">
                          <span className="break-words text-xs font-medium">{option.displayName}</span>
                          <span className="break-words text-2xs text-muted-foreground">
                            {scopeLabel(t, option.scope)} ·{" "}
                            {option.builtin ? t("catalog.marketplacePublisher.builtin") : option.owner}
                            {option.reference && ` · ${option.reference.version}`}
                          </span>
                          <span className="break-words text-2xs text-muted-foreground">{option.description}</span>
                          {option.personalParametersRequired && (
                            <span className="text-2xs text-warning">{t("agentCreate.parametersRequired")}</span>
                          )}
                          {!option.reference && <span className="text-2xs text-warning">{t(reason)}</span>}
                          {blocked && <span className="text-2xs text-warning">{t("agentCreate.skillConflict")}</span>}
                          {itemWarning?.(option) && <span className="text-2xs text-warning">{itemWarning(option)}</span>}
                        </span>
                      </label>
                      {reference?.kind === "mcp" && (
                        <div className="mt-2">
                          {renderMcpTools?.(reference, (next) =>
                            setDraft((current) => current.map((ref) => (sameCapabilityReference(ref, reference) ? next : ref))),
                          )}
                        </div>
                      )}
                    </div>
                  );
                })}
                {missing.map((ref) => (
                  <div key={capabilityReferenceKey(ref)} className="grid gap-2 border-b border-border/60 py-3">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs">
                        {ref.name} · {t("agentCreate.unavailable")}
                      </span>
                      <Button type="button" variant="ghost" size="xs" onClick={() => setSelection(ref, false)}>
                        {t("agentCreate.removeCapability", { kind: kindLabels[ref.kind], name: ref.name })}
                      </Button>
                    </div>
                    {ref.kind === "mcp" &&
                      renderMcpTools?.(ref, (next) =>
                        setDraft((current) => current.map((item) => (sameCapabilityReference(item, ref) ? next : item))),
                      )}
                  </div>
                ))}
                {matches.length === 0 && missing.length === 0 && (
                  <div className="grid justify-items-start gap-2 p-4">
                    <p role="status" className="text-xs">
                      {t("agentCreate.capabilitiesEmpty")}
                    </p>
                    {(query || scope !== "all" || selectedOnly) && (
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        onClick={() => {
                          setQuery("");
                          setScope("all");
                          setSelectedOnly(false);
                        }}
                      >
                        {t("feedback.filteredEmpty.clear")}
                      </Button>
                    )}
                  </div>
                )}
              </>
            )}
          </div>
          <footer className="flex shrink-0 items-center justify-between gap-2 border-t border-border p-3">
            <span className="text-xs">
              {t("agentCreate.selectedCount", { count: draft.filter((ref) => kinds.includes(ref.kind)).length })}
            </span>
            <div className="flex gap-2">
              <Button type="button" variant="ghost" size="sm" onClick={() => changeOpen(false)}>
                {t("common.cancel")}
              </Button>
              <Button
                type="button"
                size="sm"
                onClick={() => {
                  onChange(draft);
                  setOpen(false);
                }}
              >
                {t("agentCreate.done")}
              </Button>
            </div>
          </footer>
        </SelectionPopoverContent>
      </SelectionPopover>
    </div>
  );
}
