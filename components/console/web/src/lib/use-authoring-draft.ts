import { useCallback, useState, type SetStateAction } from "react";
import { useClientDraftScope, type ClientDraftScope } from "./client-draft-scope";

const drafts = new WeakMap<ClientDraftScope, Map<string, unknown>>();
function values(scope: ClientDraftScope) {
  let cache = drafts.get(scope);
  if (!cache) {
    cache = new Map();
    drafts.set(scope, cache);
    scope.onClear(() => { cache!.clear(); drafts.delete(scope); });
  }
  return cache;
}
/** 编写中的任务只在当前登录身份的内存生命周期保留，不写浏览器持久存储。 */
export function useAuthoringDraft<T>(workspaceId: string, key: string, initial: () => T) {
  const scope = useClientDraftScope(workspaceId);
  const cache = scope.userId === "standalone" ? undefined : values(scope);
  const read = () => cache?.has(key) ? (cache.get(key) as T) : initial();
  const epoch = scope.getSnapshot();
  const [state, setState] = useState(() => ({ scope, key, epoch, value: read() }));
  const current = state.scope === scope && state.key === key && state.epoch === epoch;
  const value = current ? state.value : read();
  if (!current) setState({ scope, key, epoch, value });
  const update = useCallback(
    (next: SetStateAction<T>) =>
      setState((current) => {
        if (!scope.isActive || current.scope !== scope || current.epoch !== scope.getSnapshot()) return current;
        const result = typeof next === "function" ? (next as (previous: T) => T)(current.value) : next;
        if (scope.isActive) cache?.set(key, result);
        return { ...current, value: result };
      }),
    [scope, cache, key],
  );
  return [value, update] as const;
}
