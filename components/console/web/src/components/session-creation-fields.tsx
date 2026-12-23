import type { ChatProject } from "../api/chat-projects";
import type { GroupChat } from "../store/groupchat-store";
import { useI18n } from "./use-i18n";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import type { CreationDraft } from "./session-creation-actions";

export const newCreationTarget = "__new__";

export function SessionCreationResourceFields({ scene, draft, projects, onChange, disabled }: { scene: "project" | "repositories"; draft: CreationDraft; projects: ChatProject[]; onChange: (patch: Partial<CreationDraft>) => void; disabled: boolean }) {
  const { t } = useI18n();
  const project = scene === "project";
  return <div className="grid gap-3">{!project && <label className="grid gap-2 text-xs font-medium">{t(project ? "chat.creation.projectTarget" : "chat.creation.workspaceTarget")}<SelectControl ariaLabel={t(project ? "chat.creation.projectTarget" : "chat.creation.workspaceTarget")} value={draft.targetId} placeholder={t("chat.creation.selectTarget")} disabled={disabled} options={[{ value: newCreationTarget, label: t(project ? "chat.creation.newProject" : "chat.creation.newWorkspace") }, ...projects.map(item => ({ value: item.id, label: item.name }))]} onChange={targetId => onChange({ targetId })} /></label>}
    {project || draft.targetId === newCreationTarget ? <><label className="grid gap-2 text-xs font-medium">{t(project ? "chat.creation.projectName" : "chat.creation.workspaceName")}<Input value={draft.name} maxLength={160} required disabled={disabled} onChange={event => onChange({ name: event.target.value })} /></label>{!project && <p className="text-xs leading-5 text-muted-foreground">{t("chat.creation.workspaceCreatedHint")}</p>}</> : <p className="text-xs leading-5 text-muted-foreground">{t(project ? "chat.creation.existingProjectHint" : "chat.creation.existingWorkspaceHint")}</p>}
  </div>;
}

export function SessionCreationGroupFields({ groups, groupId, onChange, disabled, loading, failed }: { groups: GroupChat[]; groupId: string; onChange: (id: string) => void; disabled: boolean; loading: boolean; failed: boolean }) {
  const { t } = useI18n();
  if (loading || failed || !groups.length) return <p role={failed ? "alert" : "status"} className="text-xs leading-5 text-muted-foreground">{t(loading ? "chat.creation.groupsLoading" : failed ? "chat.creation.groupsFailed" : "chat.creation.groupsEmpty")}</p>;
  return <label className="grid gap-2 text-xs font-medium">{t("chat.creation.groupTarget")}<SelectControl ariaLabel={t("chat.creation.groupTarget")} value={groupId} placeholder={t("chat.creation.selectGroup")} disabled={disabled} options={groups.map(group => ({ value: group.groupChatId, label: group.name }))} onChange={onChange} /></label>;
}
