import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "./console-state-provider";
import { useId, useRef, useState, type FormEvent } from "react";
import { useIsMutating, useQueryClient as useRawQueryClient } from "@tanstack/react-query";
import type { ChatProject } from "../api/chat-projects";
import { activeEdition } from "../edition";
import { getRoleIMIdentityStatus } from "../lib/http-api";
import { chatQueryKey } from "../lib/execution-environment";
import { useCloudSandboxWakeActive } from "../lib/seamless-sandbox-send";
import { useOnboardingScope } from "../pages/use-onboarding-scope";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { GitRepositoriesEditor, GitRepositoriesSummary } from "./git-repositories-editor";
import { LocalDirectoryBindingsPicker } from "./local-directory-bindings-picker";
import { createSessionTarget, loadCreationGroups, type CreationCommand, type CreationDraft, type CreationScene, type CreationTarget } from "./session-creation-actions";
import { newCreationTarget, SessionCreationGroupFields, SessionCreationResourceFields } from "./session-creation-fields";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { conversationPreparationKey } from "./session-preparation";

type GitScene = Exclude<CreationScene, "group">;
export type SessionCreationInitial = { scene: CreationScene; projectId?: string };
type Props = { workspaceId: string; userId: string; projects: ChatProject[]; initial: SessionCreationInitial; onClose: () => void; onCreated: (target: CreationTarget) => void };
const emptyDraft = (): CreationDraft => ({ targetId: newCreationTarget, name: "", title: "", repositories: [], localDirectories: [] });

/** 创建草稿只存非密钥值；就地配置 Connector 使用独立内存凭据作用域。 */
export function SessionCreationDialog(props: Props) {
  const scope = JSON.stringify([props.userId, props.workspaceId, "cloud", "session-creation"]);
  return <CreationDialogContent key={scope} {...props} />;
}

function useCreationSubmission({ workspaceId, userId, onCreated }: Props) {
  const client = useQueryClient(); const bind = useOnboardingScope(`${userId}:${workspaceId}:creation`);
  const command = useProjectCommandIdentity(); const created = useRef(new Map<string, ChatProject>());
  const mutation = useMutation({ mutationFn: createSessionTarget, onSuccess: (target, input) => {
    try { input.guard(); } catch { return; }
    if (target.conversation) {
      const id = target.conversation.conversation.id;
      client.setQueryData(chatQueryKey(workspaceId, id, "cloud"), target.conversation);
      void client.invalidateQueries({ queryKey: conversationPreparationKey(userId, workspaceId, "cloud", id) });
    }
    void client.invalidateQueries({ queryKey: ["chat-projects", workspaceId] });
    if (target.conversation) void client.invalidateQueries({ queryKey: ["chat-conversations", workspaceId] });
    onCreated(target);
  } });
  return { mutation, submit: (scene: GitScene, draft: CreationDraft, project?: ChatProject) => mutation.mutate({ workspaceId, scene, draft, project, commandKey: command.key, created: created.current, guard: bind() } satisfies CreationCommand) };
}

function CreationDialogContent(props: Props) {
  const { workspaceId, userId, projects, initial, onClose, onCreated } = props;
  const { t, formatError } = useI18n(); const formId = useId();
  const rawQueryClient = useRawQueryClient();
  const waking = useCloudSandboxWakeActive(rawQueryClient);
  const scene = initial.scene;
  const [draft, setDraft] = useState<CreationDraft>(() => ({ ...emptyDraft(), targetId: scene === "project" ? newCreationTarget : initial.projectId ?? newCreationTarget }));
  const [validity, setValidity] = useState(true);
  const [groupId, setGroupId] = useState("");
  const binding = useQuery({ queryKey: ["role-im-identity-status", userId, workspaceId], queryFn: () => getRoleIMIdentityStatus(workspaceId), retry: false });
  const showGroup = activeEdition().capabilities.groupCollaboration && binding.isSuccess && binding.data.bound;
  const groups = useQuery({ queryKey: ["groupchat-directory", userId, workspaceId, "creation"], queryFn: ({ signal }) => loadCreationGroups(signal), enabled: showGroup, retry: false, gcTime: 0 });
  const scopedGroups = groups.data?.items.filter(group => group.membership.workspaceId === workspaceId) ?? [];
  const { mutation, submit } = useCreationSubmission(props);
  const credentialWrites = useIsMutating({ mutationKey: ["connector-write", `git-repositories:${userId}:${workspaceId}`] });
  const busy = mutation.isPending || credentialWrites > 0;
  const candidates = projects.filter(project => !project.archived && project.userId === userId && project.workspaceId === workspaceId && (scene === "project" ? project.kind !== "repository" : project.kind === "repository"));
  const selected = candidates.find(project => project.id === draft.targetId);
  const editable = scene !== "group" && (scene === "single" || draft.targetId === newCreationTarget);
  const valid = scene === "group" ? showGroup && (!groupId || scopedGroups.some(group => group.groupChatId === groupId)) : (scene === "single" || draft.targetId === newCreationTarget ? scene === "single" || Boolean(draft.name.trim()) : Boolean(selected)) && (!editable || validity);
  const patch = (change: Partial<CreationDraft>) => { if (scene === "group") return; setDraft(current => ({ ...current, ...change })); mutation.reset(); };
  const onSubmit = (event: FormEvent) => { event.preventDefault(); if (!valid || busy) return; if (scene === "group") { const group = scopedGroups.find(item => item.groupChatId === groupId); onCreated({ href: group ? `/w/${encodeURIComponent(workspaceId)}/chat?${new URLSearchParams({ groupChat: group.groupChatId, topic: group.topicId })}` : `/w/${encodeURIComponent(workspaceId)}/group-chats` }); } else submit(scene, draft, selected); };
  const action = scene === "project" ? "chat.chatProjectNavigation.createProject" : scene === "repositories" && draft.targetId === newCreationTarget ? "chat.creation.createWorkspace" : scene === "group" ? groupId ? "chat.creation.openGroup" : "chat.creation.openGroupDirectory" : "chat.creation.create";
  const title = t(scene === "project" ? "chat.creation.projectTitle" : scene === "repositories" && !initial.projectId ? "chat.navigation.createRepositoryGroupTitle" : scene === "group" ? "chat.creation.groupTarget" : "chat.creation.title");
  return <Dialog open title={title} className={scene === "project" ? "w-full max-w-2xl" : "w-full max-w-3xl"} busy={busy} closeDisabled={busy} onClose={onClose} footer={<><Button variant="outline" disabled={busy} onClick={onClose}>{t("common.cancel")}</Button><Button type="submit" form={formId} disabled={!valid || busy}>{t(busy ? "chat.creation.creating" : mutation.isError ? "common.retry" : action)}</Button></>}>
    <form id={formId} onSubmit={onSubmit} className="grid min-w-0 gap-6">
      <div>{scene === "project" || scene === "repositories" ? <SessionCreationResourceFields scene={scene} draft={draft} projects={candidates} onChange={patch} disabled={busy} /> : scene === "group" ? <SessionCreationGroupFields groups={scopedGroups} groupId={groupId} onChange={setGroupId} disabled={busy} loading={groups.isPending} failed={groups.isError} /> : <p className="text-xs text-muted-foreground">{t("chat.creation.singleHint")}</p>}</div>
      {!editable && scene !== "group" && selected && <GitRepositoriesSummary workspaceId={workspaceId} userId={userId} bindings={selected.repositories ?? []} />}
      {editable && <GitRepositoriesEditor key={scene} workspaceId={workspaceId} userId={userId} value={draft.repositories} onChange={repositories => patch({ repositories })} disabled={busy} onValidityChange={setValidity} />}
      {editable && <LocalDirectoryBindingsPicker value={draft.localDirectories ?? []} onChange={localDirectories => patch({ localDirectories })} disabled={busy} />}
      {scene !== "project" && scene !== "group" && <label className="grid gap-2 text-xs font-medium">{t("chat.creation.sessionName")}<Input value={draft.title} maxLength={160} disabled={busy} placeholder={t("chat.creation.sessionNamePlaceholder")} onChange={event => patch({ title: event.target.value })} /></label>}
      {mutation.isPending && waking && <p role="status" className="text-xs text-muted-foreground">{t("skybot.localConnector.envWakingHint")}</p>}
      {mutation.isError && <p role="alert" className="text-xs text-destructive">{formatError(mutation.error, "chat.creation.failed")}</p>}
    </form>
  </Dialog>;
}
