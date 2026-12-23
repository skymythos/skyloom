import { useEffect, useId, useMemo, useState } from "react";
import { Streamdown, defaultRehypePlugins, type Components } from "streamdown";
import { splitKnowledgeMarkdown } from "../../components/knowledge-rich-markdown";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../components/ui/disclosure";
import { SelectControl } from "../../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { Textarea } from "../../components/ui/textarea";
import { useI18n } from "../../components/use-i18n";
import type { MessageKey } from "../../lib/i18n";
import { openLocalSkillArchive, type LocalSkillPreviewContent } from "../../lib/skybot-import-skill-preview";
import type { SkillFileDiffStatus } from "../../lib/skybot-import-diff";
import type { LocalImportItem } from "../../lib/skybot-import-package";
import type { SkillDraftFileView } from "../../lib/types";
import { projectTargetKey, type SkyBotImportController } from "./skybot-import-controller";
import { QueryError } from "./query-error";

// A migration package is a document source. Its HTML, URLs and scripts never
// become active content; the source view retains their original text.
const previewPlugins = Object.entries(defaultRehypePlugins).filter(([name]) => name !== "raw").map(([, plugin]) => plugin);
const previewComponents: Components = {
  a: ({ children }) => <span>{children}</span>,
  img: ({ alt }) => <span className="text-muted-foreground">{alt}</span>,
  h1: ({ children }) => <h3>{children}</h3>,
  h2: ({ children }) => <h4>{children}</h4>,
  h3: ({ children }) => <h5>{children}</h5>,
  h4: ({ children }) => <h6>{children}</h6>,
};

const skillDiffBadge: Record<SkillFileDiffStatus, { label: MessageKey; tone: "info" | "warning" | "muted" }> = {
  added: { label: "skybot.import.fileAdded", tone: "info" },
  modified: { label: "skybot.import.fileModified", tone: "warning" },
  removed: { label: "skybot.import.fileRemoved", tone: "muted" },
  unchanged: { label: "skybot.import.fileUnchanged", tone: "muted" },
};

function ImportTextPreview({ text, path, mode, onMode }: { text: string; path: string; mode?: string; onMode: (mode: string) => void }) {
  const { t } = useI18n();
  const markdown = /\.(md|markdown)$/i.test(path);
  const value = markdown && mode !== "source" ? "preview" : "source";
  return <div className="min-w-0 space-y-3">
    {markdown && <Tabs value={value} onValueChange={onMode}>
      <TabsList aria-label={t("skybot.import.contentDisplay")}>
        <TabsTrigger value="preview">{t("skybot.import.documentPreview")}</TabsTrigger>
        <TabsTrigger value="source">{t("skybot.import.sourceCode")}</TabsTrigger>
      </TabsList>
      <TabsContent value="preview"><ImportMarkdown text={text} /></TabsContent>
      <TabsContent value="source"><ImportSource text={text} /></TabsContent>
    </Tabs>}
    {!markdown && <ImportSource text={text} />}
  </div>;
}

function ImportMarkdown({ text }: { text: string }) {
  const { t } = useI18n();
  const document = useMemo(() => splitKnowledgeMarkdown(text), [text]);
  const description = document.frontmatter?.value.description;
  return <article aria-label={t("skybot.import.documentBody")} className="min-w-0 break-words text-sm leading-6 [&_h3]:my-3 [&_h3]:text-base [&_h3]:font-semibold [&_h4]:my-3 [&_h4]:font-semibold [&_h5]:my-2 [&_h5]:font-medium [&_p]:my-3 [&_ul]:my-3 [&_ul]:list-disc [&_ul]:pl-5 [&_ol]:my-3 [&_ol]:list-decimal [&_ol]:pl-5 [&_pre]:max-w-full [&_pre]:overflow-auto [&_table]:block [&_table]:max-w-full [&_table]:overflow-auto">
    {typeof description === "string" && <p className="text-xs text-muted-foreground">{description}</p>}
    <Streamdown mode="static" skipHtml controls={false} plugins={{}} components={previewComponents} rehypePlugins={previewPlugins} urlTransform={() => undefined}>{document.body}</Streamdown>
    {document.frontmatter && <DisclosureRoot className="mt-4 border-t border-border pt-3">
      <DisclosureTrigger asChild><Button variant="link" size="inline">{t("skybot.import.fileMetadata")}</Button></DisclosureTrigger>
      <DisclosureContent className="pt-3"><ImportSource text={document.frontmatter.raw} /></DisclosureContent>
    </DisclosureRoot>}
  </article>;
}

function ImportSource({ text }: { text: string }) {
  const { t } = useI18n();
  return <pre aria-label={t("skybot.import.sourceCode")} tabIndex={0} className="max-w-full overflow-auto rounded-lg bg-muted/40 p-3 font-mono text-xs leading-5"><code>{text}</code></pre>;
}

function previewMode(controller: SkyBotImportController, id: string) {
  return {
    mode: controller.previewModes?.[id],
    onMode: (mode: string) => controller.store.update({ previewModes: { ...controller.store.state.previewModes, [id]: mode } }),
  };
}

export function ImportInstructionsPreview({ item, controller }: { item: Extract<LocalImportItem, { kind: "instructions" }>; controller: SkyBotImportController }) {
  const { t } = useI18n();
  const selectedInstructions = controller.pending.some(entry => entry.kind === "instructions" && entry.scope !== "project");
  const limitId = useId();
  const view = `${item.id}:instructions`;
  const editMode = controller.previewModes?.["merged-instructions-edit"] === "preview" ? "preview" : "edit";
  return <Tabs value={controller.previewModes?.[view] ?? "incoming"} onValueChange={mode => controller.store.update({ previewModes: { ...controller.store.state.previewModes, [view]: mode } })} className="flex min-w-0 flex-1 flex-col">
    <TabsList variant="underline" aria-label={t("skybot.import.instructionView")} className="w-full shrink-0 justify-start">
      <TabsTrigger variant="underline" value="incoming">{t("skybot.import.incomingContents")}</TabsTrigger>
      <TabsTrigger variant="underline" value="merged">{t("skybot.import.resultingInstructions")}</TabsTrigger>
    </TabsList>
    <TabsContent value="incoming" className="min-w-0 pt-4"><ImportTextPreview text={item.text} path={item.name} {...previewMode(controller, item.id)} /></TabsContent>
    <TabsContent value="merged" className="min-w-0 flex-1 pt-4 data-[state=active]:flex data-[state=active]:flex-col data-[state=active]:gap-3">
      {controller.instructions.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
      {controller.instructions.isError && <QueryError error={controller.instructions.error} retry={() => void controller.instructions.refetch()} />}
      {controller.instructions.data && (selectedInstructions ? <Tabs
        value={editMode}
        onValueChange={mode => controller.store.update({ previewModes: { ...controller.store.state.previewModes, "merged-instructions-edit": mode } })}
        className="flex min-w-0 flex-1 flex-col gap-3"
      >
        <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 text-xs">
          <TabsList aria-label={t("skybot.import.contentDisplay")}>
            <TabsTrigger value="edit">{t("skybot.import.sourceCode")}</TabsTrigger>
            <TabsTrigger value="preview">{t("skybot.import.documentPreview")}</TabsTrigger>
          </TabsList>
          <span id={limitId} className={controller.tooLong ? "text-destructive" : "text-muted-foreground"}>
            {t("skybot.import.characterCount", { count: Array.from(controller.text).length })}
          </span>
        </div>
        {controller.tooLong && <p id={`${limitId}-error`} role="alert" className="shrink-0 text-xs text-destructive">{t("skybot.import.instructionsLimit")}</p>}
        <TabsContent value="edit" className="min-h-0 min-w-0 flex-1 data-[state=active]:flex data-[state=active]:flex-col">
          <Textarea
            rows={8}
            className="min-h-56 flex-1 resize-none font-mono text-xs leading-5"
            value={controller.text}
            disabled={controller.blocked}
            aria-label={t("skybot.import.resultingInstructions")}
            aria-describedby={controller.tooLong ? `${limitId} ${limitId}-error` : limitId}
            aria-invalid={controller.tooLong}
            onChange={event => controller.store.update({ review: event.target.value })}
          />
        </TabsContent>
        <TabsContent value="preview" className="min-w-0">
          <ImportMarkdown text={controller.text} />
        </TabsContent>
      </Tabs> : <><p className="text-xs text-muted-foreground">{t("skybot.import.chooseInstructions")}</p><ImportTextPreview text={controller.instructions.data.text} path="AGENTS.md" {...previewMode(controller, "merged-instructions")} /></>)}
    </TabsContent>
  </Tabs>;
}

export function ImportProjectInstructionsPreview({ item, controller }: { item: Extract<LocalImportItem, { kind: "instructions" }>; controller: SkyBotImportController }) {
  const { t } = useI18n();
  const limitId = useId();
  const diff = controller.diffs.get(item.id);
  const projects = (controller.chatProjects.data?.items ?? []).filter(project => !project.archived);
  const defaultName = item.projectName?.trim() || item.name;
  const target = diff?.targetProject ?? { mode: "create" as const, projectName: defaultName };
  const targetValue = target.mode === "existing" ? `project:${target.projectId}` : "__create__";
  const targetObj = diff?.targetProjectObj;
  const selected = controller.pending.some(entry => entry.id === item.id);
  const mergedText = controller.projectTextFor(target, targetObj);
  const tooLong = Array.from(mergedText).length > 16000;
  const viewKey = `${item.id}:project-instructions`;
  const editKey = `project-edit:${projectTargetKey(target)}`;
  const editMode = controller.previewModes?.[editKey] === "preview" ? "preview" : "edit";

  const options = [
    ...projects.map(project => ({
      value: `project:${project.id}`,
      label: project.rootPath ? `${project.name} (${project.rootPath})` : project.name,
    })),
    { value: "__create__", label: t("skybot.import.createProjectOption", { name: defaultName }) },
  ];

  return <div className="flex min-w-0 flex-1 flex-col gap-4">
    {item.projectPath && <p className="break-all text-xs text-muted-foreground">{t("skybot.import.matchedProjectHint", { path: item.projectPath })}</p>}
    {controller.chatProjects.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
    {controller.chatProjects.isError && <QueryError error={controller.chatProjects.error} retry={() => void controller.chatProjects.refetch()} />}
    {!controller.chatProjects.isPending && (
      <label className="grid min-w-0 gap-1 text-xs">
        {t("skybot.import.targetProject")}
        <SelectControl
          ariaLabel={t("skybot.import.targetProject")}
          placeholder={t("skybot.import.targetProject")}
          value={targetValue}
          options={options}
          disabled={controller.blocked || Boolean(controller.results[item.id] && !controller.results[item.id]?.error)}
          onChange={value => {
            controller.setProjectTarget(
              item,
              value === "__create__"
                ? { mode: "create", projectName: defaultName }
                : { mode: "existing", projectId: value.slice("project:".length) },
            );
          }}
        />
      </label>
    )}
    <Tabs value={controller.previewModes?.[viewKey] ?? "incoming"} onValueChange={mode => controller.store.update({ previewModes: { ...controller.store.state.previewModes, [viewKey]: mode } })} className="flex min-w-0 flex-1 flex-col">
      <TabsList variant="underline" aria-label={t("skybot.import.instructionView")} className="w-full shrink-0 justify-start">
        <TabsTrigger variant="underline" value="incoming">{t("skybot.import.incomingContents")}</TabsTrigger>
        <TabsTrigger variant="underline" value="merged">{t("skybot.import.resultingProjectInstructions")}</TabsTrigger>
      </TabsList>
      <TabsContent value="incoming" className="min-w-0 pt-4"><ImportTextPreview text={item.text} path={item.name} {...previewMode(controller, item.id)} /></TabsContent>
      <TabsContent value="merged" className="min-w-0 flex-1 pt-4 data-[state=active]:flex data-[state=active]:flex-col data-[state=active]:gap-3">
        {selected ? (
          <Tabs value={editMode} onValueChange={mode => controller.store.update({ previewModes: { ...controller.store.state.previewModes, [editKey]: mode } })} className="flex min-w-0 flex-1 flex-col gap-3">
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 text-xs">
              <TabsList aria-label={t("skybot.import.contentDisplay")}>
                <TabsTrigger value="edit">{t("skybot.import.sourceCode")}</TabsTrigger>
                <TabsTrigger value="preview">{t("skybot.import.documentPreview")}</TabsTrigger>
              </TabsList>
              <span id={limitId} className={tooLong ? "text-destructive" : "text-muted-foreground"}>
                {t("skybot.import.projectCharacterCount", { count: Array.from(mergedText).length })}
              </span>
            </div>
            {tooLong && <p id={`${limitId}-error`} role="alert" className="shrink-0 text-xs text-destructive">{t("skybot.import.projectInstructionsLimit")}</p>}
            <TabsContent value="edit" className="min-h-0 min-w-0 flex-1 data-[state=active]:flex data-[state=active]:flex-col">
              <Textarea
                rows={8}
                className="min-h-56 flex-1 resize-none font-mono text-xs leading-5"
                value={mergedText}
                disabled={controller.blocked}
                aria-label={t("skybot.import.resultingProjectInstructions")}
                aria-describedby={tooLong ? `${limitId} ${limitId}-error` : limitId}
                aria-invalid={tooLong}
                onChange={event => controller.setProjectReview(target, event.target.value)}
              />
            </TabsContent>
            <TabsContent value="preview" className="min-w-0"><ImportMarkdown text={mergedText} /></TabsContent>
          </Tabs>
        ) : (
          <>
            <p className="text-xs text-muted-foreground">{t("skybot.import.chooseInstructions")}</p>
            <ImportTextPreview text={targetObj?.instructions ?? ""} path="AGENTS.md" {...previewMode(controller, `${item.id}:existing-project`)} />
          </>
        )}
      </TabsContent>
    </Tabs>
  </div>;
}

export function ImportSkillPreview({ item, controller }: { item: Extract<LocalImportItem, { kind: "skill" }>; controller: SkyBotImportController }) {
  const { t, formatError } = useI18n();
  const diff = controller.diffs.get(item.id);
  const remoteDraft = diff?.remoteSkillDraft;
  const fileStatuses = diff?.skillComparison?.fileStatuses;
  const opened = useMemo(() => {
    try { return { archive: openLocalSkillArchive(item.archiveBase64) }; }
    catch (error) { return { error }; }
  }, [item.archiveBase64]);
  const localFiles = opened.archive?.files ?? [];
  const allFileEntries = useMemo(() => {
    const map = new Map<string, { path: string; size?: number; remoteFile?: SkillDraftFileView }>();
    for (const file of localFiles) map.set(file.path, { path: file.path, size: file.size });
    if (remoteDraft) {
      for (const rf of remoteDraft.files) {
        const existing = map.get(rf.path);
        if (existing) existing.remoteFile = rf;
        else map.set(rf.path, { path: rf.path, size: rf.size, remoteFile: rf });
      }
    }
    return Array.from(map.values());
  }, [localFiles, remoteDraft]);

  const chosen = controller.previewFiles?.[item.id];
  const activeEntry = allFileEntries.find(entry => entry.path === chosen)
    ?? allFileEntries.find(entry => entry.path === "SKILL.md")
    ?? allFileEntries[0];
  const hasLocalEntry = Boolean(activeEntry && localFiles.some(file => file.path === activeEntry.path));
  const read = useLocalSkillText(opened.archive, hasLocalEntry ? activeEntry?.path : undefined);
  const canCompare = Boolean(remoteDraft);
  const defaultCompareMode = diff?.status === "updatable" ? "compare" : "single";
  const compareMode = canCompare ? (controller.previewModes?.[`${item.id}:skill-compare`] ?? defaultCompareMode) : "single";
  const activeStatus: SkillFileDiffStatus | undefined = activeEntry && fileStatuses ? fileStatuses[activeEntry.path] : undefined;

  if (opened.error !== undefined) return <p role="alert" className="text-xs text-destructive">{formatError(opened.error, "skybot.import.previewFailed")}</p>;
  if (!activeEntry) return <p className="text-xs text-muted-foreground">{t("skybot.import.noPreviewFiles")}</p>;

  const localPanel = !hasLocalEntry ? (
    <p className="text-xs text-muted-foreground">{t("skybot.import.fileMissingLocal")}</p>
  ) : read.pending ? (
    <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>
  ) : read.error !== undefined ? (
    <p role="alert" className="text-xs text-destructive">{formatError(read.error, "skybot.import.previewFailed")}</p>
  ) : read.content?.status === "text" ? (
    <ImportTextPreview text={read.content.text} path={activeEntry.path} {...previewMode(controller, item.id)} />
  ) : read.content?.status === "binary" ? (
    <p className="text-xs text-muted-foreground">{t("skybot.import.binaryPreview")}</p>
  ) : read.content?.status === "too-large" ? (
    <p className="text-xs text-muted-foreground">{t("skybot.import.largePreview")}</p>
  ) : null;

  const remoteFile = activeEntry.remoteFile;
  const remotePanel = !remoteFile ? (
    <p className="text-xs text-muted-foreground">{t("skybot.import.fileMissingOnline")}</p>
  ) : remoteFile.kind === "binary" ? (
    <p className="text-xs text-muted-foreground">{t("skybot.import.binaryPreview")}</p>
  ) : (
    <ImportSource text={remoteFile.content ?? ""} />
  );

  return <div className="@container min-w-0 space-y-4">
    <div className="flex flex-wrap items-end gap-3">
      <label className="grid min-w-48 flex-1 gap-1 text-xs">{t("skybot.import.previewFile")}
        <SelectControl
          ariaLabel={t("skybot.import.previewFile")}
          placeholder={t("skybot.import.previewFile")}
          value={activeEntry.path}
          options={allFileEntries.map(entry => ({
            value: entry.path,
            label: entry.path,
            description: fileStatuses?.[entry.path] && fileStatuses[entry.path] !== "unchanged" ? t(skillDiffBadge[fileStatuses[entry.path]].label) : undefined,
          }))}
          onChange={path => controller.store.update({ previewFiles: { ...controller.store.state.previewFiles, [item.id]: path } })}
        />
      </label>
      {canCompare && (
        <Tabs value={compareMode} onValueChange={mode => controller.store.update({ previewModes: { ...controller.store.state.previewModes, [`${item.id}:skill-compare`]: mode } })}>
          <TabsList aria-label={t("skybot.import.skillCompareView")}>
            <TabsTrigger value="compare">{t("skybot.import.comparisonView")}</TabsTrigger>
            <TabsTrigger value="single">{t("skybot.import.singleView")}</TabsTrigger>
          </TabsList>
        </Tabs>
      )}
    </div>
    <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
      <span className="break-all">{activeEntry.path}{activeEntry.size !== undefined ? ` · ${t("skybot.import.fileBytes", { count: activeEntry.size })}` : ""}</span>
      {activeStatus && <Badge tone={skillDiffBadge[activeStatus].tone}>{t(skillDiffBadge[activeStatus].label)}</Badge>}
    </div>
    {compareMode === "compare" ? (
      <div className="grid min-w-0 grid-cols-1 gap-3 @xl:grid-cols-2">
        <div className="min-w-0 space-y-2 rounded-lg border border-border p-3">
          <h3 className="text-xs font-semibold text-muted-foreground">{t("skybot.import.onlineVersion")}</h3>
          {remotePanel}
        </div>
        <div className="min-w-0 space-y-2 rounded-lg border border-border p-3">
          <h3 className="text-xs font-semibold text-muted-foreground">{t("skybot.import.localVersion")}</h3>
          {localPanel}
        </div>
      </div>
    ) : localPanel}
  </div>;
}

function useLocalSkillText(archive: ReturnType<typeof openLocalSkillArchive> | undefined, path?: string) {
  type Read = { path?: string; pending: boolean; content?: LocalSkillPreviewContent; error?: unknown };
  const [read, setRead] = useState<Read>({ pending: true });
  useEffect(() => {
    let current = true;
    if (!archive || !path) {
      setRead({ path: undefined, pending: false });
      return;
    }
    setRead({ path, pending: true });
    void archive.readText(path).then(content => { if (current) setRead({ path, content, pending: false }); }, error => { if (current) setRead({ path, error, pending: false }); });
    return () => { current = false; };
  }, [archive, path]);
  return !path ? { pending: false } as Read : read.path === path ? read : { pending: true } as Read;
}

export function ImportSessionPreview({ item, controller, saved }: { item: Extract<LocalImportItem, { kind: "session" }>; controller: SkyBotImportController; saved: boolean }) {
  const { t, formatDateTime } = useI18n();
  const projects = (controller.chatProjects.data?.items ?? []).filter(project => !project.archived);
  const selectedProjectId = controller.sessionProjectIdFor(item);
  const targetLocked = controller.blocked || saved || Boolean(controller.store.progress.get(item.id)?.createKey);
  const options = [
    { value: "", label: t("skybot.import.sessionStandalone") },
    ...projects.map(project => ({ value: project.id, label: t("skybot.import.sessionProjectOption", { name: project.name }) })),
  ];
  const localDir = item.session.cwd || item.projectPath;

  return <div className="min-w-0 space-y-4">
    <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
      <Badge tone="muted">{t("skybot.import.sessionMessageCount", { count: item.session.messageCount })}</Badge>
      {item.session.updatedAt && <span>{formatDateTime(item.session.updatedAt)}</span>}
      {localDir && <span className="break-all">{t("skybot.import.sessionCwd", { path: localDir })}</span>}
    </div>
    {item.session.truncated && (
      <p className="text-xs text-muted-foreground">{t("skybot.import.sessionTruncated", { count: item.session.messages.length })}</p>
    )}
    <label className="grid gap-1 text-xs">{t("skybot.import.sessionTarget")}
      <SelectControl
        ariaLabel={t("skybot.import.sessionTarget")}
        placeholder={t("skybot.import.sessionStandalone")}
        value={selectedProjectId}
        disabled={targetLocked}
        options={options}
        onChange={value => controller.setSessionProjectTarget(item, value)}
      />
    </label>
    <div className="space-y-3" aria-label={t("skybot.import.sessionMessagesTitle")}>
      {item.session.messages.map((msg, index) => (
        <div key={`${item.id}-${index}`} className="space-y-1.5 rounded-lg border border-border-soft bg-muted/20 p-3">
          <div className="flex items-center justify-between gap-2 text-xs">
            <Badge tone={msg.role === "user" ? "info" : "muted"}>
              {t(msg.role === "user" ? "skybot.import.sessionRoleUser" : "skybot.import.sessionRoleAssistant")}
            </Badge>
            {msg.createdAt && <span className="text-muted-foreground">{formatDateTime(msg.createdAt)}</span>}
          </div>
          <ImportMarkdown text={msg.text} />
        </div>
      ))}
    </div>
  </div>;
}
