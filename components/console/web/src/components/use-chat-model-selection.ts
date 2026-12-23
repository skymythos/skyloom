import { useEffect, useMemo, useState } from "react";
import { useClientDraftScope, type ClientDraftScope } from "../lib/client-draft-scope";
import type { ModelRef } from "../lib/types";

export function validChatModel(model?: ModelRef): model is ModelRef {
  return Boolean(model && typeof model.gatewayId === "string" && model.gatewayId.trim() && typeof model.model === "string" && model.model.trim());
}

const owners = new WeakSet<ClientDraftScope>();
export const chatModelStoragePrefix = (owner: ClientDraftScope) => `fusion:chat-model:${JSON.stringify([owner.userId, owner.workspaceId])}:`;
const storagePrefix = chatModelStoragePrefix;

function clearStorage(prefix: string) {
  try {
    for (let index = localStorage.length - 1; index >= 0; index--) {
      const key = localStorage.key(index);
      if (key?.startsWith(prefix)) localStorage.removeItem(key);
    }
  } catch { /* 禁用浏览器存储时仍由 owner 清除内存选择。 */ }
}

function readSelection(key: string) {
  try {
    const value = JSON.parse(localStorage.getItem(key) ?? "null");
    if (validChatModel(value)) return { gatewayId: value.gatewayId, model: value.model };
  } catch { /* 损坏或不可读的偏好不覆盖历史模型。 */ }
}

/** Shell 恢复身份时即绑定清理，未重新打开聊天页的偏好也受退出与撤权约束。 */
export function registerChatModelStorage(owner: ClientDraftScope) {
  if (!owner.isActive || owners.has(owner)) return;
  owners.add(owner);
  owner.onClear(() => { owners.delete(owner); clearStorage(storagePrefix(owner)); });
}

/** 显式模型选择在关闭浏览器后仍可恢复；退出或撤权清理该用户的 Workspace 分区。 */
export function useChatModelSelection(workspaceId: string, scope: string) {
  const owner = useClientDraftScope(workspaceId);
  const key = storagePrefix(owner) + scope;
  const epoch = owner.getSnapshot();
  const localKey = `${epoch}/${key}`;
  const [choices, setChoices] = useState<Record<string, ModelRef>>({});
  useEffect(() => {
    const unsubscribe = owner.onClear(() => setChoices({}));
    registerChatModelStorage(owner);
    return unsubscribe;
  }, [owner, epoch]);
  const selected = useMemo(() => choices[localKey] ?? readSelection(key), [choices, localKey, key]);
  const active = owner.isActive && owner.workspaceId === workspaceId;
  const valid = owner.capture();
  const onChange = (value: ModelRef) => {
    if (!valid() || !active || !validChatModel(value)) return;
    const next = { gatewayId: value.gatewayId, model: value.model };
    setChoices(current => ({ ...current, [localKey]: next }));
    try { localStorage.setItem(key, JSON.stringify(next)); } catch { /* 存储受限时保留当前页面内的选择。 */ }
  };
  const transfer = (targetScope: string) => {
    if (!valid() || !active || !targetScope || targetScope === scope) return;
    const current = choices[localKey] ?? readSelection(key);
    if (!validChatModel(current)) return;
    const next = { gatewayId: current.gatewayId, model: current.model };
    const targetKey = storagePrefix(owner) + targetScope;
    const targetLocalKey = `${epoch}/${targetKey}`;
    setChoices(existing => ({ ...existing, [targetLocalKey]: next }));
    try { localStorage.setItem(targetKey, JSON.stringify(next)); } catch { /* 存储受限时保留当前页面内的选择。 */ }
  };
  return { model: active ? selected : undefined, onChange, transfer };
}
