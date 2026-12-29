import { useEffect, useRef, useState, type ChangeEvent } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FilePlus2, FolderPlus, LoaderCircle, RefreshCw, Save, Tag, Upload } from "lucide-react";
import { useI18n } from "../components/use-i18n";
import { SkillFileTree, SkillFileContent } from "../components/skill-file-browser";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { formatDisplayVersion } from "../lib/format-version";
import { formatTranslatedError } from "../lib/i18n-errors";
import { isAutoSavedSnapshotVersion } from "../lib/workflow-resource-display";
import { deleteSkillDraft, deleteSkillDraftFile, getSkillDraft, publishSkillDraft, saveSkillDraftFile, saveSkillDraft } from "../lib/http-api";
import { tryAutoInstallSkybotSkill } from "../lib/skybot-capabilities-api";
import { CapabilityDeleteActions } from "./capability-delete-actions";

export type SkillDraftFile = { path: string; kind?: "text" | "binary" | "directory"; content?: string; size?: number; sha256?: string; executable?: boolean };
export type SkillDraftView = { capabilityId: string; workspaceId?: string; owner?: string; ownerDisplayName?: string; updatedBy?: string; updatedByDisplayName?: string; name: string; displayName: string; scope: "public" | "workspace_private"; revision: number; runtimeVersion?: string; files: SkillDraftFile[]; validation?: SkillValidationView; source?: { type: "git" | "zip" | "platform"; readonly?: boolean } };
type SkillValidationView = { valid: boolean; version?: string; runtimeVersion?: string; checkedAt?: string; errors?: string[]; warnings?: string[]; bundleSha256?: string; size?: number };
type EditorFile = SkillDraftFile & { dataBase64?: string };

const SEMVER_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/;
const EMPTY_VERSIONS: readonly string[] = [];

export function SkillWorkspace({ workspaceId, initialDraft, currentVersion, publishedVersions = EMPTY_VERSIONS, onPublished, onClose, canDelete = false, onDeleted }: { workspaceId: string; initialDraft: SkillDraftView; currentVersion?: string; publishedVersions?: readonly string[]; onPublished?: (version: string) => void; onClose: () => void; canDelete?: boolean; onDeleted?: () => void }) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState(initialDraft);
  const [files, setFiles] = useState<EditorFile[]>(initialDraft.files);
  const [deletedFolders, setDeletedFolders] = useState<string[]>([]);
  const [scope, setScope] = useState(initialDraft.scope === "public" ? "public" : "workspace_private");
  const [selectedPath, setSelectedPath] = useState(initialDraft.files.find(file => file.kind !== "directory")?.path ?? "");
  const [filterQuery, setFilterQuery] = useState("");
  const [newPath, setNewPath] = useState("");
  const [newKind, setNewKind] = useState<"file" | "folder">("file");
  const [showNew, setShowNew] = useState(false);
  const [uploadError, setUploadError] = useState(false);
  const [readingFile, setReadingFile] = useState(false);
  const [needsFinalSave, setNeedsFinalSave] = useState(false);
  const [activeVersion, setActiveVersion] = useState(currentVersion);
  const [locallyPublishedVersions, setLocallyPublishedVersions] = useState<string[]>([]);
  const knownPublishedVersions = mergePublishedVersions([...publishedVersions, ...locallyPublishedVersions], currentVersion);
  const latestFormalVersion = knownPublishedVersions[0];
  const isSnapshotVersion = Boolean(activeVersion && isAutoSavedSnapshotVersion(activeVersion));
  const showSnapshotPublishWarning = isSnapshotVersion && (scope === "public" || Boolean(latestFormalVersion));
  const visibleActiveVersion = activeVersion && !isSnapshotVersion ? activeVersion : latestFormalVersion;
  const [publishOpen, setPublishOpen] = useState(false);
  const [publishVersionInput, setPublishVersionInput] = useState("");
  const [publishedNotice, setPublishedNotice] = useState("");
  const saving = useRef(false);
  const readonly = draft.source?.type === "git" || draft.source?.readonly === true;
  const dirty = needsFinalSave || scope !== draft.scope || filesChanged(files, draft.files);
  const selected = files.find(file => file.path === selectedPath && file.kind !== "directory") ?? files.find(file => file.kind !== "directory");
  const targetWorkspace = draft.workspaceId || workspaceId;

  useEffect(() => {
    setActiveVersion(currentVersion);
  }, [currentVersion]);

  async function persistDraftChanges(nextFiles: EditorFile[], forceSave: boolean) {
    setNeedsFinalSave(true);
    let current = draft;
    const accept = (next: SkillDraftView) => { current = next; setDraft(next); };
    for (const file of nextFiles.filter(file => file.kind !== "directory" && !sameFile(file, current.files.find(saved => saved.path === file.path)))) {
      accept(await saveSkillDraftFile({ workspaceId: targetWorkspace, capabilityId: current.capabilityId, path: file.path, dataBase64: file.dataBase64 ?? textBase64(file.content ?? ""), expectedRevision: current.revision }));
    }
    for (const folder of deletedFolders) {
      if (nextFiles.some(local => local.path.startsWith(folder))) continue;
      if (!current.files.some(saved => saved.path.startsWith(folder))) continue;
      accept(await deleteSkillDraftFile({ workspaceId: targetWorkspace, capabilityId: current.capabilityId, path: folder, expectedRevision: current.revision }));
    }
    const attemptedDeletes = new Set<string>();
    while (true) {
      const file = current.files.find(candidate => !attemptedDeletes.has(candidate.path) && !nextFiles.some(local => local.path === candidate.path));
      if (!file) break;
      attemptedDeletes.add(file.path);
      accept(await deleteSkillDraftFile({ workspaceId: targetWorkspace, capabilityId: current.capabilityId, path: file.path, expectedRevision: current.revision }));
    }
    if (forceSave || scope !== current.scope || current.revision !== draft.revision) {
      accept(await saveSkillDraft({ workspaceId: targetWorkspace, capabilityId: current.capabilityId, expectedRevision: current.revision, scope: scope as "workspace_private" | "public" }));
    }
    return current;
  }

  const autoInstallToSkybot = (capabilityId: string) => {
    const installWorkspace = workspaceId || targetWorkspace;
    void tryAutoInstallSkybotSkill(installWorkspace, capabilityId).then((installed) => {
      if (installed) {
        void queryClient.invalidateQueries({ queryKey: ["skybot-capabilities"] });
        void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] });
      }
    });
  };
  const invalidateSkillCaches = () => {
    void queryClient.invalidateQueries({ queryKey: ["capabilities"] });
    void queryClient.invalidateQueries({ queryKey: ["skill-drafts"] });
    void queryClient.invalidateQueries({ queryKey: ["skill-draft"] });
    void queryClient.invalidateQueries({ queryKey: ["skill-release-bundle"] });
    void queryClient.invalidateQueries({ queryKey: ["agent-capability-catalog"] });
    void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] });
  };
  const save = useMutation({
    mutationFn: () => persistDraftChanges(files, true),
    onSuccess: next => {
      setDraft(next); setFiles(next.files); setScope(next.scope === "public" ? "public" : "workspace_private");
      setDeletedFolders([]); setNeedsFinalSave(false); setPublishedNotice("");
      const reportedVersion = next.runtimeVersion?.trim() || next.validation?.runtimeVersion?.trim();
      const declaredVersion = extractFrontmatterVersion(next.files);
      const isNewFormal = Boolean(declaredVersion && SEMVER_RE.test(declaredVersion) && !isAutoSavedSnapshotVersion(declaredVersion) && !knownPublishedVersions.includes(declaredVersion));
      setActiveVersion((prev) => reportedVersion || (isNewFormal ? declaredVersion : (prev && isAutoSavedSnapshotVersion(prev) ? prev : "0.0.0-saved.local")));
      invalidateSkillCaches();
      autoInstallToSkybot(next.capabilityId);
    },
    onSettled: () => { saving.current = false; },
  });
  const publish = useMutation({
    mutationFn: async (targetVersion: string) => {
      const trimmed = targetVersion.trim();
      const syncedFiles = syncFrontmatterVersion(files, trimmed);
      const shouldSave = needsFinalSave || scope !== draft.scope || filesChanged(syncedFiles, draft.files);
      const current = shouldSave ? await persistDraftChanges(syncedFiles, true) : draft;
      if (shouldSave) {
        setFiles(current.files);
        setScope(current.scope === "public" ? "public" : "workspace_private");
        setDeletedFolders([]);
        setNeedsFinalSave(false);
      }
      return publishSkillDraft({
        workspaceId: targetWorkspace,
        capabilityId: current.capabilityId,
        expectedRevision: current.revision,
        version: trimmed,
      });
    },
    onSuccess: (result, targetVersion) => {
      const publishedVersion = result.capability?.tags?.latest || targetVersion.trim();
      setDraft(result.draft);
      setFiles(result.draft.files);
      setScope(result.draft.scope === "public" ? "public" : "workspace_private");
      setDeletedFolders([]);
      setNeedsFinalSave(false);
      setActiveVersion(publishedVersion);
      setLocallyPublishedVersions((prev) => mergePublishedVersions(prev, publishedVersion));
      setPublishedNotice(publishedVersion);
      setPublishOpen(false);
      invalidateSkillCaches();
      onPublished?.(publishedVersion);
      autoInstallToSkybot(result.draft.capabilityId);
    },
  });
  const refresh = useMutation({
    mutationFn: () => getSkillDraft({ workspaceId: targetWorkspace, capabilityId: draft.capabilityId }),
    onSuccess: next => {
      setDraft(next); setFiles(next.files); setScope(next.scope === "public" ? "public" : "workspace_private");
      setSelectedPath(next.files.find(file => file.kind !== "directory")?.path ?? ""); setDeletedFolders([]); setUploadError(false); setPublishedNotice(""); save.reset();
    },
  });
  const busy = save.isPending || refresh.isPending || publish.isPending || readingFile;
  const trimmedPublishVersion = publishVersionInput.trim();
  const publishVersionValid = SEMVER_RE.test(trimmedPublishVersion);

  function openPublishDialog() {
    publish.reset();
    setPublishVersionInput(suggestPublishVersion(visibleActiveVersion ?? activeVersion, extractFrontmatterVersion(files), knownPublishedVersions));
    setPublishOpen(true);
  }

  function addPath() {
    const path = normalizePath(newPath, newKind);
    if (!path || files.some(file => file.path === path)) return;
    setFiles(current => [...current, { path, kind: "text", content: "" }]);
    setSelectedPath(path); setNewPath(""); setShowNew(false);
  }

  async function addBinary(event: ChangeEvent<HTMLInputElement>) {
    const input = event.target;
    const binary = input.files?.[0];
    if (!binary || readonly || busy) return;
    setReadingFile(true); setUploadError(false);
    try {
      const dataBase64 = await binaryBase64(binary);
      const file: EditorFile = { path: binary.name, kind: "binary", size: binary.size, dataBase64 };
      setFiles(current => [...current.filter(existing => existing.path !== file.path), file]);
      setSelectedPath(file.path);
    } catch { setUploadError(true); }
    finally { input.value = ""; setReadingFile(false); }
  }

  return <div className="flex h-full min-h-128 flex-col" aria-label={t("skill.skillWorkspace.skillFileWorkspace")}>
    <header className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-3">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="break-words text-base font-semibold">{draft.displayName || draft.name}</h2>
          {visibleActiveVersion && <span className="rounded-md bg-muted px-2 py-0.5 text-xs text-muted-foreground" title={visibleActiveVersion}>{formatDisplayVersion(visibleActiveVersion)}</span>}
          {showSnapshotPublishWarning && <span className="rounded-md bg-warning/15 px-2 py-0.5 text-xs text-warning">{t(latestFormalVersion ? "skill.lifecycle.hasUnpublishedChangesBadge" : "skill.lifecycle.unpublishedDraftBadge")}</span>}
        </div>
        <p role="status" className="mt-1 text-xs text-muted-foreground">
          {publishedNotice
            ? t("skill.lifecycle.publishedVersion", { version: publishedNotice })
            : t(save.isPending ? "skill.lifecycle.saving" : dirty ? "skill.lifecycle.unsaved" : "skill.lifecycle.saved")}
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <SelectControl ariaLabel={t("skill.lifecycle.visibility")} placeholder={t("skill.lifecycle.visibility")} value={scope} options={[{ value: "workspace_private", label: t("skill.lifecycle.workspace") }, { value: "public", label: t("skill.lifecycle.public") }]} disabled={readonly || busy} onChange={setScope} />
        <Button variant="outline" size="sm" type="button" onClick={() => refresh.mutate()} disabled={busy}><RefreshCw size={14} />{t(dirty ? "skill.lifecycle.reloadChanges" : "skill.skillWorkspace.refresh")}</Button>
        {!readonly && <Button size="sm" type="button" disabled={busy || !dirty} onClick={() => { if (saving.current) return; saving.current = true; save.mutate(); }}>{save.isPending ? <LoaderCircle className="animate-spin" size={14} /> : <Save size={14} />}{t("skill.lifecycle.save")}</Button>}
        {!readonly && <Button variant="outline" size="sm" type="button" disabled={busy} onClick={openPublishDialog}><Tag size={14} />{t("skill.lifecycle.publishVersion")}</Button>}
        {canDelete && onDeleted && (
          <CapabilityDeleteActions
            resourceName={draft.displayName || draft.name}
            resourceId={draft.capabilityId}
            disabled={busy}
            onConfirmDelete={() => deleteSkillDraft({ workspaceId: targetWorkspace, capabilityId: draft.capabilityId, expectedRevision: draft.revision })}
            onDeleted={onDeleted}
          />
        )}
        <Button variant="ghost" size="sm" type="button" disabled={busy || dirty} onClick={onClose}>{t("skill.skillWorkspace.close")}</Button>
      </div>
    </header>
    {!readonly && showSnapshotPublishWarning && (
      <div role="status" className="flex flex-wrap items-center justify-between gap-2 border-b border-warning/30 bg-warning/10 px-5 py-2.5 text-xs text-foreground">
        <span>{latestFormalVersion ? t("skill.lifecycle.hasUnpublishedChangesBanner", { version: formatDisplayVersion(latestFormalVersion) }) : t("skill.lifecycle.snapshotBanner")}</span>
        <Button variant="outline" size="sm" type="button" disabled={busy} onClick={openPublishDialog}>
          <Tag size={14} />{t("skill.lifecycle.publishFormalVersion")}
        </Button>
      </div>
    )}
    {publishOpen && (
      <Dialog
        open
        title={t("skill.lifecycle.publishTitle")}
        busy={publish.isPending}
        closeDisabled={publish.isPending}
        onClose={() => !publish.isPending && setPublishOpen(false)}
        footer={
          <>
            <Button type="button" variant="outline" data-dialog-cancel="" disabled={publish.isPending} onClick={() => setPublishOpen(false)}>{t("skill.lifecycle.cancel")}</Button>
            <Button type="button" disabled={publish.isPending || !publishVersionValid} onClick={() => publish.mutate(trimmedPublishVersion)}>
              {publish.isPending && <LoaderCircle className="animate-spin" size={14} />}
              {t(publish.isPending ? "skill.lifecycle.publishing" : "skill.lifecycle.publishConfirm")}
            </Button>
          </>
        }
      >
        <div className="grid gap-3 text-xs">
          <p className="m-0 leading-5 text-muted-foreground">{t("skill.lifecycle.publishDescription")}</p>
          {visibleActiveVersion && (
            <div className="flex items-center gap-2 text-muted-foreground">
              <span>{t("skill.lifecycle.currentVersion")}</span>
              <code className="rounded-sm bg-surface-subtle px-1.5 py-0.5 font-mono text-foreground" title={visibleActiveVersion}>{formatDisplayVersion(visibleActiveVersion)}</code>
            </div>
          )}
          <label className="grid gap-1.5">
            <span className="font-medium text-foreground">{t("skill.lifecycle.versionLabel")}</span>
            <Input
              aria-label={t("skill.lifecycle.versionLabel")}
              placeholder={t("skill.lifecycle.versionPlaceholder")}
              value={publishVersionInput}
              disabled={publish.isPending}
              onChange={(event) => { publish.reset(); setPublishVersionInput(event.target.value); }}
            />
          </label>
          <p className="m-0 text-muted-foreground">{t("skill.lifecycle.versionHint")}</p>
          {trimmedPublishVersion !== "" && !publishVersionValid && <p role="alert" className="m-0 text-destructive">{t("skill.lifecycle.versionInvalid")}</p>}
          {publish.isError && <p role="alert" className="m-0 text-destructive">{formatTranslatedError(t, publish.error, "skill.lifecycle.publishFailed")}</p>}
        </div>
      </Dialog>
    )}
    {(save.isError || uploadError) && <p role="alert" className="border-b border-border px-5 py-3 text-xs text-destructive">{t("skill.lifecycle.saveFailed")}</p>}
    {refresh.isError && <p role="alert" className="border-b border-border px-5 py-3 text-xs text-destructive">{t("skill.lifecycle.reloadFailed")}</p>}
    <div className="grid min-h-0 flex-1 grid-cols-[minmax(11rem,15rem)_minmax(0,1fr)]">
      <aside className="flex min-h-0 min-w-0 flex-col border-r border-border bg-muted/20">
        <header className="flex min-h-12 items-center justify-between border-b border-border px-3 text-xs"><span>{t("skill.skillWorkspace.files")}</span>{!readonly && <div className="flex gap-1"><Button variant="ghost" size="icon" type="button" disabled={busy} aria-label={t("skill.skillWorkspace.newFileOrFolder")} onClick={() => { setShowNew(true); setNewKind("file"); }}><FilePlus2 size={14} /></Button><Button variant="ghost" size="icon" type="button" disabled={busy} aria-label={t("skill.skillWorkspace.newFolder")} onClick={() => { setShowNew(true); setNewKind("folder"); }}><FolderPlus size={14} /></Button></div>}</header>
        <div className="border-b border-border p-2"><Input className="h-7 text-xs" aria-label={t("skill.skillFileBrowser.filterFiles")} placeholder={t("skill.skillFileBrowser.filterFilesPlaceholder")} value={filterQuery} onChange={event => setFilterQuery(event.target.value)} /></div>
        {showNew && <form className="flex gap-1 border-b border-border p-2" onSubmit={event => { event.preventDefault(); addPath(); }}><Input aria-label={newKind === "folder" ? t("skill.skillWorkspace.newFolderPath") : t("skill.skillWorkspace.newFilePath")} autoFocus placeholder={newKind === "folder" ? "references/" : "references/guide.md"} value={newPath} disabled={busy} onChange={event => setNewPath(event.target.value)} /><Button size="sm" type="submit" disabled={busy}>{t("skill.skillWorkspace.add")}</Button></form>}
        <div className="min-h-0 flex-1 overflow-auto"><SkillFileTree files={files} selected={selected?.path} onSelect={setSelectedPath} filterQuery={filterQuery} onDelete={readonly || busy ? undefined : target => {
          if (target.endsWith("/")) {
            setFiles(current => current.filter(file => !file.path.startsWith(target)));
            setDeletedFolders(current => (current.includes(target) ? current : [...current, target]));
            return;
          }
          setFiles(current => current.filter(file => file.path !== target));
        }} /></div>
        {!readonly && <label className="flex items-center gap-2 border-t border-border px-3 py-3 text-xs text-muted-foreground"><Upload size={13} />{t("skill.skillWorkspace.uploadBinaryFile")}<Input aria-label={t("skill.skillWorkspace.uploadBinaryFile")} className="hidden" type="file" disabled={busy} onChange={addBinary} /></label>}
      </aside>
      <div className="flex min-h-128 min-w-0 flex-col">{selected ? <SkillFileContent key={selected.path} file={selected} resourceId={draft.capabilityId} onChange={readonly || busy ? undefined : content => setFiles(current => current.map(file => file.path === selected.path ? { ...file, content } : file))} /> : <p className="p-5 text-xs text-muted-foreground">{t("skill.skillWorkspace.selectAFileToStartEditing")}</p>}</div>
    </div>
  </div>;
}

function sameFile(file: EditorFile, saved?: SkillDraftFile) { return Boolean(saved && !file.dataBase64 && file.kind === saved.kind && file.content === saved.content && file.executable === saved.executable); }
function filesChanged(files: EditorFile[], saved: SkillDraftFile[]) { return files.length !== saved.length || files.some(file => !sameFile(file, saved.find(candidate => candidate.path === file.path))); }
function normalizePath(value: string, kind: "file" | "folder") {
  const path = value.trim();
  if (!path || path.startsWith("/") || path.includes("\\")) return "";
  const asFolder = kind === "folder" || path.endsWith("/");
  const clean = asFolder ? path.replace(/\/+$/, "") : path;
  if (!clean || clean.split("/").some(part => !part || part === "." || part === ".." || part === ".git")) return "";
  return asFolder ? `${clean}/.keep` : clean;
}
function textBase64(value: string) { return btoa(unescape(encodeURIComponent(value))); }
function binaryBase64(file: File) { return new Promise<string>((resolve, reject) => { const reader = new FileReader(); reader.onerror = () => reject(reader.error); reader.onload = () => resolve(String(reader.result).split(",", 2)[1] ?? ""); reader.readAsDataURL(file); }); }

function extractFrontmatterVersion(files: EditorFile[]): string {
  const skillMd = files.find((file) => file.path === "SKILL.md" && file.kind !== "directory")?.content;
  if (!skillMd) return "";
  const match = skillMd.match(/^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/);
  if (!match) return "";
  const line = match[1].split(/\r?\n/).find((item) => /^\s*version\s*:/.test(item));
  if (!line) return "";
  const value = line.replace(/^\s*version\s*:\s*/, "").trim().replace(/^["']|["']$/g, "");
  return SEMVER_RE.test(value) ? value : "";
}

function syncFrontmatterVersion(files: EditorFile[], nextVersion: string): EditorFile[] {
  const index = files.findIndex((file) => file.path === "SKILL.md" && file.kind !== "directory");
  if (index < 0) return files;
  const skillMd = files[index];
  const content = skillMd.content ?? "";
  const match = content.match(/^---\r?\n([\s\S]*?)\r?\n---(\r?\n|$)/);
  if (!match) return files;
  const lines = match[1].split(/\r?\n/);
  const versionIndex = lines.findIndex((item) => /^\s*version\s*:/.test(item));
  if (versionIndex < 0) return files;
  const current = lines[versionIndex].replace(/^\s*version\s*:\s*/, "").trim().replace(/^["']|["']$/g, "");
  if (current === nextVersion) return files;
  const updatedLines = [...lines];
  const indent = lines[versionIndex].match(/^(\s*)/)?.[1] ?? "";
  updatedLines[versionIndex] = `${indent}version: ${nextVersion}`;
  const updatedContent = `---\n${updatedLines.join("\n")}\n---${match[2]}${content.slice(match[0].length)}`;
  return files.map((file, i) => (i === index ? { ...file, content: updatedContent } : file));
}

type SemverParts = { major: number; minor: number; patch: number; raw: string };

function parseSemver(value?: string): SemverParts | null {
  if (!value || isAutoSavedSnapshotVersion(value)) return null;
  const match = value.trim().match(/^(\d+)\.(\d+)\.(\d+)/);
  if (!match || !SEMVER_RE.test(value.trim())) return null;
  return { major: Number(match[1]), minor: Number(match[2]), patch: Number(match[3]), raw: value.trim() };
}

function compareSemver(a: SemverParts, b: SemverParts): number {
  if (a.major !== b.major) return a.major - b.major;
  if (a.minor !== b.minor) return a.minor - b.minor;
  return a.patch - b.patch;
}

function mergePublishedVersions(versions: readonly string[], candidate?: string): string[] {
  const seen = new Set<string>();
  for (const item of [...versions, ...(candidate ? [candidate] : [])]) {
    if (item && SEMVER_RE.test(item.trim()) && !isAutoSavedSnapshotVersion(item.trim())) {
      seen.add(item.trim());
    }
  }
  return Array.from(seen);
}

function suggestPublishVersion(currentVersion?: string, frontmatterVersion?: string, publishedVersions: readonly string[] = []): string {
  const isSnapshot = Boolean(currentVersion && isAutoSavedSnapshotVersion(currentVersion));
  const published = mergePublishedVersions(publishedVersions, currentVersion);
  const publishedSet = new Set(published);
  let highest: SemverParts | null = null;
  for (const value of published) {
    const parsed = parseSemver(value);
    if (parsed && (!highest || compareSemver(parsed, highest) > 0)) highest = parsed;
  }
  const front = parseSemver(frontmatterVersion);
  if (front && !publishedSet.has(front.raw)) {
    if (highest && compareSemver(front, highest) > 0) return front.raw;
    if (!highest && !isSnapshot) return front.raw;
  }
  if (highest) return `${highest.major}.${highest.minor}.${highest.patch + 1}`;
  if (front && isSnapshot) return `${front.major}.${front.minor}.${front.patch + 1}`;
  return "1.0.0";
}
