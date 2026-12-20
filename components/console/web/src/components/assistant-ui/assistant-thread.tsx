import {
  AssistantRuntimeProvider,
  MessagePrimitive,
  ThreadPrimitive,
  useExternalStoreRuntime,
  type ExternalStoreAdapter,
  type ThreadMessageLike,
} from "@assistant-ui/react";
import { createContext, useContext, useMemo, type ReactNode } from "react";
import { ChatHistoryWindow } from "../chat-history-window";
import { ConsoleErrorBoundary } from "../console-error-boundary";
import { indexAssistantThreadItems } from "./assistant-thread-index";
import { DeferredAssistantParts } from "./assistant-parts-loader";
import {
  ASSISTANT_PART_KINDS,
  type AssistantPartsConfig,
} from "./assistant-parts-types";

export {
  type AssistantPartsConfig,
};

type ThreadItems = ReadonlyMap<string, unknown>;
const ThreadItemsContext = createContext<ThreadItems | null>(null);
const MessageChildrenContext = createContext<ReactNode>(null);
const MessagePartsContext = createContext<AssistantPartsConfig | null>(null);

export type AssistantThreadProps<T> = {
  scope: string;
  items: readonly T[];
  getMessage: (item: T) => ThreadMessageLike;
  /** 必须与 getMessage(item).id 相同；省略时沿用完整投影以读取 ID。 */
  getMessageId?: (item: T) => string;
  isRunning?: boolean;
  children: ReactNode;
};

// 业务消息仍是唯一权威；runtime 只投影交互语义，绝不写入伪造的发送消息。
export function AssistantThread<T>(props: AssistantThreadProps<T>) {
  return <ScopedThread key={props.scope} {...props} />;
}

function ScopedThread<T>({ items, getMessage, getMessageId, isRunning, children }: AssistantThreadProps<T>) {
  const byId = useMemo(() => indexAssistantThreadItems(items, getMessage, getMessageId), [items, getMessage, getMessageId]);
  const adapter = useMemo(() => ({
    messages: items,
    convertMessage: (item: T) => ({ ...getMessage(item), convertConfig: { joinStrategy: "none" as const } }),
    isRunning,
    isSendDisabled: true,
    onNew: async () => {},
  }), [items, getMessage, isRunning]);
  // ExternalStoreAdapter 的条件类型无法在未约束的宿主 T 上推导；运行时始终使用 convertMessage。
  const runtime = useExternalStoreRuntime<T>(adapter as ExternalStoreAdapter<T>);
  return <AssistantRuntimeProvider runtime={runtime}><ThreadItemsContext.Provider value={byId}>{children}</ThreadItemsContext.Provider></AssistantRuntimeProvider>;
}

export function AssistantMessages<T>({ children, parts, windowed = false, getAnchorId, getContextLabel }: { children: (item: T) => ReactNode; parts?: AssistantPartsConfig; windowed?: boolean; getAnchorId?: (item: T) => string; getContextLabel?: (item: T) => string | undefined }) {
  const byId = useContext(ThreadItemsContext);
  if (!byId) throw new Error("AssistantMessages requires AssistantThread");
  const entries = useMemo(() => [...byId].map(([id, item]) => ({ id, anchorId: getAnchorId?.(item as T) ?? id, contextLabel: getContextLabel?.(item as T), item: item as T })), [byId, getAnchorId, getContextLabel]);
  if (windowed) return <ChatHistoryWindow entries={entries}>{entry => <AssistantMessage id={entry.id} parts={parts}><HostMessage item={entry.item} render={children} contextLabel={entry.contextLabel} /></AssistantMessage>}</ChatHistoryWindow>;
  return <ThreadPrimitive.Messages>{({ message }) => {
    const item = byId.get(message.id) as T | undefined;
    if (item === undefined) return null;
    return <ConsoleErrorBoundary level="panel" resetKey={message.id}><MessageContent item={item} render={children} parts={parts} /></ConsoleErrorBoundary>;
  }}</ThreadPrimitive.Messages>;
}

function HostMessage<T>({ item, render, contextLabel }: { item: T; render: (item: T) => ReactNode; contextLabel?: string }) {
  return <>{contextLabel && <p role="note" data-slot="chat-history-context" className="mb-2 mt-3 text-xs font-medium text-muted-foreground">{contextLabel}</p>}{render(item)}</>;
}

// 在边界内部调用宿主 renderer，连同解析消息时的同步异常一起隔离。
function MessageContent<T>({ item, render, parts }: { item: T; render: (item: T) => ReactNode; parts?: AssistantPartsConfig }) {
  return <MessagePrimitive.Root className="contents">{render(item)}{parts ? <DeferredAssistantParts {...parts} /> : null}</MessagePrimitive.Root>;
}

// 虚拟列表由宿主管理 DOM 顺序；按 id 挂载库的消息上下文，避免按 index 错接流式内容。
export function AssistantMessage({ id, children, parts }: { id: string; children: ReactNode; parts?: AssistantPartsConfig }) {
  return <ConsoleErrorBoundary level="panel" resetKey={id}><MessageChildrenContext.Provider value={children}>
    <MessagePartsContext.Provider value={parts ?? null}>
      <ThreadPrimitive.Unstable_MessageById messageId={id} components={SINGLE_MESSAGE_COMPONENTS} />
    </MessagePartsContext.Provider>
  </MessageChildrenContext.Provider></ConsoleErrorBoundary>;
}

function SingleMessageContent() {
  const parts = useContext(MessagePartsContext);
  return <MessagePrimitive.Root className="contents">{useContext(MessageChildrenContext)}{parts ? <DeferredAssistantParts {...parts} /> : null}</MessagePrimitive.Root>;
}

const SINGLE_MESSAGE_COMPONENTS = { Message: SingleMessageContent };
