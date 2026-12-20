import { lazy, Suspense, useId, useState, type RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { updateChatProject, type ChatProject } from "../api/chat-projects";
import { ApiClientError } from "../api/errors";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useCloudSandboxWakeActive } from "../lib/seamless-sandbox-send";
import { useSettingsMutation } from "../lib/settings-mutation";
import type { ChatLocalDirectoryBinding } from "../lib/types";
import { AssistantTextarea } from "./assistant-textarea";
import { LocalDirectoryBindingsPicker, normalizeLocalDirectoryPathKey } from "./local-directory-bindings-picker";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { ProjectRepositories } from "./project-repositories";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SaveButton } from "./ui/save-button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { Textarea } from "./ui/textarea";

const KnowledgeMarkdownEditor = lazy(() =>
  import("./knowledge-markdown-editor").then((module) => ({ default: module.KnowledgeMarkdownEditor })),
);

export function ProjectSettingsDialog({
  workspaceId,
  environmentKey,
  project,
  initialTab = "general",
  fallbackFocusRef,
  onClose,
  onUpdated,
  onOpenProjectMemory,
  onReloadProject,
}: {
  workspaceId: string;
  environmentKey: string;
  project: ChatProject;
  initialTab?: "general" | "agents" | "repositories";
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
  onUpdated: (project: ChatProject) => void;
  onOpenProjectMemory?: () => void;
  onReloadProject?: () => Promise<ChatProject | undefined>;
}) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const waking = useCloudSandboxWakeActive(queryClient);
  const instructionsId = useId();
  const nameId = useId();
  const [name, setName] = useState(project.name);
  const [instructions, setInstructions] = useState(project.instructions ?? "");
  const [localDirectories, setLocalDirectories] = useState<ChatLocalDirectoryBinding[]>(() => project.localDirectories ?? []);
  const [tab, setTab] = useState<"general" | "agents" | "repositories">(initialTab);
  const [repositoryBusy, setRepositoryBusy] = useState(false);
  const [repositoryActionContainer, setRepositoryActionContainer] = useState<HTMLDivElement | null>(null);
  const command = useProjectCommandIdentity();
  const repository = project.kind === "repository";
  const serializeLocalDirs = (items: ChatLocalDirectoryBinding[] = []) => JSON.stringify(items.map(item => normalizeLocalDirectoryPathKey(item.path)));
  const localDirectoriesDirty = serializeLocalDirs(localDirectories) !== serializeLocalDirs(project.localDirectories);
  const payload = { workspaceId, projectId: project.id, name: name.trim(), instructions: instructions.trim(), archived: project.archived, expectedRevision: project.revision, ...(localDirectoriesDirty ? { localDirectories } : {}) };
  const update = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => updateChatProject({ ...payload, idempotencyKey: command.key("project", payload) }), onSuccess: next => { command.reset("project"); setLocalDirectories(next.localDirectories ?? []); onUpdated(next); } });
  const busy = update.isPending || repositoryBusy;
  const dirty = name.trim() !== project.name || instructions.trim() !== (project.instructions ?? "") || localDirectoriesDirty;
  const isConflict = update.error instanceof ApiClientError && update.error.status === 409;

  async function handleReloadProject() {
    if (!onReloadProject) return;
    const latest = await onReloadProject();
    if (latest) {
      setLocalDirectories(latest.localDirectories ?? []);
      onUpdated(latest);
      update.reset();
    }
  }

  return <Dialog layer="nested" open title={t("chat.chatProjectNavigation.settings_6a0a5d", { value1: project.name })} className="w-full max-w-4xl" bodyClassName="pt-1" fallbackFocusRef={fallbackFocusRef} onClose={onClose} busy={busy} closeDisabled={busy} footer={<>
    <Button variant="outline" disabled={busy} onClick={onClose}>{t("chat.chatProjectNavigation.close")}</Button>
    <div ref={setRepositoryActionContainer} hidden={tab !== "repositories"} className={tab === "repositories" ? "flex items-center gap-2" : "hidden"} data-slot="project-repository-actions" />
    {(tab === "general" || tab === "agents") && <SaveButton pending={update.isPending} disabled={!dirty || !name.trim() || isConflict || busy} onClick={() => update.mutate()}>{t("chat.chatProjectNavigation.saveSettings")}</SaveButton>}
  </>}><div className="grid min-w-0 gap-4">
    <Tabs value={tab} activationMode="manual" onValueChange={value => setTab(value as typeof tab)} className="min-w-0">
      <TabsList variant="underline" aria-label={t(repository ? "chat.navigation.repositorySettings" : "chat.chatProjectNavigation.projectSettings")} className="w-full justify-start">
        <TabsTrigger variant="underline" value="general" disabled={busy}>{t("chat.chatProjectNavigation.basicSettings")}</TabsTrigger>
        <TabsTrigger variant="underline" value="agents" disabled={busy}>{t("chat.projectAgents.tabLabel")}</TabsTrigger>
        <TabsTrigger variant="underline" value="repositories" disabled={busy}>{t("chat.chatProjectNavigation.gitRepository")}</TabsTrigger>
      </TabsList>
      <TabsContent value="general" forceMount className="mt-4 grid gap-5 data-[state=inactive]:hidden">
        <div className="grid gap-1.5 text-sm font-medium"><label htmlFor={nameId}>{t("chat.chatProjectNavigation.name")}</label><Input id={nameId} value={name} required disabled={busy} onChange={event => setName(event.target.value)} /></div>
        <div className="grid gap-2"><div className="grid gap-1.5 text-sm font-medium"><label htmlFor={instructionsId}>{t("chat.chatProjectNavigation.projectInstructions")}</label><AssistantTextarea id={instructionsId} value={instructions} disabled={busy} onValueChange={setInstructions} assistanceLabel={t("chat.chatProjectNavigation.projectInstructions")} purpose="instructions" /></div><p className="text-xs leading-6 text-muted-foreground">{t("chat.chatProjectNavigation.onlyForCurrentProjectTheVersionIs")}</p></div>
        <LocalDirectoryBindingsPicker value={localDirectories} onChange={setLocalDirectories} disabled={busy || project.archived} />
      </TabsContent>
      <TabsContent value="agents" forceMount className="mt-4 grid gap-3 data-[state=inactive]:hidden">
        <div role="note" className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
          <span className="min-w-0 flex-1">{t("chat.projectAgents.scopeBanner", { name: project.name })}</span>
          {onOpenProjectMemory && (
            <Button type="button" variant="link" size="inline" onClick={onOpenProjectMemory}>
              {t("chat.projectAgents.manageMemoryLink")}
            </Button>
          )}
        </div>
        {tab === "agents" && (
          <div className="flex h-80 min-h-80 flex-col overflow-hidden rounded-lg border border-border">
            <Suspense
              fallback={
                <Textarea
                  aria-label={t("chat.projectAgents.editorAriaLabel")}
                  value={instructions}
                  disabled={busy}
                  onChange={event => setInstructions(event.target.value)}
                  className="h-full min-h-80 resize-none border-0"
                />
              }
            >
              <KnowledgeMarkdownEditor
                value={instructions}
                onChange={setInstructions}
                onSave={() => {
                  if (dirty && name.trim() && !isConflict && !busy) update.mutate();
                }}
                disabled={busy}
                allowSplit={false}
                ariaLabel={t("chat.projectAgents.editorAriaLabel")}
                hint={t("chat.projectAgents.editorHint", { name: project.name })}
              />
            </Suspense>
          </div>
        )}
      </TabsContent>
      <TabsContent value="repositories" forceMount className="mt-4 data-[state=inactive]:hidden">
        <ProjectRepositories workspaceId={workspaceId} projectId={project.id} project={project} onProjectUpdated={onUpdated} environmentKey={environmentKey} resourceKind={project.kind} archived={project.archived} onBusyChange={setRepositoryBusy} actionContainer={repositoryActionContainer} />
      </TabsContent>
    </Tabs>
    {update.isPending && waking && (tab === "general" || tab === "agents") && (
      <p role="status" className="text-xs text-muted-foreground">{t("skybot.localConnector.envWakingHint")}</p>
    )}
    {update.error && (tab === "general" || tab === "agents") && (
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p role="alert" className="text-sm text-destructive">{formatTranslatedError(t, update.error)}</p>
        {isConflict && onReloadProject && (
          <Button type="button" size="sm" variant="outline" onClick={() => void handleReloadProject()}>
            {t("chat.projectAgents.conflictReload")}
          </Button>
        )}
      </div>
    )}
  </div></Dialog>;
}
