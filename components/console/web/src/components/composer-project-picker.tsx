import { Folder, MessageCircle } from "lucide-react";
import { lazy, Suspense, useState } from "react";
import type { ChatProject } from "../api/chat-projects";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { ComboboxControl } from "./ui/combobox";

const SessionCreationDialog = lazy(() => import("./session-creation-dialog").then((module) => ({ default: module.SessionCreationDialog })));

export function ComposerProjectPicker({ workspaceId, userId, projects, projectId, loading, failed, disabled, onRetry, onSelect }: {
  workspaceId: string; userId: string; projects: ChatProject[]; projectId?: string;
  loading: boolean; failed: boolean; disabled?: boolean; onRetry: () => void;
  onSelect: (project?: ChatProject) => void;
}) {
  const { t } = useI18n();
  const [creating, setCreating] = useState(false);
  const available = projects.filter(project => !project.archived && project.workspaceId === workspaceId && project.userId === userId);
  return <div className="flex min-w-0 max-w-64 items-center gap-1" data-slot="composer-project-picker">
    <ComboboxControl ariaLabel={t("chat.projectPicker.select")} value={projectId || "quick-chat"} variant="ghost" side="top"
      placeholder={t(loading ? "chat.workspaceChatPage.loadingProjects" : "chat.projectPicker.select")}
      searchPlaceholder={t("chat.projectPicker.search")} emptyText={t("chat.projectPicker.empty")}
      disabled={disabled || loading || failed || !userId}
      options={[
        ...available.map(project => ({ value: project.id, label: project.name, icon: <Folder className="size-3.5" /> })),
        { value: "quick-chat", label: t("chat.projectPicker.quick"), icon: <MessageCircle className="size-3.5" /> },
      ]}
      action={{ label: t("chat.chatProjectNavigation.createProject"), onSelect: () => setCreating(true) }}
      triggerClassName="h-7 min-h-7 bg-muted/60 px-2.5 text-xs"
      onChange={id => { if (id === "quick-chat") onSelect(); else { const project = available.find(item => item.id === id); if (project) onSelect(project); } }} />
    {failed && <Button type="button" variant="ghost" size="xs" onClick={onRetry}>{t("common.retry")}</Button>}
    {creating && <Suspense fallback={null}><SessionCreationDialog workspaceId={workspaceId} userId={userId} projects={available} initial={{ scene: "project" }} onClose={() => setCreating(false)} onCreated={target => { if (target.project) { setCreating(false); onSelect(target.project); } }} /></Suspense>}
  </div>;
}
