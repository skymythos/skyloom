import { useEffect, useId, useMemo, useState, type ReactNode } from "react";
import { ArrowRight, Laptop, Sparkles, UsersRound, Workflow, Zap } from "lucide-react";
import { AgentAvatar, AssistantAvatar } from "../../components/agent-avatar";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { platformAssistantMention } from "../../lib/platform-assistant-employee";
import type { ChatAgentMention } from "../../components/chat-prompt-input";
import { cn } from "../../lib/utils";
import {
  agentSuggestions,
  assistantSuggestions,
  firstName,
  type AssistantCreationStageOneConfig,
  type EmbeddedAssistant,
} from "./workspace-chat-helpers";

export type WorkspaceChatResourceSummaryProps = {
  isAgentSession: boolean;
  machinesUnavailable: boolean;
  runningMachineCount: number;
  tasksUnavailable: boolean;
  activeTaskCount: number;
  serverlessUnavailable: boolean;
  enabledServerlessCount: number;
  onOpenResource: (path: string) => void;
};

function WorkspaceChatResourceSummary({
  isAgentSession,
  machinesUnavailable,
  runningMachineCount,
  tasksUnavailable,
  activeTaskCount,
  serverlessUnavailable,
  enabledServerlessCount,
  onOpenResource,
}: WorkspaceChatResourceSummaryProps) {
  const { t } = useI18n();
  return (
    <div className={cn("grid gap-2", isAgentSession ? "grid-cols-1 p-3" : "mt-6 grid-cols-3")}>
      <Button
        className="h-auto min-w-0 justify-start gap-2.5 rounded-2xl bg-surface-subtle px-4 py-3 text-left text-muted-foreground hover:bg-surface-subtle hover:text-foreground"
        type="button"
        variant="ghost"
        onClick={() => onOpenResource("development-environments")}
      >
        <Laptop size={15} />
        <span className="min-w-0 flex-1 truncate text-xs">
          {machinesUnavailable
            ? t("chat.workspaceChatPage.developmentMachineStatusLoading")
            : t("chat.workspaceChatPage.developmentMachinesAreRunning", { value1: runningMachineCount, count: runningMachineCount })}
        </span>
        <ArrowRight size={12} />
      </Button>
      <Button
        className="h-auto min-w-0 justify-start gap-2.5 rounded-2xl bg-surface-subtle px-4 py-3 text-left text-muted-foreground hover:bg-surface-subtle hover:text-foreground"
        type="button"
        variant="ghost"
        onClick={() => onOpenResource("tasks")}
      >
        <Workflow size={15} />
        <span className="min-w-0 flex-1 truncate text-xs">
          {tasksUnavailable
            ? t("chat.workspaceChatPage.tasksStatusLoading")
            : t("chat.workspaceChatPage.tasksAreRunning", { value1: activeTaskCount, count: activeTaskCount })}
        </span>
        <ArrowRight size={12} />
      </Button>
      <Button
        className="h-auto min-w-0 justify-start gap-2.5 rounded-2xl bg-surface-subtle px-4 py-3 text-left text-muted-foreground hover:bg-surface-subtle hover:text-foreground"
        type="button"
        variant="ghost"
        onClick={() => onOpenResource("agent-runs")}
      >
        <Zap size={15} />
        <span className="min-w-0 flex-1 truncate text-xs">
          {serverlessUnavailable
            ? t("chat.workspaceChatPage.agentSessionStatusIsBeingRead")
            : t("chat.workspaceChatPage.sessionRunTemplates", { value1: enabledServerlessCount })}
        </span>
        <ArrowRight size={12} />
      </Button>
    </div>
  );
}

export type WorkspaceChatEmptyStateProps = {
  assistant?: EmbeddedAssistant;
  creationStageOne?: AssistantCreationStageOneConfig;
  isAgentSession: boolean;
  isPageAssistant: boolean;
  isCenteredEmpty: boolean;
  isCenteredAgentEmpty: boolean;
  isCenteredCreationEmpty: boolean;
  isPromptEntry: boolean;
  agentCandidateId: string;
  agentCandidateName: string;
  displayName?: string;
  submittingMessage: boolean;
  threadReadOnly: boolean;
  showCustomSpecOption: boolean;
  composer: ReactNode;
  sendError?: ReactNode;
  environmentOnboarding: ReactNode;
  resourceSummary: WorkspaceChatResourceSummaryProps;
  onSelectMention: (mention: ChatAgentMention) => void;
  onFocusInput: () => void;
  onSendSuggestion: (label: string) => void;
  onSetInputSuggestion: (label: string) => void;
};

export function WorkspaceChatEmptyState({
  assistant,
  creationStageOne,
  isAgentSession,
  isPageAssistant,
  isCenteredEmpty,
  isCenteredAgentEmpty,
  isCenteredCreationEmpty,
  isPromptEntry,
  agentCandidateId,
  agentCandidateName,
  displayName,
  submittingMessage,
  threadReadOnly,
  showCustomSpecOption,
  composer,
  sendError,
  environmentOnboarding,
  resourceSummary,
  onSelectMention,
  onFocusInput,
  onSendSuggestion,
  onSetInputSuggestion,
}: WorkspaceChatEmptyStateProps) {
  const { t } = useI18n();
  const chatTitleId = useId();
  const [customSpecOpen, setCustomSpecOpen] = useState(false);
  useEffect(() => {
    if (!showCustomSpecOption) setCustomSpecOpen(false);
  }, [showCustomSpecOption]);

  const greeting = useMemo(() => {
    const hour = new Date().getHours();
    return hour < 6
      ? t("chat.workspaceChatPage.itSLateAtNight")
      : hour < 12
        ? t("chat.workspaceChatPage.goodMorning")
        : hour < 18
          ? t("chat.workspaceChatPage.goodAfternoon")
          : t("chat.workspaceChatPage.goodEvening");
  }, [t]);

  const suggestions = isAgentSession
    ? agentSuggestions(t)
    : creationStageOne
      ? creationStageOne.suggestions.map(label => ({ label, icon: Sparkles }))
      : assistant?.context?.page
        ? assistant.context.page.suggestions.map(label => ({ label, icon: Sparkles }))
        : assistantSuggestions(t);

  const ConversationAvatar = isAgentSession ? AgentAvatar : AssistantAvatar;
  const composerHeader = creationStageOne?.composerHeader ?? assistant?.composerHeader;

  return (
    <section
      className="flex min-h-0 flex-1 flex-col overflow-hidden"
      aria-labelledby={chatTitleId}
    >
      <div data-slot="workspace-chat-empty-content" className={cn("flex min-h-0 flex-1 items-start justify-center overflow-y-auto px-4.5 @min-[640px]/mainchat:px-8", assistant && !isCenteredEmpty ? "py-5" : "pt-12 pb-8")}>
        <div className={cn("w-full max-w-205", (!assistant || isCenteredEmpty) && "my-auto", isCenteredEmpty && "text-center")}>
          {agentCandidateId && (
            <div className="mb-5 flex w-fit max-w-full items-center gap-2 rounded-full border border-border bg-surface-subtle px-3 py-1.5 text-2xs text-console-secondary">
              <UsersRound size={13} />
              <span className="truncate">
                {t("chat.workspaceChatPage.hasBeenSelectedAfterSendingTheTask", { value1: agentCandidateName })}
              </span>
            </div>
          )}
          <div className={cn("mb-5 size-11", isCenteredEmpty && "mx-auto")}>
            <ConversationAvatar size={44} label={isAgentSession ? t("chat.workspaceChatPage.assistantIdle") : t("chat.workspaceChatPage.assistant")} />
          </div>
          {creationStageOne ? (
            <>
              <h2 className="text-2xl font-semibold tracking-tight text-foreground" id={chatTitleId}>
                {creationStageOne.title}
              </h2>
              {creationStageOne.subtitle && (
                <p className="mt-2 text-sm text-muted-foreground">{creationStageOne.subtitle}</p>
              )}
            </>
          ) : (
            <h1
              className={cn("font-semibold tracking-tight", assistant && !isPageAssistant ? "text-xl" : "text-3xl")}
              id={chatTitleId}
            >
              {assistant?.emptyTitle ?? (isCenteredAgentEmpty
                ? t("chat.workspaceChatPage.whatDoYouWantToAccomplish")
                : assistant ? t("chat.workspaceChatPage.iMHereToHelpYou") : `${greeting}，${firstName(displayName, t)}`)}
            </h1>
          )}
          {isPageAssistant && assistant?.emptyDescription && (
            <p className="mx-auto mt-2 max-w-prose text-sm leading-6 text-muted-foreground">
              {assistant.emptyDescription}
            </p>
          )}
          {!isAgentSession && !assistant && (
            <p className="mt-2 max-w-[65ch] text-sm leading-6 text-muted-foreground">
              {t("chat.workspaceChatPage.learnWhatAPageDoesCheckThe")}
            </p>
          )}
          {isCenteredAgentEmpty && (
            <p className="mx-auto mt-3 max-w-192 text-sm leading-6 text-muted-foreground">
              <Button
                type="button"
                variant="link"
                size="sm"
                className="h-auto p-0 align-baseline"
                disabled={submittingMessage || threadReadOnly}
                onClick={() => {
                  onSelectMention(platformAssistantMention(t));
                  requestAnimationFrame(onFocusInput);
                }}
              >
                @{t("chat.platformAssistant.name")}
              </Button>{" "}
              {t("chat.resource.emptyHelp")}
            </p>
          )}
          {isCenteredEmpty && (
            <div data-slot="workspace-chat-empty-composer" className="mx-auto mt-7 w-full max-w-192 text-left">
              {composerHeader && (
                <div className="mb-3 flex justify-center" data-slot="creation-composer-header">
                  {composerHeader}
                </div>
              )}
              {composer}
              {sendError && <div className="mt-2.5">{sendError}</div>}
              {showCustomSpecOption && (
                <div className="mt-3">
                  <Button type="button" variant="ghost" size="sm" onClick={() => setCustomSpecOpen(open => !open)}>
                    {t(customSpecOpen ? "chat.sandboxWaking.hideSpec" : "chat.sandboxWaking.customSpec")}
                  </Button>
                  {customSpecOpen && <div className="mt-3 rounded-xl border border-border bg-surface p-3">{environmentOnboarding}</div>}
                </div>
              )}
            </div>
          )}
          {!isAgentSession && (
            <>
              <div
                className={cn("mt-4 flex flex-wrap gap-2", (isCenteredCreationEmpty || isPageAssistant) && "mx-auto max-w-192 justify-center")}
                aria-label={t("chat.workspaceChatPage.quickEntrance")}
              >
                {suggestions.map(({ label, icon: Icon }) => (
                  <Button
                    className="h-auto min-h-8 max-w-full gap-1.5 px-3.5 py-1.5 text-left font-normal whitespace-normal text-muted-foreground text-sm"
                    key={label}
                    size="sm"
                    type="button"
                    variant="outline"
                    onClick={() => {
                      if (!isPromptEntry && !assistant) { onSendSuggestion(label); return; }
                      onSetInputSuggestion(label);
                      requestAnimationFrame(onFocusInput);
                    }}
                  >
                    <Icon size={13} />
                    {label}
                  </Button>
                ))}
              </div>
              {creationStageOne && !creationStageOne.hideManualFooter && (
                <div className="mt-5 flex justify-center">
                  <Button type="button" variant="ghost" size="sm" onClick={creationStageOne.onManualCreate}>
                    {creationStageOne.manualLabel}
                  </Button>
                </div>
              )}
              {!assistant && (
                <p className="mt-5 text-xs text-muted-foreground">
                  {t("chat.workspaceChatPage.firstTimeHereClickGettingStartedIn")}
                </p>
              )}
            </>
          )}
          {!isAgentSession && !assistant && <WorkspaceChatResourceSummary {...resourceSummary} />}
        </div>
      </div>
      {!isCenteredEmpty && (
        <div className={cn("min-h-0 shrink overflow-y-auto bg-surface-raised px-4 @min-[640px]/mainchat:px-8", assistant && !isPageAssistant ? "pt-2 pb-3" : "pt-5 pb-5")} data-slot="chat-composer-viewport">
          <div className="mx-auto max-w-192">
            {composerHeader && (
              <div className="mb-3 flex justify-center" data-slot="creation-composer-header">
                {composerHeader}
              </div>
            )}
            {composer}
            {sendError && <div className="mt-2.5">{sendError}</div>}
            {assistant && !isPageAssistant && (
              <p className="mt-1.5 text-center text-2xs text-muted-foreground">
                {t("chat.workspaceChatPage.independentAssistantConversationDoesNotChangeThe")}
              </p>
            )}
          </div>
        </div>
      )}
    </section>
  );
}
