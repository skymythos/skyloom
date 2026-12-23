import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type Dispatch,
  type PropsWithChildren,
  type SetStateAction,
} from "react";
import { ClientDraftScopeContext, type ClientDraftScope } from "../lib/client-draft-scope";
import type { ChatLocalDirectoryBinding } from "../lib/types";
import type { GitRepositoryDraft } from "./git-repositories-editor";
import type { ChatCapabilityDraftStore } from "./use-chat-capability-draft";
import type { ChatAgentMention } from "./chat-prompt-input";
import type { ChatMessageReferenceDraftStore } from "./use-chat-message-reference";

export interface ChatDraftMetadata {
  mention?: ChatAgentMention;
  employeeId?: string;
  agentCandidate?: { assetId: string; releaseVersion?: string; displayName?: string };
}

export interface ChatDraftMetadataStore {
  metadataDrafts: Record<string, ChatDraftMetadata>;
  setMetadataDrafts: Dispatch<SetStateAction<Record<string, ChatDraftMetadata>>>;
}

export interface WorkspaceChatDraftStore extends ChatCapabilityDraftStore, ChatMessageReferenceDraftStore, ChatDraftMetadataStore {
  questionDrafts: Record<string, Record<string, unknown>>;
  setQuestionDrafts: Dispatch<SetStateAction<Record<string, Record<string, unknown>>>>;
  drafts: Record<string, string>;
  setDrafts: Dispatch<SetStateAction<Record<string, string>>>;
  quickChatDrafts: Record<string, string>;
  setQuickChatDrafts: Dispatch<SetStateAction<Record<string, string>>>;
  repositoryDrafts: Record<string, GitRepositoryDraft[]>;
  setRepositoryDrafts: Dispatch<SetStateAction<Record<string, GitRepositoryDraft[]>>>;
  localDirectoryDrafts: Record<string, ChatLocalDirectoryBinding[]>;
  setLocalDirectoryDrafts: Dispatch<SetStateAction<Record<string, ChatLocalDirectoryBinding[]>>>;
}

export interface ChatTextDraftChannel {
  subscribe: (listener: () => void) => () => void;
  getSnapshot: () => Record<string, string>;
  getValue: (key: string) => string;
  setDrafts: Dispatch<SetStateAction<Record<string, string>>>;
  clear: () => void;
}

type WorkspaceChatNonTextDraftStore = Omit<WorkspaceChatDraftStore, "drafts" | "setDrafts">;

const WorkspaceChatNonTextDraftContext = createContext<WorkspaceChatNonTextDraftStore | undefined>(undefined);
const WorkspaceChatDraftTextChannelContext = createContext<ChatTextDraftChannel | undefined>(undefined);
type ChatNonTextDraftData = Pick<WorkspaceChatNonTextDraftStore, "questionDrafts" | "capabilityDrafts" | "messageReferenceDrafts" | "metadataDrafts" | "quickChatDrafts" | "repositoryDrafts" | "localDirectoryDrafts">;
type OwnedDrafts = { scope?: ClientDraftScope; epoch: number; data: ChatNonTextDraftData };
const emptyDrafts = (): ChatNonTextDraftData => ({ questionDrafts: {}, capabilityDrafts: {}, messageReferenceDrafts: {}, metadataDrafts: {}, quickChatDrafts: {}, repositoryDrafts: {}, localDirectoryDrafts: {} });
const EMPTY_TEXT_DRAFTS: Record<string, string> = {};
const emptyTextDrafts = () => EMPTY_TEXT_DRAFTS;
const noSubscribe = () => () => undefined;
const standaloneEpoch = () => 0;

/** 隔离频繁变化的正文输入草稿，避免击键重渲染外层 Provider 与消息流。 */
export function createChatTextDraftChannel(valid: () => boolean = () => true): ChatTextDraftChannel {
  let drafts: Record<string, string> = {};
  const listeners = new Set<() => void>();
  const notify = () => {
    listeners.forEach(listener => listener());
  };
  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    getSnapshot: () => drafts,
    getValue: (key) => drafts[key] ?? "",
    setDrafts: (action) => {
      if (!valid()) return;
      const next = typeof action === "function" ? action(drafts) : action;
      if (next === drafts) return;
      drafts = next;
      notify();
    },
    clear: () => {
      if (Object.keys(drafts).length === 0) return;
      drafts = {};
      notify();
    },
  };
}

/** 未发送正文与选择共用 owner；同作用域切页保留，退出、撤权与 Workspace 变化清理。 */
export function WorkspaceChatDraftProvider({ children }: PropsWithChildren) {
  const scope = useContext(ClientDraftScopeContext);
  const epoch = useSyncExternalStore(scope?.subscribe ?? noSubscribe, scope?.getSnapshot ?? standaloneEpoch);
  const empty = useMemo(emptyDrafts, [scope, epoch]);
  const [stored, setStored] = useState<OwnedDrafts>(() => ({ scope, epoch, data: empty }));
  const data = stored.scope === scope && stored.epoch === epoch ? stored.data : empty;
  const textChannel = useMemo(
    () => createChatTextDraftChannel(scope?.capture() ?? (() => true)),
    [scope, epoch],
  );
  useEffect(() => {
    setStored(current => current.scope === scope && current.epoch === epoch ? current : { scope, epoch, data: emptyDrafts() });
    if (!scope) return;
    const stopStoredClear = scope.onClear(() => setStored({ scope, epoch: scope.getSnapshot(), data: emptyDrafts() }));
    const stopTextClear = scope.onClear(() => textChannel.clear());
    return () => {
      stopStoredClear();
      stopTextClear();
    };
  }, [scope, epoch, textChannel]);
  const setters = useMemo(() => {
    const valid = scope?.capture() ?? (() => true);
    const setter = <K extends keyof ChatNonTextDraftData,>(field: K): Dispatch<SetStateAction<ChatNonTextDraftData[K]>> => action => {
      if (!valid()) return;
      setStored(current => {
        if (!valid()) return current;
        const previous = current.scope === scope && current.epoch === epoch ? current.data : emptyDrafts();
        const next = typeof action === "function" ? action(previous[field]) : action;
        if (next === previous[field]) return current;
        return { scope, epoch, data: { ...previous, [field]: next } };
      });
    };
    return { setQuestionDrafts: setter("questionDrafts"), setCapabilityDrafts: setter("capabilityDrafts"), setMessageReferenceDrafts: setter("messageReferenceDrafts"), setMetadataDrafts: setter("metadataDrafts"), setQuickChatDrafts: setter("quickChatDrafts"), setRepositoryDrafts: setter("repositoryDrafts"), setLocalDirectoryDrafts: setter("localDirectoryDrafts") };
  }, [scope, epoch]);
  const nonTextValue = useMemo(() => ({ ...data, ...setters }), [data, setters]);
  return <WorkspaceChatNonTextDraftContext.Provider value={nonTextValue}>
    <WorkspaceChatDraftTextChannelContext.Provider value={textChannel}>{children}</WorkspaceChatDraftTextChannelContext.Provider>
  </WorkspaceChatNonTextDraftContext.Provider>;
}

/** 仅读取非文本草稿与设置器，不订阅文本输入变化。 */
export function useWorkspaceChatNonTextDraftStore() {
  return useContext(WorkspaceChatNonTextDraftContext);
}

/** 读取共享输入正文草稿通道，供局部组件按需订阅。 */
export function useWorkspaceChatTextDraftChannel() {
  return useContext(WorkspaceChatDraftTextChannelContext);
}

/** 未在 Shell 下挂载时返回 undefined，供独立页面测试与兼容消费者保留本地 fallback。 */
export function useWorkspaceChatDraftStore(): WorkspaceChatDraftStore | undefined {
  const nonText = useContext(WorkspaceChatNonTextDraftContext);
  const textChannel = useContext(WorkspaceChatDraftTextChannelContext);
  const drafts = useSyncExternalStore(
    textChannel?.subscribe ?? noSubscribe,
    textChannel?.getSnapshot ?? emptyTextDrafts,
  );
  return useMemo(() => {
    if (!nonText || !textChannel) return undefined;
    return { ...nonText, drafts, setDrafts: textChannel.setDrafts };
  }, [nonText, textChannel, drafts]);
}

/** 未发送的协作选择与正文共用草稿身份；独立页面也保留相同的作用域隔离。 */
export function useChatDraftMetadata(key: string, store?: Partial<ChatDraftMetadataStore>) {
  const [local, setLocal] = useState<Record<string, ChatDraftMetadata>>({});
  const drafts = store?.metadataDrafts ?? local;
  const setDrafts = store?.setMetadataDrafts ?? setLocal;
  const update = useCallback((change: (current: ChatDraftMetadata) => ChatDraftMetadata) => {
    setDrafts(current => {
      const next = change(current[key] ?? {});
      const result = { ...current };
      if (next.employeeId || next.agentCandidate || next.mention) result[key] = next;
      else delete result[key];
      return result;
    });
  }, [key, setDrafts]);
  const move = useCallback((target: string) => {
    setDrafts(current => {
      if (target === key || !current[key]) return current;
      const next = { ...current, [target]: { ...current[target], ...current[key] } };
      delete next[key];
      return next;
    });
  }, [key, setDrafts]);
  return { metadata: drafts[key] ?? {}, update, move };
}
