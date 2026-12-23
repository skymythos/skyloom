import type { TaskSnapshot } from "../lib/types";
import type { MessageKey } from "../lib/i18n";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

const taskLabels: Record<TaskSnapshot["status"], MessageKey> = {
  creating: "chat.workspaceChatPage.creating_0db71c",
  running: "chat.workspaceChatPage.running",
  paused: "task.taskDetailPage.paused",
  completed: "environment.agentEnvironmentOnboarding.completed",
  failed: "task.taskListPage.failed",
  canceled: "task.taskListPage.canceled",
};

export function TaskRuntimeList({ tasks, onOpenTask }: { tasks: TaskSnapshot[]; onOpenTask: (taskId: string) => void }) {
  const { t } = useI18n();
  if (!tasks.length) return <p className="py-1 text-xs text-muted-foreground">{t("chat.workspaceChatPage.noTasksYet")}</p>;
  return <ul data-slot="task-runtime-list" className="min-w-0">
    {tasks.map(task => <li key={task.taskId}><Button type="button" variant="ghost" aria-label={`${task.title} ${t(taskLabels[task.status])}`} className="min-h-8 w-full min-w-0 justify-between gap-3 px-0 py-1 text-left text-xs font-normal" onClick={() => onOpenTask(task.taskId)}>
      <span className="min-w-0 truncate" title={task.title}>{task.title}</span>
      <span className="shrink-0 text-muted-foreground">{t(taskLabels[task.status])}</span>
    </Button></li>)}
  </ul>;
}
