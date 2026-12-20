import { lazy, memo, Suspense } from "react";
import { useI18n } from "./use-i18n";
import { cn } from "../lib/utils";
import { Popover, PopoverAnchor } from "./ui/popover";
import { Textarea } from "./ui/textarea";
import { CapabilityPickerPopover } from "../features/chat-prompt-input/capability-picker-popover";
import { InlineCommandPopover } from "../features/chat-prompt-input/inline-command-popover";
import type { ChatPromptInputProps } from "../features/chat-prompt-input/types";
import { useChatPromptController } from "../features/chat-prompt-input/use-chat-prompt-controller";

export type {
  ChatAgentMention,
  ChatCapabilityCandidate,
  ChatPromptInputHandle,
  ChatPromptInputProps,
  ChatSkillReference,
} from "../features/chat-prompt-input/types";

const LazyChatInlineEditor = lazy(() =>
  import("./chat-inline-editor").then((module) => ({ default: module.ChatInlineEditor })),
);

export const ChatPromptInput = memo(function ChatPromptInput(props: ChatPromptInputProps) {
  const {
    id,
    value,
    capabilityCandidates = [],
    catalogHeader,
    catalogFooter,
    onCatalogOpenChange,
    loading,
    failed,
    skillReferences,
    ariaLabel,
    disabled = false,
    inlineReferences,
    placeholder,
    canClean,
    catalogSelection = true,
    agentsLoading = false,
    agentsFailed = false,
    onRetryAgents,
    mention,
    onUploadFiles,
  } = props;
  const { t } = useI18n();
  const c = useChatPromptController(props);
  void canClean;

  return (
    <div
      data-slot="prompt-dropzone"
      className={cn("relative rounded-lg transition-colors", c.draggingFiles && "bg-primary/5 ring-2 ring-primary/40")}
      onDragEnter={c.handleDragOver}
      onDragOver={c.handleDragOver}
      onDragLeave={c.handleDragLeave}
      onDrop={c.handleDrop}
    >
      {c.draggingFiles && (
        <p role="status" className="mb-1 px-1 text-xs font-medium text-primary">
          {t("chat.chatPromptInput.dropFilesToUpload")}
        </p>
      )}
      <Popover modal={false} open={catalogSelection && c.skillPickerOpen} onOpenChange={c.setSkillPickerOpen}>
        <PopoverAnchor virtualRef={c.pickerAnchorRef} />
        <Popover modal={false} open={c.open} onOpenChange={(nextOpen) => { if (!nextOpen) c.setDismissed(true); }}>
          <PopoverAnchor asChild>
            {inlineReferences ? (
              <div ref={(node) => { c.anchorRef.current = node; }}>
                <Suspense
                  fallback={
                    <div
                      data-slot="prompt-editor-loading"
                      aria-busy="true"
                      className="min-h-8 w-full px-1 py-1 text-chat text-muted-foreground select-none"
                    >
                      {value || (c.visiblePrediction ?? placeholder)}
                    </div>
                  }
                >
                  <LazyChatInlineEditor
                    ref={c.richRef}
                    id={id}
                    value={value}
                    references={inlineReferences}
                    mention={mention}
                    pasteReferences={[...c.knownInline.current.values()]}
                    ariaLabel={ariaLabel}
                    placeholder={c.visiblePrediction ?? placeholder}
                    describedBy={c.visiblePrediction ? c.predictionDescriptionId : undefined}
                    disabled={disabled}
                    controls={c.open ? c.popupId : undefined}
                    activeDescendant={c.open ? c.activeDescendant : undefined}
                    onChange={c.onRichChange}
                    onCaretChange={c.syncCaretValue}
                    onKeyDown={c.onKeyDown}
                    onCompositionStart={c.onCompositionStart}
                    onCompositionEnd={c.onRichCompositionEnd}
                    onPasteFiles={onUploadFiles && !disabled ? onUploadFiles : undefined}
                  />
                </Suspense>
              </div>
            ) : (
              <Textarea
                data-interaction-draft
                id={id}
                variant="composer"
                className="text-chat"
                ref={c.setTextareaRef}
                aria-label={ariaLabel}
                aria-describedby={c.visiblePrediction ? c.predictionDescriptionId : undefined}
                aria-controls={c.open ? c.popupId : undefined}
                aria-activedescendant={c.open ? c.activeDescendant : undefined}
                rows={1}
                value={value}
                disabled={disabled}
                onChange={c.onValueChange}
                onSelect={(event) => c.syncCaret(event.currentTarget)}
                onClick={(event) => c.syncCaret(event.currentTarget)}
                onKeyDown={c.onKeyDown}
                onPaste={c.handleTextareaPaste}
                onCompositionStart={c.onCompositionStart}
                onCompositionEnd={c.onCompositionEnd}
                placeholder={c.visiblePrediction ?? placeholder}
              />
            )}
          </PopoverAnchor>
          {c.visiblePrediction && (
            <span id={c.predictionDescriptionId} className="sr-only">
              {t("chat.composer.predictionDescription", { text: c.visiblePrediction })}
            </span>
          )}
          <InlineCommandPopover
            popupId={c.popupId}
            mentionSearch={c.mentionSearch}
            context={c.context}
            catalogHeader={catalogHeader}
            loading={loading}
            failed={failed}
            agentsLoading={agentsLoading}
            agentsFailed={agentsFailed}
            onRetryAgents={onRetryAgents}
            capabilityCandidates={capabilityCandidates}
            candidates={c.candidates}
            mentionCandidates={c.mentionCandidates}
            enabledMentionCandidates={c.enabledMentionCandidates}
            activeCandidate={c.activeCandidate}
            activeCandidateId={c.activeCandidateId}
            activeInlineCandidate={c.activeInlineCandidate}
            setActiveCandidateId={c.setActiveCandidateId}
            onSelectMention={c.selectMention}
            onSelectCandidate={c.selectCandidate}
          />
        </Popover>
        <CapabilityPickerPopover
          categorized={Boolean(onCatalogOpenChange)}
          primaryMenuRef={c.primaryMenuRef}
          externalSearchRef={c.externalSearchRef}
          pickerOutside={c.pickerOutside}
          pickerCategory={c.pickerCategory}
          setPickerCategory={c.setPickerCategory}
          skillQuery={c.skillQuery}
          setSkillQuery={c.setSkillQuery}
          setSkillPickerOpen={c.setSkillPickerOpen}
          capabilityCandidates={capabilityCandidates}
          pickerCandidates={c.pickerCandidates}
          activePickerCandidate={c.activePickerCandidate}
          setActivePickerCandidateId={c.setActivePickerCandidateId}
          skillReferences={skillReferences}
          mention={mention}
          catalogHeader={catalogHeader}
          catalogFooter={catalogFooter}
          loading={loading}
          failed={failed}
          agentsLoading={agentsLoading}
          agentsFailed={agentsFailed}
          onRetryAgents={onRetryAgents}
          disabled={disabled}
          onPrimaryMenuKeyDown={c.onPrimaryMenuKeyDown}
          onPickerKeyDown={c.onPickerKeyDown}
          onSelectCandidate={c.selectSkillFromPicker}
          onRestoreFocus={c.restoreEditorFocus}
        />
      </Popover>
    </div>
  );
});
