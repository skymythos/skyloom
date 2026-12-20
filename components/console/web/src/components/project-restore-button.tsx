import { useEffect, useRef } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { updateChatProject, type ChatProject } from "../api/chat-projects";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useCloudSandboxWakeActive } from "../lib/seamless-sandbox-send";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { Button } from "./ui/button";

type ProjectWithPurgeState = ChatProject & { purgeState?: "purging" | "failed"; purgeError?: string };

export function ProjectRestoreButton({ workspaceId, userId, environmentKey, project, actionLabel, onRestored }: { workspaceId: string; userId: string; environmentKey: string; project: ProjectWithPurgeState; actionLabel?: string; onRestored: (project: ChatProject) => void | Promise<void> }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const waking = useCloudSandboxWakeActive(queryClient);
  const command = useProjectCommandIdentity();
  const mounted = useRef(true);
  const requestScope = JSON.stringify([workspaceId, userId, environmentKey, project.id]);
  const activeScope = useRef(requestScope);
  activeScope.current = requestScope;
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const payload = { workspaceId, projectId: project.id, name: project.name, instructions: project.instructions ?? "", archived: false, expectedRevision: project.revision };
  const restore = useMutation({ mutationFn: () => updateChatProject({ ...payload, idempotencyKey: command.key("project", payload) }, { kind: "cloud" }), onSuccess: async next => { command.reset("project"); if (mounted.current && activeScope.current === requestScope) await onRestored(next); } });
  const purgeMessage = project.purgeState === "purging" ? t("chat.projectArchive.purgeInProgress") : project.purgeState === "failed" ? t("chat.projectArchive.purgeFailed") : undefined;
  return <div className="grid min-w-0 justify-items-start gap-1">
    <Button type="button" variant="outline" size="sm" className="text-console-action" disabled={restore.isPending || Boolean(purgeMessage)} aria-label={actionLabel ? t("chat.projectArchive.undoNamed", { name: project.name }) : t("chat.projectArchive.restoreNamed", { name: project.name })} onClick={() => { if (!purgeMessage) restore.mutate(); }}>
      {restore.isPending ? t("chat.projectArchive.restoring") : actionLabel ?? t("chat.projectArchive.restore")}
    </Button>
    {restore.isPending && waking && <p role="status" className="text-2xs text-muted-foreground">{t("skybot.localConnector.wakingNow")}</p>}
    {purgeMessage && <p role={project.purgeState === "failed" ? "alert" : "status"} className={project.purgeState === "failed" ? "text-2xs text-destructive" : "text-2xs text-muted-foreground"}>{purgeMessage}</p>}
    {restore.error && <p role="alert" className="text-2xs text-destructive">{formatTranslatedError(t, restore.error)}</p>}
  </div>;
}
