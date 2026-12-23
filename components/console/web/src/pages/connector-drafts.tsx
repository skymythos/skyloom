import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";
import { useIsMutating } from "@tanstack/react-query";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { useI18n } from "../components/use-i18n";

export type ConnectorDraft = { values: Record<string, string>; tools?: { selected: string[]; baseline: string[] } };
export type ConnectorDrafts = {
  scope: string;
  get: (key: string) => ConnectorDraft;
  update: (key: string, change: (draft: ConnectorDraft) => ConnectorDraft) => void;
  discard: (key: string) => void;
  dirty: (key: string) => boolean;
};
const emptyDraft: ConnectorDraft = { values: {} };
const DraftContext = createContext<ConnectorDrafts | null>(null);

/** 草稿仅留在当前用户和工作区的内存中；OAuth 在独立窗口完成，密钥不进入浏览器持久存储。 */
export function ConnectorDraftProvider({ scope, children }: { scope: string; children: ReactNode }) {
  const { t } = useI18n();
  const [drafts, setDrafts] = useState<Record<string, ConnectorDraft>>({});
  const pending = useIsMutating({ mutationKey: ["connector-write", scope] }) > 0;
  const update = useCallback((key: string, change: (draft: ConnectorDraft) => ConnectorDraft) => {
    setDrafts(current => ({ ...current, [key]: change(current[key] ?? emptyDraft) }));
  }, []);
  const discard = useCallback((key: string) => setDrafts(current => {
    const next = { ...current }; delete next[key]; return next;
  }), []);
  const value = useMemo(() => ({ scope, get: (key: string) => drafts[key] ?? emptyDraft, update, discard,
    dirty: (key: string) => connectorDraftDirty(drafts[key] ?? emptyDraft),
  }), [drafts, scope, update, discard]);
  const copy = useMemo(() => ({ title: t("connectors.drafts.leaveTitle"), description: t("connectors.drafts.leaveHelp"), leaveLabel: t("connectors.drafts.leave") }), [t]);
  useSettingsDraftNavigation(Object.values(drafts).some(connectorDraftDirty), pending, copy, retainsConnectorDraft);
  return <DraftContext.Provider value={value}>{children}</DraftContext.Provider>;
}

export function useConnectorDrafts(): ConnectorDrafts {
  const value = useContext(DraftContext);
  if (!value) throw new Error("ConnectorDraftProvider is required");
  return value;
}

export function connectorDraftKey(kind: string, id: string, version = "", environmentId = "") {
  return JSON.stringify([kind, id, version, environmentId]);
}

export function sameToolSet(left: string[], right: string[]) {
  return left.length === right.length && left.every(name => right.includes(name));
}

export function connectorDraftDirty(draft: ConnectorDraft) {
  return Object.values(draft.values).some(Boolean) || Boolean(draft.tools && !sameToolSet(draft.tools.selected, draft.tools.baseline));
}

/** 只清除刚提交的值；用户切换回来产生的新输入不能被较早的响应抹掉。 */
export function clearSubmittedValue(draft: ConnectorDraft, field: string, submitted: string): ConnectorDraft {
  return draft.values[field] === submitted ? { ...draft, values: { ...draft.values, [field]: "" } } : draft;
}

function retainsConnectorDraft(current: { pathname: string }, next: { pathname: string }) {
  return current.pathname === next.pathname;
}
