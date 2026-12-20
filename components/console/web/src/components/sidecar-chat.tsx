import { ApiClientError } from "../api/errors";
import { HTTPClientError } from "../lib/http-error";
import { MessageContentRenderer } from "./assistant-ui/message-content-renderer";
import { assistantMessageContent, chatContentText, readChatContent } from "../lib/chat-message-content";
import { renderChatFeedback, type ChatFeedback } from "../lib/i18n/chat-feedback";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { type ReactNode, lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowUp, FileText, MessageSquarePlus, Quote, X } from "lucide-react";
import { sendSidecarChat, type SidecarChatMessage, type SidecarChatResponse } from "../lib/http-api";
import type { ChatConversationType } from "../lib/types";
import { cn } from "../lib/utils";
import { parseChatFileMessage } from "./chat-file-message";
import { referenceLabel } from "./session-editor-state";
import { ChatContextIndicator } from "./chat-context-indicator";
import { ChatModelPicker, useChatModelChoice } from "./chat-model-picker";
import { Button } from "./ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { Textarea } from "./ui/textarea";
import { AssistantComposer } from "./assistant-ui/assistant-composer";
import { ChatReply, ChatMessageActions, ChatUserMessage } from "./chat-message-presentation";
import { AgentThinkingStatus } from "./agent-thinking-status";
import { ChatMessageStream } from "./chat-message-stream";
import { AgentAvatar, AssistantAvatar } from "./agent-avatar";
import { AssistantMessages, AssistantThread } from "./assistant-ui/assistant-thread";

const ChatMarkdown = lazy(() => import("./result-markdown").then((module) => ({ default: module.ResultMarkdown })));
type SidecarViewMessage = SidecarChatMessage & { id: string };

export type SidecarChatSource = {
  workspaceId: string;
  conversationId: string;
  messageId: string;
  text: string;
  conversationType: ChatConversationType;
  runtimeId?: string;
  initialText?: string;
  autoSend?: boolean;
  nonce: string;
};

// 消息和请求只属于本次挂载。source 是服务端继承上下文的锚点；引用 chip 只展示它，不改变请求边界。
type SidecarChatProps = {
  source: SidecarChatSource;
  disabled?: boolean;
  controls?: ReactNode;
  onClose: () => void;
};
export function SidecarChat(props: SidecarChatProps) {
  const { source } = props;
  return <SidecarChatInstance key={JSON.stringify([source.workspaceId, source.conversationId, source.messageId, source.nonce])} {...props} />;
}
function SidecarChatInstance({ source, controls, onClose, disabled = false }: SidecarChatProps) {
  const { t } = useI18n();
  const [messages, setMessages] = useState<SidecarChatMessage[]>([]);
  const [text, setText] = useState(source.initialText ?? "");
  const [pendingText, setPendingText] = useState("");
  const [error, setError] = useState<ChatFeedback>("");
  const [usage, setUsage] = useState<SidecarChatResponse["contextUsage"]>();
  const requestRef = useRef<AbortController | null>(null);
  const initialSendConsumedRef = useRef(false);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const formRef = useRef<HTMLFormElement>(null);
  const models = useChatModelChoice(source.workspaceId, source.nonce, source.conversationType, source.runtimeId);
  const sourceMessage = parseChatFileMessage(source.text, source.workspaceId, source.conversationId);
  const assistant = source.conversationType === "assistant_chat";
  const Avatar = assistant ? AssistantAvatar : AgentAvatar;
  const speakerName = assistant ? t("common.assistant") : t("product.skybot");
  const unavailable = disabled || models.catalog.isPending || models.catalog.isError || models.unavailable;
  const empty = messages.length === 0 && !pendingText;
  const scope = useMemo(
    () => JSON.stringify([source.workspaceId, source.conversationId, source.messageId, source.nonce]),
    [source.workspaceId, source.conversationId, source.messageId, source.nonce],
  );
  // Sidecar 历史只追加成功轮次，位置 id 在本次临时挂载中保持稳定。
  const viewMessages: SidecarViewMessage[] = useMemo(
    () => messages.map((message, index) => ({ ...message, id: `${scope}:${index}` })),
    [messages, scope],
  );

  useEffect(() => () => { requestRef.current?.abort(); }, []);
  useEffect(() => { inputRef.current?.focus(); }, []);

  const close = () => {
    requestRef.current?.abort();
    requestRef.current = null;
    onClose();
  };
  const send = useCallback(async (submittedText: string) => {
    const submitted = submittedText.trim();
    if (!submitted || requestRef.current || unavailable) return;
    initialSendConsumedRef.current = true;
    const controller = new AbortController();
    requestRef.current = controller;
    setPendingText(submitted);
    setError("");
    try {
      const result = await sendSidecarChat({
        workspaceId: source.workspaceId,
        parentConversationId: source.conversationId,
        parentMessageId: source.messageId,
        messages,
        text: submitted,
        modelRef: assistant ? undefined : models.model,
      }, controller.signal);
      if (controller.signal.aborted) return;
      const content = result.content === undefined ? undefined : readChatContent(result.content);
      setMessages((current) => [...current, { role: "user", text: submitted }, { role: "assistant", text: chatContentText(content, result.text), content, contentRevision: result.contentRevision }]);
      setUsage(result.contextUsage);
      setText((current) => current.trim() === submitted ? "" : current);
    } catch (cause) {
      if (!controller.signal.aborted) {
        if ((cause instanceof ApiClientError || cause instanceof HTTPClientError) && [401, 403, 404].includes(cause.status)) {
          setMessages(current => current.map(message => ({ ...message, content: message.content?.filter(part => part.type === "text") })));
        }
        setText(current => current || submittedText);
        setError({ render: (currentT) => sidecarFailureMessage(cause, currentT) });
      }
    } finally {
      if (!controller.signal.aborted) {
        requestRef.current = null;
        setPendingText("");
        inputRef.current?.focus();
      }
    }
  }, [unavailable, source.workspaceId, source.conversationId, source.messageId, messages, assistant, models.model]);

  useEffect(() => {
    if (!source.autoSend || initialSendConsumedRef.current || unavailable) return;
    // 排队消息在模型就绪后自动问一次；延后一轮微任务，让 StrictMode 的试挂载先清理。
    // 请求失败保留草稿但不自动重发；用户编辑后也交回手动发送，避免模型迟到时发送新草稿。
    let cancelled = false;
    queueMicrotask(() => { if (!cancelled) formRef.current?.requestSubmit(); });
    return () => { cancelled = true; };
  }, [source.autoSend, unavailable, send]);

  return <AssistantThread scope={scope} items={viewMessages} getMessage={(message) => ({ id: message.id, role: message.role, content: assistantMessageContent(message.content, message.text) })}><aside className="@container/sidecar h-full min-h-0 w-full min-w-0 bg-background" aria-label={t("chat.sidecarChat.temporarySideChat")}><Tabs value="sidecar" className="flex h-full min-h-0 flex-col">
    <header className="flex min-h-16 shrink-0 items-center justify-between gap-2 border-b border-border px-3 py-2" aria-label={t("chat.sidecarChat.sideChatTabBar")}>
      <div className="flex min-w-0 items-center rounded-lg bg-muted">
        <TabsList aria-label={t("chat.sidecarChat.sideChatTab")} variant="pills" className="h-8">
          <TabsTrigger value="sidecar" variant="list" className="min-h-7 rounded-lg px-3 py-1"><MessageSquarePlus size={14} />{t("chat.sidecarChat.sideChat")}</TabsTrigger>
        </TabsList>
        <Button variant="ghost" size="icon" type="button" className="ml-1 size-7 min-h-7" aria-label={t("chat.sidecarChat.closeSideChat")} onClick={close}><X size={14} /></Button>
      </div>
      {controls && <div className="min-w-0 shrink-0">{controls}</div>}
    </header>
    <TabsContent value="sidecar" className="flex min-h-0 flex-1 flex-col">
    <div className={cn("flex min-h-0 flex-1 flex-col overflow-hidden", empty && "items-center justify-center px-5 py-6")} aria-label={t("chat.sidecarChat.sideChatMessage")}>
      {empty ? <div className="px-4 text-center" data-slot="sidecar-empty">
        <MessageSquarePlus className="mx-auto mb-4 size-6 text-muted-foreground" aria-hidden="true" />
        <h2 className="text-base font-medium">{t("chat.sidecarChat.sideChat")}</h2>
        <p className="mt-3 text-xs leading-6 text-muted-foreground">{t("chat.sidecarChat.sideChatsAreTemporaryConversationsAndWill")}</p>
      </div> : <ChatMessageStream scrollKey={`sidecar:${scope}`} messages={viewMessages} assistantLabel={speakerName}><div className="mx-auto w-full max-w-2xl">
        <AssistantMessages<SidecarViewMessage> windowed>{(message) => message.role === "user" ? <ChatUserMessage key={message.id} data-chat-message-id={message.id}><div className="whitespace-pre-wrap break-words rounded-xl bg-info/10 px-4 py-3 text-sm leading-7">{message.text}</div></ChatUserMessage> : <ChatReply key={message.id} data-chat-message-id={message.id} layout="slack" avatar={<Avatar state="idle" size={24} label={speakerName} />} heading={speakerName} actions={<ChatMessageActions text={message.text} />}><MessageContentRenderer content={unavailable ? message.content?.filter(part => part.type === "text") : message.content} text={message.text} contentRevision={message.contentRevision} source={{ workspaceId: source.workspaceId, conversationId: source.conversationId, scopeKey: scope, messageId: message.id }} renderText={text => <Suspense fallback={text}><ChatMarkdown content={text} /></Suspense>} /></ChatReply>}</AssistantMessages>
        {pendingText && <><ChatUserMessage><p className="whitespace-pre-wrap break-words rounded-xl bg-info/10 px-4 py-3 text-sm leading-7">{pendingText}</p></ChatUserMessage><ChatReply layout="slack" avatar={<Avatar state="idle" size={24} label={speakerName} />} heading={speakerName}><AgentThinkingStatus label={t("chat.sidecarChat.thinking")} /></ChatReply></>}
      </div></ChatMessageStream>}
    </div>
    <div className="mx-auto w-full max-w-3xl shrink-0 px-3 pb-3 @min-[300px]/sidecar:px-6 @min-[420px]/sidecar:px-8">
      <AssistantComposer ref={formRef} scope={scope} value={text} onSend={send} isSendDisabled={Boolean(pendingText) || unavailable} className="rounded-2xl border border-border bg-background p-3 shadow-sm">
        <Popover>
          <PopoverTrigger asChild><Button type="button" variant="outline" size="sm" className="mb-1 min-h-7 rounded-lg px-2 py-1 text-2xs" aria-label={t("chat.sidecarChat.view1Reference")}><Quote size={12} />{t("chat.sidecarChat.1Reference")}</Button></PopoverTrigger>
          <PopoverContent side="top" align="start" className="max-h-[min(24rem,70vh)] w-90 overflow-y-auto p-4">
            <h3 className="mb-3 text-xs font-medium">{t("chat.sidecarChat.fromMainSession")}</h3>
            {sourceMessage.body && <blockquote className="break-words border-l-2 border-border pl-3 text-xs leading-6 text-muted-foreground [overflow-wrap:anywhere]">{sourceMessage.body}</blockquote>}
            {sourceMessage.references.map((reference, index) => <div key={index} className="mt-3 min-w-0 rounded-lg bg-surface-subtle p-2 text-xs">
              <p className="break-words text-muted-foreground [overflow-wrap:anywhere]"><FileText size={12} className="mr-1 inline" />{referenceLabel(reference)}{reference.unsaved ? t("chat.sidecarChat.snapshotNotSaved") : ""}</p>
              <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{reference.content}</pre>
            </div>)}
          </PopoverContent>
        </Popover>
        <Textarea ref={inputRef} className="min-h-16 w-full resize-none border-0 bg-transparent shadow-none focus-visible:ring-0" data-sidecar-chat-input aria-label={t("chat.sidecarChat.sideChatInput")} placeholder={t("chat.sidecarChat.feelFreeToAskQuestions")} value={text} onChange={(event) => { initialSendConsumedRef.current = true; setText(event.target.value); }} />
        {error && <p className="mt-1 text-xs text-destructive" role="alert">{renderChatFeedback(t, error)}</p>}
        <div data-slot="composer-toolbar" className="mt-2 flex min-w-0 flex-nowrap items-center justify-between gap-1">
          <div className="flex min-w-0 items-center gap-2"><span className="hidden text-2xs text-muted-foreground @min-[480px]/sidecar:inline">{t("chat.sidecarChat.notParticipatingInTheAccumulationOfExperience")}</span><ChatContextIndicator usage={usage} /></div>
          <div className="flex min-w-0 flex-1 items-center justify-end gap-1">
            <ChatModelPicker catalog={models.catalog.data} model={models.model} assistant={assistant} loading={models.catalog.isPending} failed={models.catalog.isError} disabled={Boolean(pendingText)} onChange={models.onChange} onRetry={() => void models.catalog.refetch()} />
            <Button type="submit" size="icon" aria-label={t("chat.sidecarChat.sendSideChat")} disabled={!text.trim() || Boolean(pendingText) || unavailable}><ArrowUp size={16} /></Button>
          </div>
        </div>
      </AssistantComposer>
    </div>
    </TabsContent>
  </Tabs></aside></AssistantThread>;
}

function sidecarFailureMessage(cause: unknown, t: Translator = fallbackTranslator) {
  const code = cause && typeof cause === "object" && typeof (cause as { code?: unknown }).code === "string" ? (cause as { code: string }).code : "";
  if (code === "chat.sidecar_read_only_unsupported") return t("chat.sidecarChat.theCurrentAgentDoesNotSupportTemporary");
  if (code === "chat.sidecar_capacity") return t("chat.sidecarChat.theTemporarySideChatCapacityIsFull");
  if (code === "chat.sidecar_start_failed") return t("chat.sidecarChat.theTemporarySideChatFailedToStart");
  return t("chat.sidecarChat.theSideChatFailedToBeSent");
}
