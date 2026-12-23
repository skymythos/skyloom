import { useCallback, useEffect, useRef, useState } from "react";

type Input = { scopeKey: string; mainId: string; requestedThreadId?: string };
type TabState = { scopeKey: string; mainId: string; requestedId?: string; threadIds: string[] };

function threadId(value: unknown, mainId: string) {
  return typeof value === "string" && value.length > 0 && value.length <= 512 && value !== mainId && !/[\u0000-\u001f]/.test(value) ? value : undefined;
}
function storageKey(scopeKey: string, mainId: string) {
  return `fusion-project-conversation-tabs:${JSON.stringify([scopeKey, mainId])}`;
}
function readThreadIds(scopeKey: string, mainId: string): string[] {
  if (!scopeKey || !mainId) return [];
  try {
    const raw = sessionStorage.getItem(storageKey(scopeKey, mainId));
    if (!raw || raw.length > 128 * 1024) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return [...new Set(parsed.map(value => threadId(value, mainId)).filter((value): value is string => Boolean(value)))];
  } catch { return []; }
}
function initialState({ scopeKey, mainId, requestedThreadId }: Input): TabState {
  const requestedId = threadId(requestedThreadId, mainId);
  const threadIds = readThreadIds(scopeKey, mainId);
  if (requestedId && !threadIds.includes(requestedId)) threadIds.push(requestedId);
  return { scopeKey, mainId, requestedId, threadIds };
}

/**
 * 标签只持久化当前浏览器会话的 ID，正文与执行生命周期仍由原工作台负责。
 * URL 变化打开对应 Thread；关闭时记住已处理的 URL，避免导航尚未完成就把标签重新加入。
 * 例如 main,A,B 且 URL=A，close(A) → B；同 URL 的普通重渲染不会重新打开 A。
 */
export function useProjectConversationTabs(input: Input) {
  const { scopeKey, mainId } = input;
  const requestedId = threadId(input.requestedThreadId, mainId);
  const [state, setState] = useState(() => initialState(input));
  let current = state;
  if (state.scopeKey !== scopeKey || state.mainId !== mainId) current = initialState(input);
  else if (state.requestedId !== requestedId) current = {
    ...state, requestedId,
    threadIds: requestedId && !state.threadIds.includes(requestedId) ? [...state.threadIds, requestedId] : state.threadIds,
  };
  if (current !== state) setState(current);
  const latest = useRef(current);
  latest.current = current;
  const activeId = requestedId && current.threadIds.includes(requestedId) ? requestedId : mainId;

  useEffect(() => {
    if (!scopeKey || !mainId) return;
    try { sessionStorage.setItem(storageKey(scopeKey, mainId), JSON.stringify(current.threadIds)); }
    catch { /* 存储不可用时仍可在当前挂载内打开和关闭标签。 */ }
  }, [scopeKey, mainId, current.threadIds]);

  const open = useCallback((value: string) => {
    const id = threadId(value, mainId);
    const previous = latest.current;
    if (!id || previous.scopeKey !== scopeKey || previous.mainId !== mainId || previous.threadIds.includes(id)) return;
    const next = { ...previous, threadIds: [...previous.threadIds, id] };
    latest.current = next; setState(next);
  }, [scopeKey, mainId]);
  const close = useCallback((id: string) => {
    const previous = latest.current;
    const index = previous.threadIds.indexOf(id);
    if (previous.scopeKey !== scopeKey || previous.mainId !== mainId || id === mainId || index < 0) return;
    const ids = previous.threadIds.filter(value => value !== id);
    const selected = previous.requestedId && previous.threadIds.includes(previous.requestedId) ? previous.requestedId : mainId;
    const nextActive = selected === id ? ids[index] ?? ids[index - 1] ?? mainId : selected;
    const next = { ...previous, threadIds: ids };
    latest.current = next; setState(next);
    return nextActive;
  }, [scopeKey, mainId]);
  return { threadIds: current.threadIds, activeId, open, close };
}
