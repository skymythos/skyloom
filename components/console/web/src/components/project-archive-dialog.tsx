import { useEffect, useRef, type RefObject } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { updateChatProject, type ChatProject } from "../api/chat-projects";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useCloudSandboxWakeActive } from "../lib/seamless-sandbox-send";
import { AlertDialog } from "./ui/alert-dialog";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";

export function ProjectArchiveDialog({ workspaceId, project, fallbackFocusRef, onCancel, onArchived }: { workspaceId: string; project: ChatProject; fallbackFocusRef: RefObject<HTMLElement | null>; onCancel: () => void; onArchived: (project: ChatProject) => void | Promise<void> }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const waking = useCloudSandboxWakeActive(queryClient);
  const command = useProjectCommandIdentity();
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const payload = { workspaceId, projectId: project.id, name: project.name, instructions: project.instructions ?? "", archived: true, expectedRevision: project.revision };
  const archive = useMutation({ mutationFn: () => updateChatProject({ ...payload, idempotencyKey: command.key("project", payload) }, { kind: "cloud" }), onSuccess: async next => { command.reset("project"); if (mounted.current) await onArchived(next); } });
  const busy = archive.isPending;
  return <AlertDialog open title={t("chat.projectArchive.title", { name: project.name })} description={t("chat.projectArchive.description")} cancelLabel={t("chat.projectArchive.cancel")} actionLabel={busy ? t("chat.projectArchive.working") : t("chat.projectArchive.confirm")} actionVariant="default" busy={busy} fallbackFocusRef={fallbackFocusRef} onCancel={onCancel} onAction={() => archive.mutate()}>
    {busy && waking && <p role="status" className="text-xs text-muted-foreground">{t("skybot.localConnector.envWakingHint")}</p>}
    {archive.error && <p role="alert" className="text-sm text-destructive">{formatTranslatedError(t, archive.error)}</p>}
  </AlertDialog>;
}
