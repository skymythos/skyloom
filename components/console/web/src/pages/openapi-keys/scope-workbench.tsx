import { useMemo, useState } from "react";
import { X } from "lucide-react";
import type { OpenApiKeyGrant, OpenApiKeyGrantInput, OpenApiKeyScope, OpenApiKeyScopeCatalogItem, OpenApiKeyScopeOption } from "../../lib/openapi-keys-api";
import { cn } from "../../lib/utils";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Input } from "../../components/ui/input";
import { RadioGroup, RadioGroupItem } from "../../components/ui/radio-group";
import { useI18n } from "../../components/use-i18n";

type GrantMode = "none" | "workspace" | "selected";

export interface ScopeDraftState {
  mode: GrantMode;
  resourceIds: string[];
}

export type ScopeDraftMap = Partial<Record<OpenApiKeyScope, ScopeDraftState>>;

export function buildInitialDraftGrants(
  items: readonly OpenApiKeyScopeCatalogItem[],
  initialGrants?: readonly OpenApiKeyGrant[],
  prefill?: { scope?: string; resourceType?: string; resourceId?: string },
): ScopeDraftMap {
  const map: ScopeDraftMap = {};
  for (const item of items) {
    map[item.scope] = { mode: "none", resourceIds: [] };
  }
  if (initialGrants) {
    for (const grant of initialGrants) {
      map[grant.scope] = grant.resourceType === "workspace"
        ? { mode: "workspace", resourceIds: [] }
        : { mode: "selected", resourceIds: [...(grant.resourceIds ?? [])] };
    }
  } else if (prefill?.scope && map[prefill.scope as OpenApiKeyScope]) {
    const scope = prefill.scope as OpenApiKeyScope;
    const item = items.find((entry) => entry.scope === scope);
    if (prefill.resourceId && item && (!prefill.resourceType || prefill.resourceType === item.resourceType)) {
      map[scope] = { mode: "selected", resourceIds: [prefill.resourceId] };
    } else if (prefill.resourceType === "workspace") {
      map[scope] = { mode: "workspace", resourceIds: [] };
    } else {
      map[scope] = { mode: "selected", resourceIds: [] };
    }
  }
  return map;
}

export function findFirstInvalidScope(
  items: readonly OpenApiKeyScopeCatalogItem[],
  draft: ScopeDraftMap,
): OpenApiKeyScopeCatalogItem | null {
  for (const item of items) {
    const state = draft[item.scope];
    if (state?.mode === "selected" && state.resourceIds.length === 0) {
      return item;
    }
  }
  return null;
}

export function draftGrantsToPayload(
  items: readonly OpenApiKeyScopeCatalogItem[],
  draft: ScopeDraftMap,
): OpenApiKeyGrantInput[] {
  const grants: OpenApiKeyGrantInput[] = [];
  for (const item of items) {
    const state = draft[item.scope];
    if (!state || state.mode === "none") continue;
    grants.push(
      state.mode === "workspace"
        ? { scope: item.scope, resourceType: "workspace" }
        : { scope: item.scope, resourceType: item.resourceType, resourceIds: state.resourceIds },
    );
  }
  return grants;
}

export function ScopeWorkbench({
  items,
  draft,
  activeScope,
  onActiveScopeChange,
  onDraftChange,
  disabled = false,
}: {
  items: readonly OpenApiKeyScopeCatalogItem[];
  draft: ScopeDraftMap;
  activeScope: OpenApiKeyScope;
  onActiveScopeChange: (scope: OpenApiKeyScope) => void;
  onDraftChange: (next: ScopeDraftMap) => void;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  const [scopeQuery, setScopeQuery] = useState("");
  const [resourceQuery, setResourceQuery] = useState("");

  const activeItem = useMemo(
    () => items.find((item) => item.scope === activeScope) ?? items[0],
    [activeScope, items],
  );

  const filteredScopes = useMemo(() => {
    const q = scopeQuery.trim().toLocaleLowerCase();
    if (!q) return items;
    return items.filter((item) =>
      `${item.label} ${item.scope} ${item.endpoints.join(" ")}`.toLocaleLowerCase().includes(q),
    );
  }, [items, scopeQuery]);

  const groupedScopes = useMemo(() => ([
    { domain: "autopilot", label: t("openApiKeys.domainAutopilot"), items: filteredScopes.filter((i) => i.domain === "autopilot") },
    { domain: "automation", label: t("openApiKeys.domainAutomation"), items: filteredScopes.filter((i) => i.domain === "automation") },
    { domain: "knowledge", label: t("openApiKeys.domainKnowledge"), items: filteredScopes.filter((i) => i.domain === "knowledge") },
  ].filter((group) => group.items.length > 0)), [filteredScopes, t]);

  const enabledItems = useMemo(
    () => items.filter((item) => (draft[item.scope]?.mode ?? "none") !== "none"),
    [draft, items],
  );

  if (!activeItem) return null;

  const currentDraft = draft[activeItem.scope] ?? { mode: "none", resourceIds: [] };
  const optionById = new Map<string, OpenApiKeyScopeOption>(activeItem.options.map((opt) => [opt.id, opt]));

  const filteredOptions = activeItem.options.filter((opt) => {
    const q = resourceQuery.trim().toLocaleLowerCase();
    if (!q) return true;
    return `${opt.name} ${opt.id}`.toLocaleLowerCase().includes(q);
  });

  const visibleIds = filteredOptions.map((opt) => opt.id);
  const selectedVisibleCount = visibleIds.filter((id) => currentDraft.resourceIds.includes(id)).length;
  const allVisibleSelected = visibleIds.length > 0 && selectedVisibleCount === visibleIds.length;
  const someVisibleSelected = selectedVisibleCount > 0 && selectedVisibleCount < visibleIds.length;

  const setScopeDraft = (scope: OpenApiKeyScope, nextState: ScopeDraftState) => {
    onDraftChange({ ...draft, [scope]: nextState });
  };

  const toggleResource = (id: string) => {
    const exists = currentDraft.resourceIds.includes(id);
    const resourceIds = exists
      ? currentDraft.resourceIds.filter((entry) => entry !== id)
      : [...currentDraft.resourceIds, id];
    setScopeDraft(activeItem.scope, { mode: "selected", resourceIds });
  };

  const toggleSelectAllVisible = () => {
    if (allVisibleSelected) {
      const visibleSet = new Set(visibleIds);
      setScopeDraft(activeItem.scope, {
        mode: "selected",
        resourceIds: currentDraft.resourceIds.filter((id) => !visibleSet.has(id)),
      });
      return;
    }
    const merged = new Set(currentDraft.resourceIds);
    for (const id of visibleIds) merged.add(id);
    setScopeDraft(activeItem.scope, { mode: "selected", resourceIds: [...merged] });
  };

  return (
    <div className="@container space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          {enabledItems.map((item) => (
            <Button
              key={item.scope}
              type="button"
              size="sm"
              variant={item.scope === activeItem.scope ? "default" : "outline"}
              onClick={() => { onActiveScopeChange(item.scope); setResourceQuery(""); }}
            >
              {item.label}
              <span className="font-mono text-2xs opacity-80">
                {draft[item.scope]?.mode === "workspace"
                  ? t("openApiKeys.scopeStatusAll")
                  : `${draft[item.scope]?.resourceIds.length ?? 0}`}
              </span>
            </Button>
          ))}
        </div>
        <span className="text-xs text-muted-foreground">
          {t("openApiKeys.scopeSummaryCount", { enabled: enabledItems.length, total: items.length })}
        </span>
      </div>

      <div className="grid min-w-0 grid-cols-1 overflow-hidden rounded-xl border border-border bg-background @2xl:grid-cols-[260px_minmax(0,1fr)]">
        <aside aria-label={t("openApiKeys.scopeSection")} className="flex flex-col border-b border-border bg-surface-subtle/40 @2xl:border-r @2xl:border-b-0">
          <div className="border-b border-border p-3">
            <Input
              value={scopeQuery}
              onChange={(event) => setScopeQuery(event.target.value)}
              placeholder={t("openApiKeys.scopeSearchPlaceholder")}
              aria-label={t("openApiKeys.scopeSearchPlaceholder")}
              className="h-8 text-xs"
            />
          </div>
          <nav className="space-y-3 p-2">
            {groupedScopes.map((group) => (
              <div key={group.domain} className="space-y-1">
                <p className="px-2 pt-1 text-2xs font-semibold tracking-wide text-muted-foreground">
                  {group.label}
                </p>
                {group.items.map((item) => {
                  const state = draft[item.scope] ?? { mode: "none", resourceIds: [] };
                  const isActive = item.scope === activeItem.scope;
                  const statusText = state.mode === "none"
                    ? t("openApiKeys.scopeStatusNone")
                    : state.mode === "workspace"
                      ? t("openApiKeys.scopeStatusAll")
                      : state.resourceIds.length > 0
                        ? t("openApiKeys.scopeStatusSelected", { count: state.resourceIds.length })
                        : t("openApiKeys.scopeStatusMissing");
                  const statusTone = state.mode === "none"
                    ? "muted"
                    : state.mode === "workspace"
                      ? "info"
                      : state.resourceIds.length > 0
                        ? "success"
                        : "warning";
                  return (
                    <Button
                      key={item.scope}
                      type="button"
                      variant="ghost"
                      onClick={() => { onActiveScopeChange(item.scope); setResourceQuery(""); }}
                      className={cn(
                        "flex h-auto w-full items-start justify-between gap-2 rounded-md border-l-2 px-2.5 py-2 text-left font-normal transition-colors",
                        isActive
                          ? "border-l-console-action bg-surface-selected text-foreground hover:bg-surface-selected"
                          : "border-l-transparent text-foreground hover:bg-muted/70",
                      )}
                    >
                      <div className="min-w-0">
                        <div className="whitespace-normal break-words text-xs font-medium">{item.label}</div>
                        <code data-allow-truncate="" className="block truncate font-mono text-2xs text-muted-foreground">{item.scope}</code>
                      </div>
                      <Badge tone={statusTone} className="shrink-0">{statusText}</Badge>
                    </Button>
                  );
                })}
              </div>
            ))}
          </nav>
        </aside>

        <section className="flex min-w-0 flex-col gap-4 p-4">
          <div className="space-y-1.5 border-b border-border pb-3">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-sm font-semibold text-foreground">{activeItem.label}</h3>
              <code className="rounded-sm bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground">
                {activeItem.scope}
              </code>
            </div>
            <p className="text-xs leading-5 text-muted-foreground">{activeItem.description}</p>
            <div className="flex flex-wrap gap-1.5 pt-1">
              {activeItem.endpoints.map((ep) => (
                <code key={ep} className="rounded-sm border border-border bg-surface-subtle px-1.5 py-0.5 font-mono text-2xs text-muted-foreground">
                  {ep}
                </code>
              ))}
            </div>
          </div>

          <RadioGroup
            aria-label={t("openApiKeys.grantModeAria")}
            value={currentDraft.mode}
            disabled={disabled}
            onValueChange={(next) => {
              const mode = next as GrantMode;
              setScopeDraft(activeItem.scope, {
                mode,
                resourceIds: mode === "selected" ? currentDraft.resourceIds : [],
              });
            }}
            className="grid grid-cols-3 gap-2"
          >
            {([
              { value: "none", title: t("openApiKeys.modeNoneTitle"), desc: t("openApiKeys.modeNoneDesc") },
              { value: "workspace", title: t("openApiKeys.modeAllTitle"), desc: t("openApiKeys.modeAllDesc") },
              { value: "selected", title: t("openApiKeys.modeSelectedTitle"), desc: t("openApiKeys.modeSelectedDesc") },
            ] as const).map((option) => {
              const optionId = `grant-mode-${activeItem.scope}-${option.value}`;
              const checked = currentDraft.mode === option.value;
              return (
                <label
                  key={option.value}
                  htmlFor={optionId}
                  className={cn(
                    "flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 text-left transition-colors",
                    checked ? "border-console-action bg-surface-selected/60" : "border-border hover:bg-muted/40",
                    disabled && "cursor-not-allowed opacity-60",
                  )}
                >
                  <RadioGroupItem id={optionId} value={option.value} className="mt-0.5" />
                  <span className="min-w-0 space-y-0.5">
                    <span className="block text-xs font-semibold text-foreground">{option.title}</span>
                    <span className="block text-2xs leading-4 font-normal text-muted-foreground">{option.desc}</span>
                  </span>
                </label>
              );
            })}
          </RadioGroup>

          {currentDraft.mode === "selected" && (
            <div className="space-y-3 rounded-lg border border-border bg-surface-subtle/30 p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Input
                  value={resourceQuery}
                  onChange={(event) => setResourceQuery(event.target.value)}
                  placeholder={t("openApiKeys.resourceSearchPlaceholder")}
                  aria-label={t("openApiKeys.resourceSearchPlaceholder")}
                  className="h-8 max-w-xs text-xs"
                />
                <div className="flex items-center gap-3">
                  <label className="flex cursor-pointer items-center gap-1.5 text-xs font-medium">
                    <Checkbox
                      checked={allVisibleSelected ? true : someVisibleSelected ? "indeterminate" : false}
                      disabled={disabled || visibleIds.length === 0}
                      onCheckedChange={toggleSelectAllVisible}
                    />
                    {t("openApiKeys.selectAllPage", { count: visibleIds.length })}
                  </label>
                  {currentDraft.resourceIds.length > 0 && (
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={disabled}
                      onClick={() => setScopeDraft(activeItem.scope, { mode: "selected", resourceIds: [] })}
                    >
                      {t("openApiKeys.clearSelection")}
                    </Button>
                  )}
                </div>
              </div>

              {activeItem.options.length === 0 ? (
                <p className="py-4 text-center text-xs text-muted-foreground">
                  {t("openApiKeys.noCandidateResources")}
                </p>
              ) : filteredOptions.length === 0 ? (
                <p className="py-4 text-center text-xs text-muted-foreground">
                  {t("openApiKeys.noFilteredResources")}
                </p>
              ) : (
                <div className="max-h-56 divide-y divide-border overflow-y-auto rounded-md border border-border bg-background">
                  {filteredOptions.map((option) => {
                    const checked = currentDraft.resourceIds.includes(option.id);
                    const checkId = `res-${activeItem.scope}-${option.id}`;
                    return (
                      <label
                        key={option.id}
                        htmlFor={checkId}
                        className="flex cursor-pointer items-center justify-between gap-3 px-3 py-2 hover:bg-muted/40"
                      >
                        <span className="flex min-w-0 items-center gap-2.5">
                          <Checkbox
                            id={checkId}
                            checked={checked}
                            disabled={disabled}
                            onCheckedChange={() => toggleResource(option.id)}
                          />
                          <span className="truncate text-xs font-medium text-foreground">{option.name}</span>
                        </span>
                        <span className="flex shrink-0 items-center gap-2">
                          <code className="font-mono text-2xs text-muted-foreground">{option.id}</code>
                          {option.status && <Badge tone="muted">{option.status}</Badge>}
                        </span>
                      </label>
                    );
                  })}
                </div>
              )}

              {currentDraft.resourceIds.length > 0 && (
                <div className="flex flex-wrap gap-1.5 pt-1">
                  {currentDraft.resourceIds.map((id) => (
                    <Badge key={id} tone="default" className="gap-1">
                      <span>{optionById.get(id)?.name ?? id}</span>
                      {!disabled && (
                        <Button
                          type="button"
                          variant="ghost"
                          aria-label={`${t("openApiKeys.clearSelection")} ${optionById.get(id)?.name ?? id}`}
                          onClick={() => toggleResource(id)}
                          className="size-4 rounded-full p-0 hover:bg-muted"
                        >
                          <X className="size-3" aria-hidden="true" />
                        </Button>
                      )}
                    </Badge>
                  ))}
                </div>
              )}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
