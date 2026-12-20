import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { Fragment, useRef, useState, type ReactNode } from "react";
import { setProjectRepositoryAssociation, type ChatProject } from "../api/chat-projects";
import type { listProjectRepositories } from "../api/chat-project-repositories";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";

type Repository = Awaited<ReturnType<typeof listProjectRepositories>>["repositories"][number];
type AssociationTarget = { workspaceId: string; projectId: string; repositoryPath: string; associated: boolean; expectedRevision: number; name: string; projectName: string };
type Props = {
  workspaceId: string; projectId: string; environmentKey: string; repositories: Repository[]; detachedRepositories: string[];
  project?: ChatProject; onUpdated?: (project: ChatProject) => void; disabled: boolean; onBusyChange: (busy: boolean) => void;
  renderStatus: (repository: Repository) => ReactNode;
  renderRow?: (repository: Repository, associationAction: ReactNode) => ReactNode;
  additionalRows?: { path: string; content: ReactNode }[];
};

export function ProjectRepositoryList({ workspaceId, projectId, environmentKey, repositories, detachedRepositories, project, onUpdated, disabled, onBusyChange, renderStatus, renderRow, additionalRows = [] }: Props) {
  const { t } = useI18n();
  const client = useQueryClient();
  const command = useProjectCommandIdentity();
  const heading = useRef<HTMLHeadingElement>(null);
  const inFlight = useRef(false);
  const [target, setTarget] = useState<AssociationTarget>();
  const detached = new Set(detachedRepositories);
  const groups = [{ associated: true, items: repositories.filter(repository => !detached.has(repository.path)) }, { associated: false, items: repositories.filter(repository => detached.has(repository.path)) }];
  const mutation = useMutation({
    mutationFn: (value: AssociationTarget) => {
      const payload = { workspaceId: value.workspaceId, projectId: value.projectId, repositoryPath: value.repositoryPath, associated: value.associated, expectedRevision: value.expectedRevision };
      onBusyChange(true);
      return setProjectRepositoryAssociation({ ...payload, idempotencyKey: command.key("association", payload) });
    },
    onSuccess: async (next, value) => {
      command.reset("association");
      await client.cancelQueries({ queryKey: ["project-repositories", value.workspaceId, environmentKey, value.projectId] });
      client.setQueryData(["project-repositories", value.workspaceId, environmentKey, value.projectId], (current: Awaited<ReturnType<typeof listProjectRepositories>> | undefined) => current ? { ...current, detachedRepositories: next.detachedRepositories ?? [] } : current);
      onUpdated?.(next);
      void client.invalidateQueries({ queryKey: ["project-repositories", value.workspaceId, environmentKey, value.projectId] });
      void client.invalidateQueries({ queryKey: ["chat-projects", value.workspaceId, environmentKey] });
      setTarget(undefined);
    },
    onSettled: () => { inFlight.current = false; onBusyChange(false); },
  });
  const submit = () => {
    if (!target || inFlight.current) return;
    inFlight.current = true;
    mutation.mutate(target);
  };
  const openConfirmation = (repository: Repository, associated: boolean) => {
    if (!project || !onUpdated || disabled) return;
    mutation.reset();
    setTarget({ workspaceId, projectId, repositoryPath: repository.path, associated, expectedRevision: project.revision, name: repository.name, projectName: project.name });
  };
  if (!repositories.length && !additionalRows.length) return null;
  return <>
    {groups.map(group => {
      const rows: { path: string; repository?: Repository; content?: ReactNode }[] = [...group.items.map(repository => ({ path: repository.path, repository })), ...additionalRows.filter(row => detached.has(row.path) !== group.associated)];
      return <section key={String(group.associated)} className="min-w-0" hidden={!group.associated && !rows.length} aria-label={t(group.associated ? "chat.repositoryAssociation.attached" : "chat.repositoryAssociation.detached")}>
      <h3 ref={group.associated ? heading : undefined} tabIndex={-1} className={group.associated && !detached.size ? "sr-only" : "text-xs font-semibold outline-none focus-visible:ring-2 focus-visible:ring-ring"}>{t(group.associated ? "chat.repositoryAssociation.attached" : "chat.repositoryAssociation.detached")}</h3>
      {!group.associated && <p className="mt-1 text-xs text-muted-foreground">{t("chat.repositoryAssociation.detachedHelp")}</p>}
      {!rows.length && <p className="mt-2 text-xs text-muted-foreground">{t("chat.repositoryAssociation.empty")}</p>}
      <ul className="divide-y divide-border" aria-label={t(group.associated ? "chat.repositoryAssociation.attached" : "chat.repositoryAssociation.detached")}>{rows.map(row => {
        const repository = row.repository;
        if (!repository) return <Fragment key={row.path}>{row.content}</Fragment>;
        const action = project && onUpdated && !project.archived ? <Button type="button" variant="ghost" size="sm" disabled={disabled || mutation.isPending} aria-label={t(group.associated ? "chat.repositoryAssociation.detachNamed" : "chat.repositoryAssociation.attachNamed", { name: repository.name })} onClick={() => openConfirmation(repository, !group.associated)}>{t(group.associated ? "chat.repositoryAssociation.detach" : "chat.repositoryAssociation.attach")}</Button> : null;
        if (renderRow) return <Fragment key={repository.path}>{renderRow(repository, action)}</Fragment>;
        return <li key={repository.path} className="flex min-w-0 items-center justify-between gap-3 py-2">
        <div className="min-w-0 flex-1"><p className="break-all text-sm font-medium">{repository.name}</p><p className="break-all font-mono text-xs text-muted-foreground">repositories/{repository.path}</p></div>
        <div className="min-w-0 max-w-1/2 text-right text-xs text-muted-foreground">{renderStatus(repository)}{action}</div>
      </li>; })}</ul>
    </section>; })}
    {target && <Dialog layer="nested" open title={t(target.associated ? "chat.repositoryAssociation.attachNamed" : "chat.repositoryAssociation.detachNamed", { name: target.name })} onClose={() => setTarget(undefined)} busy={mutation.isPending} closeDisabled={mutation.isPending} fallbackFocusRef={heading} footer={<>
      <Button type="button" variant="outline" disabled={mutation.isPending} onClick={() => setTarget(undefined)}>{t("chat.chatProjectNavigation.cancel")}</Button>
      <Button type="button" variant={target.associated ? "default" : "destructive"} disabled={mutation.isPending} onClick={submit}>{t(target.associated ? "chat.repositoryAssociation.attach" : "chat.repositoryAssociation.detach")}</Button>
    </>}><div className="space-y-3 text-xs leading-6"><p className="break-all font-medium">{target.projectName} / {target.repositoryPath}</p><p className="text-muted-foreground">{t(target.associated ? "chat.repositoryAssociation.attachHelp" : "chat.repositoryAssociation.detachHelp")}</p>{mutation.error && <p role="alert" className="text-destructive">{formatTranslatedError(t, mutation.error)}</p>}</div></Dialog>}
  </>;
}
