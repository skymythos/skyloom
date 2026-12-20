import { useEffect, useState } from "react";
import type { ChatLocalDirectoryBinding } from "../lib/types";
import type { GitRepositoryDraft } from "./git-repositories-editor";
import { useWorkspaceChatNonTextDraftStore } from "./workspace-chat-draft-provider";

/** 临时仓库与本机目录选择与文字草稿同生命周期，按身份、工作区、环境和新会话隔离。 */
export function useQuickChatDraft(userId: string, workspaceId: string, environmentKey: string, requestedDraft: string | null) {
  const store = useWorkspaceChatNonTextDraftStore();
  const [localDrafts, setLocalDrafts] = useState<Record<string, string>>({});
  const [localRepositories, setLocalRepositories] = useState<Record<string, GitRepositoryDraft[]>>({});
  const [localDirectoryMap, setLocalDirectoryMap] = useState<Record<string, ChatLocalDirectoryBinding[]>>({});
  const drafts = store?.quickChatDrafts ?? localDrafts;
  const setDrafts = store?.setQuickChatDrafts ?? setLocalDrafts;
  const repositories = store?.repositoryDrafts ?? localRepositories;
  const setRepositories = store?.setRepositoryDrafts ?? setLocalRepositories;
  const localDirectories = store?.localDirectoryDrafts ?? localDirectoryMap;
  const setLocalDirectories = store?.setLocalDirectoryDrafts ?? setLocalDirectoryMap;
  const scope = JSON.stringify([userId, workspaceId, environmentKey]);
  const draftId = requestedDraft ?? drafts[scope] ?? "";
  useEffect(() => {
    if (requestedDraft !== null) setDrafts(current => current[scope] === requestedDraft ? current : { ...current, [scope]: requestedDraft });
  }, [requestedDraft, scope, setDrafts]);
  const key = JSON.stringify([scope, draftId]);
  return {
    draftId,
    repositories: repositories[key] ?? [],
    setRepositories: (value: GitRepositoryDraft[]) => setRepositories(current => ({ ...current, [key]: value })),
    localDirectories: localDirectories[key] ?? [],
    setLocalDirectories: (value: ChatLocalDirectoryBinding[]) => setLocalDirectories(current => ({ ...current, [key]: value })),
  };
}
