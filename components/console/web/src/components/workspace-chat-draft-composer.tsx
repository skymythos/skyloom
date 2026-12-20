import { memo, useSyncExternalStore, type ReactNode } from "react";
import { ChatPromptInput, type ChatPromptInputProps } from "./chat-prompt-input";
import { ComposerSendControls, type ComposerSendControlsProps } from "./composer-send-controls";
import { ConversationComposer, ConversationComposerToolbar } from "./ui/conversation-composer";
import { useComposerPrediction } from "./use-composer-prediction";
import { useI18n } from "./use-i18n";
import type { ChatTextDraftChannel } from "./workspace-chat-draft-provider";

const noSubscribe = () => () => undefined;

export interface WorkspaceChatDraftComposerProps {
  draftChannel?: ChatTextDraftChannel;
  draftKey: string;
  externalInput?: string;
  onInputChange: (value: string) => void;
  assistantScope: string;
  composerDisabled: boolean;
  submittingMessage: boolean;
  onSendText: (text: string) => void;
  queue?: ReactNode;
  defaultShortcuts?: ReactNode;
  prediction: {
    scope: string;
    workspaceId: string;
    conversationId: string;
    turn?: { id: string; revision: number; status: string };
    enabled: boolean;
  };
  sendRule: {
    baseCanSend: boolean;
    modelOrRuntimeBlocked: boolean;
    allowSideCommand: boolean;
  };
  beforePrompt?: ReactNode;
  promptKey?: string;
  promptProps: Omit<ChatPromptInputProps, "value" | "prediction" | "onDismissPrediction" | "onChange">;
  toolbarLeading?: ReactNode;
  toolbarTrailingBeforeSend?: ReactNode;
  sendControlsProps: Omit<ComposerSendControlsProps, "canSend">;
  afterToolbar?: ReactNode;
  footerLeading?: ReactNode;
}

/** 仅在输入敏感子树内订阅文本草稿变化，隔离每次击键对页面和消息流的重渲染。 */
export const WorkspaceChatDraftComposer = memo(function WorkspaceChatDraftComposer({
  draftChannel,
  draftKey,
  externalInput,
  onInputChange,
  assistantScope,
  composerDisabled,
  submittingMessage,
  onSendText,
  queue,
  defaultShortcuts,
  prediction,
  sendRule,
  beforePrompt,
  promptKey,
  promptProps,
  toolbarLeading,
  toolbarTrailingBeforeSend,
  sendControlsProps,
  afterToolbar,
  footerLeading,
}: WorkspaceChatDraftComposerProps) {
  const { t } = useI18n();
  const channelInput = useSyncExternalStore(
    draftChannel?.subscribe ?? noSubscribe,
    () => draftChannel ? draftChannel.getValue(draftKey) : "",
  );
  const input = draftChannel ? channelInput : (externalInput ?? "");

  const composerPrediction = useComposerPrediction({
    scope: prediction.scope,
    workspaceId: prediction.workspaceId,
    conversationId: prediction.conversationId,
    turn: prediction.turn,
    draft: input,
    enabled: prediction.enabled,
  });

  const trimmedInput = input.trim();
  const bypassModelCheck = trimmedInput === "/clean" || (sendRule.allowSideCommand && /^\/side(?:\s|$)/.test(trimmedInput));
  const canSendPrompt = sendRule.baseCanSend && Boolean(trimmedInput) && !(sendRule.modelOrRuntimeBlocked && !bypassModelCheck);

  return (
    <ConversationComposer
      assistant={{
        scope: assistantScope,
        value: input,
        onSend: (text) => { onSendText(text); },
        disabled: composerDisabled,
        isSendDisabled: submittingMessage || !canSendPrompt,
      }}
      queue={queue}
      footerLeading={footerLeading}
      shortcuts={composerPrediction.text ? t("chat.composer.predictionShortcuts") : defaultShortcuts}
    >
      {beforePrompt}
      <ChatPromptInput
        key={promptKey}
        {...promptProps}
        value={input}
        prediction={composerPrediction.text}
        onDismissPrediction={composerPrediction.dismiss}
        onChange={onInputChange}
      />
      <ConversationComposerToolbar
        leading={toolbarLeading}
        trailing={(
          <>
            {toolbarTrailingBeforeSend}
            <ComposerSendControls {...sendControlsProps} canSend={canSendPrompt} />
          </>
        )}
      />
      {afterToolbar}
    </ConversationComposer>
  );
});
