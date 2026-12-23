import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { Check, ChevronDown, ShieldCheck } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useSettingsMutation } from "../lib/settings-mutation";
import { getChatActionModeSettings, updateChatActionMode } from "../lib/http-api";
import type { AgentActionMode, AgentActionModeScope, AgentActionModeSettings } from "../lib/types";
import { Button } from "./ui/button";
import { useComposerToolbarDismissSignal } from "./ui/conversation-composer";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./ui/popover";
import { RadioGroup, RadioGroupItem } from "./ui/radio-group";

const agentActionModes = (t: Translator = fallbackTranslator): { mode: AgentActionMode; label: string; compact: string; description: string }[] => ([
  { mode: "confirm_each", label: t("chat.agentActionModeControl.confirmEachAction"), compact: t("chat.agentActionModeControl.confirmEachAction"), description: t("chat.agentActionModeControl.allPlatformWriteOperationsWaitForYour") },
  { mode: "smart_approval", label: t("chat.agentActionModeControl.smartApproval"), compact: t("chat.agentActionModeControl.smartApproval"), description: t("chat.agentActionModeControl.safeAndReversibleOperationsArePerformedAutomatically") },
  { mode: "automatic", label: t("chat.agentActionModeControl.automaticExecution"), compact: t("chat.agentActionModeControl.automaticExecution"), description: t("chat.agentActionModeControl.runAutomaticallyWhenPossiblePublishingDeletionAnd") },
]);

export function AgentActionModeControl({ value, onValueChange, disabled, maximum }: { value: AgentActionMode; onValueChange: (value: AgentActionMode) => void; disabled?: boolean; maximum?: AgentActionMode }) {
  const { t } = useI18n();
  const maximumRank = rank(maximum ?? "automatic");
  return <RadioGroup className="grid gap-2 grid-cols-3" value={value} onValueChange={(next) => onValueChange(next as AgentActionMode)} aria-label={t("chat.agentActionModeControl.assistantActionPermissions")}>
    {agentActionModes(t).map((item) => {
      const limited = rank(item.mode) > maximumRank;
      return <label key={item.mode} data-state={value === item.mode ? "checked" : "unchecked"} className="flex min-w-0 cursor-pointer items-start gap-3 rounded-xl border border-border bg-surface-raised p-3 transition-colors hover:bg-surface-subtle data-[state=checked]:border-foreground data-[state=checked]:bg-muted has-[[data-disabled]]:cursor-not-allowed has-[[data-disabled]]:opacity-45">
        <RadioGroupItem className="mt-0.5" value={item.mode} disabled={disabled || limited} data-disabled={disabled || limited ? "true" : undefined} />
        <span className="min-w-0"><strong className="flex items-center gap-1.5 text-sm font-medium text-foreground">{item.label}{value === item.mode && <Check size={13} />}</strong><small className="mt-1 block text-xs leading-5 text-muted-foreground">{limited ? t("chat.agentActionModeControl.exceedsTheWorkspaceAutomationLimit") : item.description}</small></span>
      </label>;
    })}
  </RadioGroup>;
}

export function AgentActionModeSelector({ workspaceId, conversationId, value, onValueChange, disabled, agentSession = true, initializeValue = true, queryScope }: { workspaceId: string; conversationId?: string; value: AgentActionMode; onValueChange: (value: AgentActionMode) => void; disabled?: boolean; agentSession?: boolean; initializeValue?: boolean; queryScope?: string }) {
  const { t } = useI18n();
  const [popoverOpen, setPopoverOpen] = useState(false);
  const dismissSignal = useComposerToolbarDismissSignal();
  const prevDismissSignalRef = useRef(dismissSignal);
  useEffect(() => {
    if (prevDismissSignalRef.current !== dismissSignal) {
      prevDismissSignalRef.current = dismissSignal;
      setPopoverOpen(false);
    }
  }, [dismissSignal]);
  useEffect(() => {
    if (disabled) setPopoverOpen(false);
  }, [disabled]);
  const queryKey = ["chat-action-mode", workspaceId, conversationId ?? "new", ...(queryScope ? [queryScope] : [])] as const;
  const scopeKey = `${workspaceId}:${conversationId ?? "new"}:${agentSession ? "agent" : "assistant"}:${queryScope ?? ""}`;
  const initializedScopeRef = useRef("");
  const settings = useQuery({ queryKey, queryFn: () => getChatActionModeSettings(workspaceId, conversationId), enabled: Boolean(workspaceId), staleTime: 10_000 });
  const maxMode = settings.data?.workspaceMaximum?.mode;
  useEffect(() => {
    if (!initializeValue || !settings.data || initializedScopeRef.current === scopeKey) return;
    initializedScopeRef.current = scopeKey;
    const effective = clampMode(settings.data.limitedByWorkspace ? settings.data.effectiveMode : settings.data.requestedMode, settings.data.workspaceMaximum.mode);
    onValueChange(!conversationId && agentSession && settings.data.userDefault.revision === 0 ? limitedAutomatic(settings.data.workspaceMaximum.mode) : effective);
  }, [scopeKey, settings.data, onValueChange, conversationId, agentSession, initializeValue]);
  useEffect(() => {
    if (!maxMode) return;
    const clamped = clampMode(value, maxMode);
    if (clamped !== value) onValueChange(clamped);
  }, [maxMode, value, onValueChange]);
  const displayedValue = clampMode(value, maxMode ?? "automatic");
  const current = agentActionModes(t).find((item) => item.mode === displayedValue) ?? agentActionModes(t)[1];
  const currentLabel = current.mode === "automatic" && agentSession ? { ...current, label: t("chat.agentActionModeControl.fullyAutomatic"), compact: t("chat.agentActionModeControl.fullyAutomatic") } : current;
  const choiceRef = useRef(displayedValue);
  choiceRef.current = displayedValue;
  const choose = (mode: AgentActionMode) => {
    if (rank(mode) > rank(maxMode ?? "automatic")) return;
    if (choiceRef.current === mode) return;
    choiceRef.current = mode;
    onValueChange(mode);
  };
  return <SelectionPopover open={popoverOpen} onOpenChange={setPopoverOpen}>
    <PopoverTrigger asChild><Button type="button" variant="ghost" size="sm" className="h-8 min-h-8 max-w-36 gap-1.5 px-2 text-2xs text-muted-foreground" disabled={disabled || settings.isLoading} aria-label={t("chat.agentActionModeControl.actionPermissions", { value1: currentLabel.label })}><ShieldCheck size={13} /><span className="truncate">{currentLabel.compact}</span><ChevronDown size={12} /></Button></PopoverTrigger>
    <SelectionPopoverContent align="start" side="top" className="w-[min(23rem,calc(100vw-1.5rem))] p-2">
      <div className="px-2 pt-1 pb-2"><strong className="text-xs font-semibold">{agentSession ? t("chat.agentActionModeControl.agentExecutionPermissions") : t("chat.agentActionModeControl.assistantPermissions")}</strong><p className="mt-1 text-2xs leading-4 text-muted-foreground">{agentSession ? displayedValue === "automatic" ? t("chat.agentActionModeControl.fullyAutomaticLocalToolsCanAccessFiles") : displayedValue === "smart_approval" ? t("chat.agentActionModeControl.smartApprovalLocalToolsAreReviewedByModel") : t("chat.agentActionModeControl.readOnlyAndDefaultModesWaitFor") : t("chat.agentActionModeControl.onlyControlsFusionPlatformWriteOperationsAnd")}</p></div>
      <p className="px-2 pb-2 text-2xs leading-4 text-muted-foreground">{t("chat.agentActionModeControl.currentScope")}</p>
      <RadioGroup value={displayedValue} onValueChange={(next) => choose(next as AgentActionMode)} className="gap-1">
        {agentActionModes(t).map((item) => <label key={item.mode} className="flex cursor-pointer items-start gap-2.5 rounded-lg px-2 py-2 hover:bg-surface-subtle has-[[data-disabled]]:cursor-not-allowed has-[[data-disabled]]:opacity-45"><RadioGroupItem className="mt-0.5" value={item.mode} disabled={rank(item.mode) > rank(settings.data?.workspaceMaximum?.mode ?? "automatic")} data-disabled={rank(item.mode) > rank(settings.data?.workspaceMaximum?.mode ?? "automatic") ? "true" : undefined} /><span><strong className="block text-xs font-medium">{item.mode === "automatic" && agentSession ? t("chat.agentActionModeControl.fullyAutomatic") : item.label}</strong><small className="mt-0.5 block text-2xs leading-4 text-muted-foreground">{item.mode === "automatic" && agentSession ? t("chat.agentActionModeControl.localToolsRunWithoutIndividualConfirmationPlatform") : item.description}</small></span></label>)}
      </RadioGroup>
      {settings.data?.limitedByWorkspace && <p className="mx-2 mt-1 rounded-lg bg-warning-soft px-2 py-1.5 text-3xs leading-4 text-warning">{t("chat.agentActionModeControl.workspacePolicyHasRestrictedTheActualMode", { value1: (agentActionModes(t).find((item) => item.mode === settings.data?.effectiveMode)?.label) ?? ""})}</p>}
    </SelectionPopoverContent>
  </SelectionPopover>;
}

export function useAgentActionModeSetting(workspaceId: string, scope: AgentActionModeScope) {
  const queryClient = useQueryClient();
  const queryKey = ["chat-action-mode", workspaceId, "settings"] as const;
  const query = useQuery({ queryKey, queryFn: () => getChatActionModeSettings(workspaceId), enabled: Boolean(workspaceId) });
  const selected = scope === "user_default" ? query.data?.userDefault : query.data?.workspaceMaximum;
  const mutation = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: (mode: AgentActionMode) => updateChatActionMode({ workspaceId, scope, mode, expectedRevision: selected?.revision ?? 0 }), onSuccess: (value) => queryClient.setQueryData<AgentActionModeSettings>(queryKey, value), onError: () => { void query.refetch(); } });
  return { query, selected, mutation };
}

function rank(mode: AgentActionMode) { return mode === "confirm_each" ? 0 : mode === "smart_approval" ? 1 : 2; }
function clampMode(mode: AgentActionMode, maximum: AgentActionMode = "automatic"): AgentActionMode { return rank(mode) <= rank(maximum) ? mode : maximum; }
function limitedAutomatic(maximum: AgentActionMode) { return rank("automatic") <= rank(maximum) ? "automatic" : maximum; }
