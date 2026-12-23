import { Command as CommandPrimitive } from "cmdk";
import { AtSign, Check, Plug, Sparkles, WandSparkles } from "lucide-react";
import type { ReactNode } from "react";
import { useI18n } from "../../components/use-i18n";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { PopoverContent } from "../../components/ui/popover";
import { cn } from "../../lib/utils";
import type {
  ChatCapabilityCandidate,
  MentionCandidate,
  MentionContext,
  SlashCandidate,
  SlashContext,
} from "./types";

interface InlineCommandPopoverProps {
  popupId: string;
  mentionSearch?: MentionContext;
  context?: SlashContext;
  catalogHeader?: ReactNode;
  loading: boolean;
  failed: boolean;
  agentsLoading: boolean;
  agentsFailed: boolean;
  onRetryAgents?: () => void;
  capabilityCandidates: ChatCapabilityCandidate[];
  candidates: SlashCandidate[];
  mentionCandidates: MentionCandidate[];
  enabledMentionCandidates: MentionCandidate[];
  activeCandidate?: SlashCandidate;
  activeCandidateId: string;
  activeInlineCandidate?: SlashCandidate | MentionCandidate;
  setActiveCandidateId: (id: string) => void;
  onSelectMention: (candidate: MentionCandidate) => void;
  onSelectCandidate: (candidate: SlashCandidate) => void;
}

/**
 * Renders the floating slash-command (`/`, `/skill`, `/mcp`) or `@` mention candidate popover.
 */
export function InlineCommandPopover({
  popupId,
  mentionSearch,
  context,
  catalogHeader,
  loading,
  failed,
  agentsLoading,
  agentsFailed,
  onRetryAgents,
  capabilityCandidates,
  candidates,
  mentionCandidates,
  enabledMentionCandidates,
  activeCandidate,
  activeCandidateId,
  activeInlineCandidate,
  setActiveCandidateId,
  onSelectMention,
  onSelectCandidate,
}: InlineCommandPopoverProps) {
  const { t } = useI18n();
  const activeMentionId =
    enabledMentionCandidates.find((item) => item.id === activeCandidateId)?.id ??
    enabledMentionCandidates[0]?.id;

  return (
    <PopoverContent
      align="start"
      side="top"
      sideOffset={8}
      className="w-[var(--radix-popper-anchor-width)] max-w-[calc(100vw-1.5rem)] flex max-h-[var(--radix-popover-content-available-height)] flex-col overflow-hidden p-0"
      id={popupId}
      aria-label={mentionSearch ? t("chat.chatPromptInput.agentCandidate") : t("chat.chatPromptInput.slashCommandCandidates")}
      onOpenAutoFocus={(event) => event.preventDefault()}
      onCloseAutoFocus={(event) => event.preventDefault()}
    >
      {!mentionSearch && catalogHeader}
      {mentionSearch && agentsFailed && mentionCandidates.length > 0 && (
        <div className="flex items-center gap-2 border-b border-border-soft px-3 py-2 text-xs">
          <p className="text-destructive" role="status">{t("chat.chatPromptInput.unableToLoadTheAgentCatalog")}</p>
          {onRetryAgents && (
            <Button type="button" variant="ghost" size="sm" onClick={onRetryAgents}>
              {t("chat.chatPromptInput.retry")}
            </Button>
          )}
        </div>
      )}
      <CommandPrimitive
        className="flex min-h-0 flex-col bg-transparent"
        label={mentionSearch ? t("chat.chatPromptInput.mentionAgent") : t("chat.chatPromptInput.slashCommand")}
        shouldFilter={false}
        value={activeInlineCandidate?.id}
        onValueChange={setActiveCandidateId}
      >
        <CommandPrimitive.List
          className="min-h-0 max-h-56 overflow-y-auto overscroll-contain p-1.5"
          label={mentionSearch ? t("chat.chatPromptInput.agentCandidate") : t("chat.chatPromptInput.slashCommandCandidates")}
        >
          {mentionSearch && agentsLoading && !mentionCandidates.length ? (
            <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">
              {t("resourceReferences.loadingAgents")}
            </p>
          ) : mentionSearch && agentsFailed && !mentionCandidates.length ? (
            <div className="grid gap-2 px-3 py-5 text-center">
              <p className="text-xs text-destructive" role="status">{t("chat.chatPromptInput.unableToLoadTheAgentCatalog")}</p>
              {onRetryAgents && (
                <Button type="button" variant="ghost" size="sm" className="mx-auto" onClick={onRetryAgents}>
                  {t("chat.chatPromptInput.retry")}
                </Button>
              )}
            </div>
          ) : !mentionSearch && loading && !capabilityCandidates.length ? (
            <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">
              {t("resourceReferences.loadingSkills")}
            </p>
          ) : !mentionSearch && failed && !capabilityCandidates.length ? (
            <p className="px-3 py-5 text-center text-xs text-destructive" role="status">
              {t("chat.chatPromptInput.unableToLoadTheSkillCatalogTry")}
            </p>
          ) : mentionSearch && mentionCandidates.length === 0 ? (
            <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">
              {t("resourceReferences.noMatchingAgents")}
            </p>
          ) : !mentionSearch && candidates.length === 0 ? (
            <p className="px-3 py-5 text-center text-xs text-muted-foreground" role="status">
              {t("resourceReferences.noMatchingCommands")}
            </p>
          ) : mentionSearch ? (
            mentionCandidates.map((candidate) => (
              <CommandPrimitive.Item
                className={cn(
                  "flex min-h-10 cursor-pointer select-none items-center gap-2.5 rounded-lg px-2.5 py-1.5 outline-none transition-colors data-[disabled=true]:opacity-50",
                  candidate.id === activeMentionId && "bg-surface-selected",
                )}
                key={candidate.id}
                value={candidate.id}
                disabled={candidate.disabled}
                aria-selected={candidate.id === activeMentionId}
                onMouseDown={(event) => event.preventDefault()}
                onSelect={() => onSelectMention(candidate)}
              >
                <span className="flex size-7 shrink-0 items-center justify-center rounded-full border border-info/30 bg-info-soft text-info">
                  <AtSign className="size-3.5" />
                </span>
                <span className="grid min-w-0 gap-0.5">
                  <strong className="truncate text-xs font-medium text-foreground">{candidate.displayName}</strong>
                  <small className="break-words text-2xs leading-4 text-muted-foreground">
                    {candidate.description || t("chat.chatPromptInput.responsibilitiesDescriptionNotFilledIn")} · {candidate.scope}
                    {candidate.restriction ? ` · ${candidate.restriction}` : ""}
                  </small>
                </span>
              </CommandPrimitive.Item>
            ))
          ) : (
            candidates.map((candidate, index) => {
              const prevKind = index > 0 ? candidates[index - 1]?.kind : undefined;
              const showGroupHeader = candidate.kind !== "clean" && prevKind !== candidate.kind;
              const groupMeta =
                candidate.kind === "skill"
                  ? { label: "Skill", dot: "bg-warning", shortcut: "/skill" }
                  : candidate.kind === "mcp"
                    ? { label: "MCP", dot: "bg-success", shortcut: "/mcp" }
                    : { label: "Agent", dot: "bg-info", shortcut: "@" };
              return (
                <div key={candidate.id}>
                  {showGroupHeader && (
                    <div
                      role="presentation"
                      className={cn(
                        "flex items-center justify-between px-2.5 pt-1 pb-1 text-2xs font-medium text-muted-foreground",
                        index > 0 && "mt-1 border-t border-border-soft pt-2",
                      )}
                    >
                      <span className="inline-flex items-center gap-1.5">
                        <span aria-hidden="true" className={cn("size-2 rounded-full", groupMeta.dot)} />
                        <span>{groupMeta.label}</span>
                      </span>
                      {!context?.skillAlias && !context?.mcpAlias && (
                        <kbd className="rounded bg-surface-subtle px-1 py-0.5 text-3xs font-normal text-muted-foreground">
                          {groupMeta.shortcut}
                        </kbd>
                      )}
                    </div>
                  )}
                  <CommandPrimitive.Item
                    className={cn(
                      "flex min-h-10 cursor-pointer select-none items-center gap-2.5 rounded-lg px-2.5 py-1.5 outline-none transition-colors data-[disabled=true]:pointer-events-none data-[disabled=true]:opacity-50",
                      candidate.id === activeCandidate?.id && "bg-surface-selected",
                    )}
                    value={candidate.id}
                    disabled={
                      candidate.kind !== "clean" &&
                      (candidate.disabled || (candidate.kind === "skill" && (loading || failed)))
                    }
                    aria-selected={candidate.id === activeCandidate?.id}
                    onMouseDown={(event) => event.preventDefault()}
                    onSelect={() => onSelectCandidate(candidate)}
                  >
                    <CapabilityRow candidate={candidate} />
                  </CommandPrimitive.Item>
                </div>
              );
            })
          )}
        </CommandPrimitive.List>
      </CommandPrimitive>
    </PopoverContent>
  );
}

export function CapabilityRow({ candidate, showKindBadge = true }: { candidate: SlashCandidate; showKindBadge?: boolean }) {
  const Icon =
    candidate.kind === "clean"
      ? WandSparkles
      : candidate.kind === "mcp"
        ? Plug
        : candidate.kind === "agent"
          ? AtSign
          : Sparkles;
  const theme =
    candidate.kind === "skill"
      ? { box: "rounded-lg border border-warning/30 bg-warning-soft text-warning", badge: "bg-warning-soft text-warning", check: "text-warning", label: "Skill" }
      : candidate.kind === "mcp"
        ? { box: "rounded-lg border border-success/30 bg-success-soft text-success", badge: "bg-success-soft text-success", check: "text-success", label: "MCP" }
        : candidate.kind === "agent"
          ? { box: "rounded-full border border-info/30 bg-info-soft text-info", badge: "bg-info-soft text-info", check: "text-info", label: "Agent" }
          : { box: "rounded-lg border border-border-soft bg-surface-subtle text-muted-foreground", badge: "", check: "text-accent", label: "" };
  return (
    <>
      <span className={cn("flex size-7 shrink-0 items-center justify-center", theme.box)}>
        <Icon className="size-3.5" />
      </span>
      <span className="grid min-w-0 flex-1 gap-0.5">
        <span className="flex min-w-0 items-center gap-1.5">
          <strong className="truncate text-xs font-medium text-foreground">{candidate.label}</strong>
          {showKindBadge && candidate.kind !== "clean" && (
            <span className={cn("shrink-0 rounded px-1.5 py-0.5 text-3xs font-medium leading-none", theme.badge)}>
              {theme.label}
            </span>
          )}
        </span>
        <small className="truncate text-2xs leading-4 text-muted-foreground">{candidate.description}</small>
      </span>
      {candidate.kind !== "clean" && (
        <>
          <Badge tone="muted" className="shrink-0 text-3xs font-normal">{candidate.scope}</Badge>
          {candidate.selected && <Check className={cn("size-3.5 shrink-0", theme.check)} />}
        </>
      )}
    </>
  );
}
