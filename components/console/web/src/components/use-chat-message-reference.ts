import { useCallback, useRef, useState, type Dispatch, type SetStateAction } from "react";
import type { ChatMessageReference } from "../lib/types";

export type ChatMessageReferenceDrafts = Record<string, ChatMessageReference>;
export type ChatMessageReferenceDraftStore = {
  messageReferenceDrafts: ChatMessageReferenceDrafts;
  setMessageReferenceDrafts: Dispatch<SetStateAction<ChatMessageReferenceDrafts>>;
};

/** 引用和正文使用相同作用域，存于 Shell 内存；不跨会话迁移来源身份。 */
export function useChatMessageReference(scope: string, store?: Partial<ChatMessageReferenceDraftStore>) {
  const [local, setLocal] = useState<ChatMessageReferenceDrafts>({});
  const drafts = store?.messageReferenceDrafts ?? local;
  const setDrafts = store?.setMessageReferenceDrafts ?? setLocal;
  const reference = drafts[scope];
  const current = useRef<ChatMessageReference | undefined>(reference);
  current.current = reference;
  const setReference = useCallback((value: ChatMessageReference | undefined) => {
    current.current = value;
    setDrafts(previous => {
      if (previous[scope] === value) return previous;
      const next = { ...previous };
      if (value) next[scope] = value;
      else delete next[scope];
      return next;
    });
  }, [scope, setDrafts]);
  const clearSubmitted = (key: string, submitted?: ChatMessageReference) => setDrafts(previous => {
    if (!submitted || previous[key] !== submitted) return previous;
    const next = { ...previous };
    delete next[key];
    return next;
  });
  return { reference, setReference, current, scope, clearSubmitted };
}
