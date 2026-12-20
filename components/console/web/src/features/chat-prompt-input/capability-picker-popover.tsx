import { Command as CommandPrimitive } from "cmdk";
import { AtSign, ChevronRight, Plug, Search, Sparkles } from "lucide-react";
import type { KeyboardEvent, MutableRefObject, ReactNode } from "react";
import { useI18n } from "../../components/use-i18n";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { PopoverContent } from "../../components/ui/popover";
import { cn } from "../../lib/utils";
import { CapabilityRow } from "./inline-command-popover";
import type {
  ChatAgentMention,
  ChatCapabilityCandidate,
  ChatSkillReference,
  SlashCandidate,
} from "./types";

type SelectableCandidate = Exclude<SlashCandidate, { kind: "clean" }>;

interface CapabilityPickerPopoverProps {
  categorized: boolean;
  primaryMenuRef: MutableRefObject<HTMLDivElement | null>;
  externalSearchRef: MutableRefObject<HTMLInputElement | null>;
  pickerOutside: MutableRefObject<boolean>;
  pickerCategory: "skill" | "mcp" | "agent" | null;
  setPickerCategory: (cat: "skill" | "mcp" | "agent" | null) => void;
  skillQuery: string;
  setSkillQuery: (q: string) => void;
  setSkillPickerOpen: (open: boolean) => void;
  capabilityCandidates: ChatCapabilityCandidate[];
  pickerCandidates: SelectableCandidate[];
  activePickerCandidate?: SelectableCandidate;
  setActivePickerCandidateId: (id: string) => void;
  skillReferences: ChatSkillReference[];
  mention?: ChatAgentMention;
  catalogHeader?: ReactNode;
  catalogFooter?: ReactNode;
  loading: boolean;
  failed: boolean;
  agentsLoading: boolean;
  agentsFailed: boolean;
  onRetryAgents?: () => void;
  disabled: boolean;
  onPrimaryMenuKeyDown: (event: KeyboardEvent<HTMLDivElement>) => void;
  onPickerKeyDown: (event: KeyboardEvent<HTMLInputElement>) => void;
  onSelectCandidate: (candidate: SelectableCandidate) => void;
  onRestoreFocus: () => void;
}

/**
 * Renders either the 2-pane categorized capability catalog popover or the flat skill picker popover.
 */
export function CapabilityPickerPopover(props: CapabilityPickerPopoverProps) {
  const { t } = useI18n();
  const {
    categorized,
    primaryMenuRef,
    externalSearchRef,
    pickerOutside,
    pickerCategory,
    setPickerCategory,
    skillQuery,
    setSkillQuery,
    setSkillPickerOpen,
    capabilityCandidates,
    pickerCandidates,
    activePickerCandidate,
    setActivePickerCandidateId,
    skillReferences,
    mention,
    catalogHeader,
    catalogFooter,
    loading,
    failed,
    agentsLoading,
    agentsFailed,
    onRetryAgents,
    disabled,
    onPrimaryMenuKeyDown,
    onPickerKeyDown,
    onSelectCandidate,
    onRestoreFocus,
  } = props;

  if (!categorized) {
    return (
      <PopoverContent
        align="start"
        side="top"
        sideOffset={8}
        className="flex max-h-[var(--radix-popover-content-available-height)] w-[min(26rem,calc(100vw-1.5rem))] flex-col overflow-hidden p-0"
        role="dialog"
        aria-label={t("chat.chatPromptInput.useSkill")}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          externalSearchRef.current?.focus();
        }}
        onInteractOutside={() => { pickerOutside.current = true; }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          if (!pickerOutside.current) onRestoreFocus();
          pickerOutside.current = false;
        }}
      >
        <div className="flex h-10 shrink-0 items-center gap-2.5 border-b border-border-soft px-3.5 text-muted-foreground" data-slot="capability-picker-search">
          <Search className="size-4 shrink-0" aria-hidden="true" />
          <Input
            ref={externalSearchRef}
            className="h-full rounded-none border-0 bg-transparent px-0 text-xs shadow-none hover:border-transparent focus:border-transparent focus:shadow-none focus-visible:ring-0"
            value={skillQuery}
            onChange={(event) => setSkillQuery(event.target.value)}
            onKeyDown={onPickerKeyDown}
            placeholder={t("resourceReferences.searchSkills")}
            aria-label={t("resourceReferences.searchSkills")}
            disabled={disabled}
          />
        </div>
        {catalogHeader}
        <CommandPrimitive
          className="flex min-h-0 flex-1 flex-col bg-transparent"
          label={t("chat.chatPromptInput.useSkill")}
          shouldFilter={false}
          value={activePickerCandidate?.id}
          onValueChange={setActivePickerCandidateId}
        >
          <CommandPrimitive.List className="min-h-0 max-h-64 overflow-y-auto overscroll-contain p-1.5" aria-label={t("chat.chatPromptInput.optionalSkill")}>
            {loading && !capabilityCandidates.length ? (
              <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">{t("resourceReferences.loadingSkills")}</p>
            ) : failed && !capabilityCandidates.length ? (
              <p className="px-3 py-5 text-center text-xs text-destructive" role="status">{t("chat.chatPromptInput.unableToLoadTheSkillCatalogTry")}</p>
            ) : pickerCandidates.length === 0 ? (
              <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">{t("resourceReferences.noMatchingSkills")}</p>
            ) : (
              pickerCandidates.map((candidate) => (
                <CommandPrimitive.Item
                  className={cn(
                    "flex min-h-10 cursor-pointer select-none items-center gap-2.5 rounded-lg px-2.5 py-1.5 outline-none transition-colors data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50",
                    candidate.id === activePickerCandidate?.id && "bg-surface-selected",
                  )}
                  key={candidate.id}
                  value={candidate.id}
                  disabled={candidate.disabled || (candidate.kind === "skill" && (loading || failed))}
                  aria-selected={candidate.id === activePickerCandidate?.id}
                  onMouseDown={(event) => event.preventDefault()}
                  onSelect={() => onSelectCandidate(candidate)}
                >
                  <CapabilityRow candidate={candidate} />
                </CommandPrimitive.Item>
              ))
            )}
          </CommandPrimitive.List>
        </CommandPrimitive>
        {catalogFooter && (
          <div
            className="shrink-0 border-t border-border-soft p-1.5"
            data-slot="capability-picker-footer"
            onClick={(event) => {
              const button = (event.target as HTMLElement).closest("button");
              if (button && !button.disabled && button.getAttribute("aria-disabled") !== "true") {
                setSkillPickerOpen(false);
              }
            }}
          >
            {catalogFooter}
          </div>
        )}
      </PopoverContent>
    );
  }

  return (
    <PopoverContent
      align="start"
      side="top"
      sideOffset={8}
      frameless
      className="flex max-h-[var(--radix-popover-content-available-height)] w-auto max-w-[calc(100vw-1.5rem)] items-end gap-1.5"
      role="dialog"
      aria-label={t("chat.composer.capabilityType")}
      onOpenAutoFocus={(event) => {
        event.preventDefault();
        primaryMenuRef.current?.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
      }}
      onInteractOutside={() => { pickerOutside.current = true; }}
      onCloseAutoFocus={(event) => {
        event.preventDefault();
        if (!pickerOutside.current) onRestoreFocus();
        pickerOutside.current = false;
      }}
    >
      <div
        ref={primaryMenuRef}
        onKeyDown={onPrimaryMenuKeyDown}
        data-slot="capability-picker-primary"
        className="flex max-h-[var(--radix-popover-content-available-height)] w-56 shrink-0 flex-col overflow-y-auto overscroll-contain rounded-2xl border border-border-overlay bg-surface-overlay p-1.5 shadow-popover"
      >
        {catalogFooter && (
          <>
            <div
              className="grid gap-0.5"
              data-slot="capability-picker-footer"
              onClick={(event) => {
                const button = (event.target as HTMLElement).closest("button");
                if (button && !button.disabled && button.getAttribute("aria-disabled") !== "true") {
                  setSkillPickerOpen(false);
                }
              }}
            >
              {catalogFooter}
            </div>
            <div className="my-1.5 border-t border-border-soft" />
          </>
        )}
        <div className="grid gap-0.5">
          {(["skill", "mcp", "agent"] as const).map((cat) => {
            const selectedMcpCount = capabilityCandidates.filter((c) => c.kind === "mcp" && c.selected).length;
            const selectedAgentName = mention?.displayName ?? capabilityCandidates.find((c) => c.kind === "agent" && c.selected)?.label;
            const entry =
              cat === "skill"
                ? { label: t("chat.composer.referenceSkill"), Icon: Sparkles, iconBox: "rounded-md border border-warning/30 bg-warning-soft text-warning", hint: skillReferences.length ? t("chat.composer.selectedCount", { count: skillReferences.length }) : "/skill", isShortcut: !skillReferences.length }
                : cat === "mcp"
                  ? { label: t("chat.composer.connectMCP"), Icon: Plug, iconBox: "rounded-md border border-success/30 bg-success-soft text-success", hint: selectedMcpCount ? t("chat.composer.selectedCount", { count: selectedMcpCount }) : "/mcp", isShortcut: !selectedMcpCount }
                  : { label: t("chat.composer.mentionAgent"), Icon: AtSign, iconBox: "rounded-full border border-info/30 bg-info-soft text-info", hint: selectedAgentName || "@", isShortcut: !selectedAgentName };
            const active = pickerCategory === cat;
            return (
              <Button
                key={cat}
                type="button"
                variant="ghost"
                size="sm"
                data-picker-category={cat}
                aria-expanded={active}
                className={cn("h-8 min-h-8 w-full justify-between gap-2 rounded-lg px-2 text-xs font-normal", active && "bg-surface-hover font-medium")}
                onMouseEnter={() => {
                  if (pickerCategory !== cat) {
                    setPickerCategory(cat);
                    setSkillQuery("");
                  }
                }}
                onClick={() => {
                  if (pickerCategory !== cat) {
                    setPickerCategory(cat);
                    setSkillQuery("");
                  }
                  requestAnimationFrame(() => externalSearchRef.current?.focus());
                }}
              >
                <span className="flex min-w-0 items-center gap-2">
                  <span className={cn("flex size-5 shrink-0 items-center justify-center", entry.iconBox)}>
                    <entry.Icon className="size-3" />
                  </span>
                  <span className="truncate">{entry.label}</span>
                </span>
                <span className="flex shrink-0 items-center gap-1 text-2xs text-muted-foreground">
                  {entry.isShortcut ? (
                    <kbd className="rounded bg-surface-subtle px-1 py-0.5 text-3xs font-normal text-muted-foreground">{entry.hint}</kbd>
                  ) : (
                    <span className="max-w-16 truncate">{entry.hint}</span>
                  )}
                  <ChevronRight className="size-3.5 text-muted-foreground" />
                </span>
              </Button>
            );
          })}
        </div>
      </div>
      {pickerCategory && (
        <div
          data-slot="capability-picker-subpanel"
          className="flex max-h-[var(--radix-popover-content-available-height)] w-80 min-w-0 shrink flex-col overflow-hidden rounded-2xl border border-border-overlay bg-surface-overlay p-0 shadow-popover"
        >
          <div className="flex h-10 shrink-0 items-center gap-2.5 border-b border-border-soft px-3.5 text-muted-foreground" data-slot="capability-picker-search">
            <Search className="size-4 shrink-0" aria-hidden="true" />
            <Input
              ref={externalSearchRef}
              className="h-full rounded-none border-0 bg-transparent px-0 text-xs shadow-none hover:border-transparent focus:border-transparent focus:shadow-none focus-visible:ring-0"
              value={skillQuery}
              onChange={(event) => setSkillQuery(event.target.value)}
              onKeyDown={onPickerKeyDown}
              placeholder={t(pickerCategory === "skill" ? "resourceReferences.searchSkills" : pickerCategory === "mcp" ? "chat.composer.searchMCPs" : "chat.composer.searchAgents")}
              aria-label={t(pickerCategory === "skill" ? "resourceReferences.searchSkills" : pickerCategory === "mcp" ? "chat.composer.searchMCPs" : "chat.composer.searchAgents")}
              disabled={disabled}
            />
          </div>
          {pickerCategory === "mcp" && catalogHeader}
          <CommandPrimitive
            className="flex min-h-0 flex-1 flex-col bg-transparent"
            label={t(pickerCategory === "skill" ? "chat.composer.referenceSkill" : pickerCategory === "mcp" ? "chat.composer.connectMCP" : "chat.composer.mentionAgent")}
            shouldFilter={false}
            value={activePickerCandidate?.id}
            onValueChange={setActivePickerCandidateId}
          >
            <CommandPrimitive.List
              className="min-h-0 max-h-60 overflow-y-auto overscroll-contain p-1.5"
              aria-label={t(pickerCategory === "skill" ? "chat.chatPromptInput.optionalSkill" : pickerCategory === "mcp" ? "chat.composer.mcp" : "chat.chatPromptInput.agentCandidate")}
            >
              {pickerCategory === "skill" && loading && !pickerCandidates.length ? (
                <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">{t("resourceReferences.loadingSkills")}</p>
              ) : pickerCategory === "skill" && failed && !pickerCandidates.length ? (
                <p className="px-3 py-5 text-center text-xs text-destructive" role="status">{t("chat.chatPromptInput.unableToLoadTheSkillCatalogTry")}</p>
              ) : pickerCategory === "agent" && agentsLoading && !pickerCandidates.length ? (
                <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">{t("resourceReferences.loadingAgents")}</p>
              ) : pickerCategory === "agent" && agentsFailed && !pickerCandidates.length ? (
                <div className="grid gap-2 px-3 py-5 text-center">
                  <p className="text-xs text-destructive" role="status">{t("chat.chatPromptInput.unableToLoadTheAgentCatalog")}</p>
                  {onRetryAgents && <Button type="button" variant="ghost" size="sm" className="mx-auto" onClick={onRetryAgents}>{t("chat.chatPromptInput.retry")}</Button>}
                </div>
              ) : pickerCandidates.length === 0 ? (
                <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">
                  {t(pickerCategory === "skill" ? "resourceReferences.noMatchingSkills" : pickerCategory === "mcp" ? "chat.composer.noMatchingMCPs" : "resourceReferences.noMatchingAgents")}
                </p>
              ) : (
                pickerCandidates.map((candidate) => (
                  <CommandPrimitive.Item
                    className={cn(
                      "flex min-h-10 cursor-pointer select-none items-center gap-2.5 rounded-lg px-2.5 py-1.5 outline-none transition-colors data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50",
                      candidate.id === activePickerCandidate?.id && "bg-surface-selected",
                    )}
                    key={candidate.id}
                    value={candidate.id}
                    disabled={candidate.disabled || (candidate.kind === "skill" && (loading || failed))}
                    aria-selected={candidate.id === activePickerCandidate?.id}
                    onMouseDown={(event) => event.preventDefault()}
                    onSelect={() => onSelectCandidate(candidate)}
                  >
                    <CapabilityRow candidate={candidate} showKindBadge={false} />
                  </CommandPrimitive.Item>
                ))
              )}
            </CommandPrimitive.List>
          </CommandPrimitive>
        </div>
      )}
    </PopoverContent>
  );
}
