import { PageFormField } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, CircleX, LoaderCircle } from "lucide-react";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../components/ui/disclosure";
import { FileUpload } from "../components/ui/file-upload";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "../components/ui/tabs";
import { Textarea } from "../components/ui/textarea";
import { listGitConnectors, publishSkillDraft, saveSkillSource, syncSkillSources, uploadSkillZip } from "../lib/http-api";
import { createRequestId } from "../lib/request-id";
import { tryAutoInstallSkybotSkill } from "../lib/skybot-capabilities-api";
import type { SkillDraftView } from "../lib/types";

type SkillScope = "workspace_private" | "public";
type SkillCreateMode = "git" | "zip";
type ZipItem = { id: string; file: File; status: "pending" | "working" | "success" | "error"; draft?: SkillDraftView; message?: unknown };

/** 导入方式共用资源归属；选择 ZIP 只更新本地队列，明确提交后才逐包创建草稿。 */
export function SkillCreateDialog({ workspaceId, owner, initialScope, initialMode = "git", canPublishPrivate, canPublishPublic, onClose, onDraft, onCatalogChanged, onSynced }: { workspaceId: string; owner: string; initialScope: SkillScope; initialMode?: SkillCreateMode; canPublishPrivate: boolean; canPublishPublic: boolean; onClose: () => void; onDraft: (draft: SkillDraftView) => void; onCatalogChanged: () => void; onSynced: () => void }) { const { t, formatError } = useI18n();
  const [mode, setMode] = useState<SkillCreateMode>(initialMode);
  const [scope, setScope] = useState<SkillScope>((initialScope === "public" || !canPublishPrivate) && canPublishPublic ? "public" : "workspace_private");
  const [notice, setNotice] = useState<unknown>("");
  const [zipItems, setZipItems] = useState<ZipItem[]>([]);
  const [credentialSource, setCredentialSource] = useState<"anonymous" | "user" | "workspace">("user");
  const scopedCredential = scope === "public" ? "anonymous" : credentialSource;
  const [git, setGit] = useState({ serviceId: "", repository: "", ref: "main", discoveryRoot: "skills", includePaths: "", excludePatterns: "", scheduleMinutes: "15" });
  const queryClient = useQueryClient();
  const submitting = useRef(false);
  const gitServices = useQuery({ queryKey: ["git-connectors"], queryFn: listGitConnectors, enabled: mode === "git", retry: false });
  const zip = useMutation({
    mutationFn: async (queue: ZipItem[]) => {
      let successful = 0;
      let installedAny = false;
      for (const item of queue) {
        updateZip(item.id, { status: "working", message: undefined });
        try {
          let draft = await uploadSkillZip({ workspaceId, scope, file: item.file });
          let versionConflict = "";
          let publishedOk = false;
          if (draft.validation?.valid) {
            const explicitVersion = draft.validation.version?.trim();
            const candidates = resolveZipPublishCandidates(explicitVersion);
            for (const version of candidates) {
              try {
                const published = await publishSkillDraft({
                  workspaceId,
                  capabilityId: draft.capabilityId,
                  expectedRevision: draft.revision,
                  version,
                });
                draft = published.draft;
                publishedOk = true;
                break;
              } catch (publishErr) {
                const isConflict = typeof publishErr === "object" && publishErr !== null && "status" in publishErr && publishErr.status === 409;
                if (explicitVersion && isConflict) {
                  versionConflict = explicitVersion;
                  break;
                }
                if (explicitVersion || !isConflict) break;
              }
            }
          }
          const installed = await tryAutoInstallSkybotSkill(workspaceId, draft.capabilityId);
          if (installed) {
            installedAny = true;
          }
          const resultMessage = versionConflict
            ? new LocalizedError("skill.lifecycle.importedSnapshotConflict", { version: versionConflict })
            : !publishedOk
              ? new LocalizedError("skill.lifecycle.importedSnapshotUnpublished")
              : new LocalizedError(installed ? "skill.lifecycle.imported" : "skill.lifecycle.importedOnly");
          updateZip(item.id, { status: "success", draft, message: resultMessage });
          successful++;
        } catch (reason) {
          updateZip(item.id, { status: "error", message: reason });
        }
      }
      return { successful, installedAny };
    },
    onSuccess: ({ successful, installedAny }) => {
      if (successful > 0) onCatalogChanged();
      if (installedAny) {
        void queryClient.invalidateQueries({ queryKey: ["skybot-capabilities"] });
        void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] });
      }
    },
    onSettled: () => { submitting.current = false; },
  });
  const gitSync = useMutation({
    mutationFn: async () => {
      const saved = await saveSkillSource({ credentialSource: scopedCredential, workspaceId, scope, serviceId: git.serviceId, repository: git.repository.trim(), ref: git.ref.trim(), discoveryRoot: git.discoveryRoot.trim(), includePaths: lines(git.includePaths), excludePatterns: lines(git.excludePatterns), scheduleMinutes: Number(git.scheduleMinutes), owner });
      const sourceId = (saved as { id?: string }).id;
      if (!sourceId) throw new LocalizedError("skill.skillCreateDialog.savingTheSourceReturnedNoSourceIdSynchronizationCannot");
      await syncSkillSources({ workspaceId, sourceIds: [sourceId] });
    },
    onSuccess: onSynced,
    onError: () => setNotice(new LocalizedError("skill.skillCreateDialog.gitSynchronizationFailedCheckServiceCredentialsRepositoryBranchAnd")),
    onSettled: () => { submitting.current = false; },
  });

  const pending = zip.isPending || gitSync.isPending;
  const canImport = zipItems.some((item) => item.status === "pending" || item.status === "error");
  const scopeOptions = [...(canPublishPrivate ? [{ value: "workspace_private", label: t("skill.lifecycle.workspace") }] : []), ...(canPublishPublic ? [{ value: "public", label: t("skill.lifecycle.public") }] : [])];

  function updateZip(id: string, update: Partial<ZipItem>) {
    setZipItems((items) => items.map((item) => item.id === id ? { ...item, ...update } : item));
  }
  function chooseFiles(files: FileList | null) {
    if (!files || submitting.current) return;
    setNotice("");
    // FileUpload 会清空原生 input；先复制 FileList，避免 React 延迟更新时读取到空列表。
    const selected = Array.from(files).map((file) => ({ id: createRequestId(), file, status: "pending" as const }));
    setZipItems((items) => [...items, ...selected]);
  }
  function submit() {
    if (submitting.current || !scopeOptions.some(option => option.value === scope)) return;
    setNotice("");
    if (mode === "zip") {
      // 成功项保留在结果列表但不再提交；一成功一失败后重试，只上传失败的那个文件。
      const queue = zipItems.filter((item) => item.status === "pending" || item.status === "error");
      if (!queue.length) return;
      submitting.current = true;
      zip.mutate(queue);
      return;
    }
    if (!git.serviceId || !git.repository.trim() || !git.ref.trim() || !git.discoveryRoot.trim()) {
      setNotice(new LocalizedError("skill.skillCreateDialog.selectAGitServiceAndEnterARepositoryBranch"));
      return;
    }
    if (git.discoveryRoot.startsWith("/") || git.discoveryRoot.includes("\\") || git.discoveryRoot.split("/").includes("..")) {
      setNotice(new LocalizedError("skill.skillCreateDialog.theDiscoveryDirectoryMustBeARelativePathWithin"));
      return;
    }
    submitting.current = true;
    gitSync.mutate();
  }

  const footer = <>
    <span className="mr-auto text-2xs text-muted-foreground">{pending ? t("skill.skillCreateDialog.processing") : mode === "zip" ? t("skill.lifecycle.importHint") : t("skill.lifecycle.syncHint")}</span>
    <Button type="button" variant="ghost" disabled={pending} onClick={onClose}>{t("skill.skillCreateDialog.done")}</Button>
    <Button type="submit" form="skill-create-form" disabled={pending || !scopeOptions.some(option => option.value === scope) || (mode === "zip" && !canImport)}>{mode === "zip" ? zip.isPending ? t("skill.skillCreateDialog.importing") : t("skill.skillCreateDialog.importSelectedZips") : gitSync.isPending ? t("skill.skillCreateDialog.synchronizing") : t("skill.lifecycle.sync")}</Button>
  </>;
  return <Dialog open title={t("resourceCreation.importSkillMenu")} busy={pending} closeDisabled={pending} className="w-[min(44rem,calc(100vw-2rem))]" bodyClassName="p-6" footer={footer} onClose={onClose} initialFocusSelector='[data-slot="tabs-trigger"][data-state="active"]'>
    <form id="skill-create-form" onSubmit={(event) => { event.preventDefault(); submit(); }}>
      <Tabs value={mode} onValueChange={(value) => { setMode(value as SkillCreateMode); setNotice(""); }}>
        <TabsList variant="underline" className="w-full justify-start" aria-label={t("skill.skillCreateDialog.skillSource")}>
          <TabsTrigger value="git" variant="underline" disabled={pending}>{t("skill.skillCreateDialog.gitSynchronization")}</TabsTrigger>
          <TabsTrigger value="zip" variant="underline" disabled={pending}>{t("skill.skillCreateDialog.zipImport")}</TabsTrigger>
        </TabsList>
        <div className="my-5 w-52 max-w-full space-y-2">
          <p className="text-xs">{t("skill.lifecycle.visibility")}</p>
          <SelectControl ariaLabel={t("skill.skillCreateDialog.skillResourceScope")} placeholder={t("skill.skillCreateDialog.selectScope")} value={scope} options={scopeOptions} disabled={pending || zipItems.some((item) => item.status === "success")} onChange={(value) => setScope(value as SkillScope)} />
        </div>
        <TabsContent value="zip" className="space-y-4">
          <p className="text-xs leading-6 text-muted-foreground">{t("skill.skillCreateDialog.selectMultipleZipsEachContainingSkillMdAtIts")}</p>
          <FileUpload ariaLabel={t("skill.skillCreateDialog.skillZipFiles")} title={t("skill.skillCreateDialog.selectOneOrMoreZipFiles")} description={t("skill.skillCreateDialog.addFilesInMultipleBatches")} accept=".zip,application/zip" multiple disabled={pending} onFiles={chooseFiles} onRejected={() => setNotice(new LocalizedError("skill.skillCreateDialog.zipOnlyDropError"))} />
          <section aria-label={t("skill.skillCreateDialog.zipImportResults")} className="divide-y divide-border">
            <div className="flex items-center justify-between gap-2 py-3 text-xs"><strong>{t("catalog.sentences.skill_create_dialog.value70", { value0: zipItems.length })}</strong><span role="status">{t("catalog.sentences.skill_create_dialog.value71", { value0: zipItems.filter((item) => item.status === "success").length, value1: zipItems.filter((item) => item.status === "error").length })}</span></div>
            {zipItems.map((item) => <div key={item.id} className="flex items-center gap-3 py-3 text-xs">
              {item.status === "success" && <CheckCircle2 size={15} className="shrink-0 text-success" />}
              {item.status === "error" && <CircleX size={15} className="shrink-0 text-destructive" />}
              {item.status === "working" && <LoaderCircle size={15} className="shrink-0 animate-spin" />}
              <div className="min-w-0 flex-1"><p className="break-all font-medium">{item.file.name}</p><p className="mt-1 break-words text-muted-foreground">{Math.ceil(item.file.size / 1024)} KB · {item.status === "pending" ? t("skill.skillCreateDialog.awaitingImport") : item.status === "working" ? t("skill.skillCreateDialog.importing") : item.message ? formatError(item.message) : ""}</p></div>
              {item.draft ? <Button type="button" disabled={pending} variant="ghost" size="sm" onClick={() => onDraft(item.draft!)}>{t("skill.lifecycle.edit")}</Button> : <Button type="button" disabled={pending} variant="ghost" size="sm" aria-label={t("skill.skillCreateDialog.remove", { value0: item.file.name })} onClick={() => setZipItems((items) => items.filter((value) => value.id !== item.id))}>{t("skill.skillCreateDialog.removeText")}</Button>}
            </div>)}
          </section>
        </TabsContent>
        <TabsContent value="git" className="space-y-5">
          <p className="text-xs leading-6 text-muted-foreground">{t("skill.lifecycle.gitHint")}</p>
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2"><p className="text-xs">{t("skill.skillCreateDialog.gitServices")}</p><SelectControl ariaLabel={t("skill.skillCreateDialog.gitServices")} value={git.serviceId} placeholder={gitServices.isLoading ? t("skill.skillCreateDialog.loadingGitServices") : t("skill.skillCreateDialog.selectAConfiguredService")} options={(gitServices.data ?? []).filter((item) => item.enabled).map((item) => ({ value: item.id, label: item.name }))} disabled={pending || gitServices.isLoading} onChange={(value) => setGit({ ...git, serviceId: value })} /></div>
            <label className="grid gap-2 text-xs">{t("skill.skillCreateDialog.repository")}<Input disabled={pending} aria-label={t("skill.skillCreateDialog.gitRepository")} value={git.repository} onChange={(event) => setGit({ ...git, repository: event.target.value })} placeholder="team/skills" /></label>
            <label className="grid gap-2 text-xs">{t("skill.skillCreateDialog.branchTagCommit")}<Input disabled={pending} aria-label={t("catalog.labels.gitRef")} value={git.ref} onChange={(event) => setGit({ ...git, ref: event.target.value })} /></label>
            <div className="space-y-2"><p className="text-xs">{t("skill.skillCreateDialog.syncInterval")}</p><SelectControl ariaLabel={t("skill.skillCreateDialog.syncInterval")} disabled={pending} value={git.scheduleMinutes} placeholder={t("skill.skillCreateDialog.selectInterval")} options={[{ value: "5", label: t("skill.skillCreateDialog.5Minutes") }, { value: "15", label: t("skill.skillCreateDialog.15MinutesDefault") }, { value: "60", label: t("skill.skillCreateDialog.1Hour") }, { value: "1440", label: t("skill.skillCreateDialog.24Hours") }]} onChange={(value) => setGit({ ...git, scheduleMinutes: value })} /></div>
          </div>
          <PageFormField label={t("workspaceSettings.credentialSource")} hint={t("workspaceSettings.syncScope")}><SelectControl ariaLabel={t("workspaceSettings.credentialSource")} value={scopedCredential} placeholder={t("workspaceSettings.credentialSource")} disabled={pending || scope === "public"} options={[{ value: "anonymous", label: t("workspaceSettings.anonymous") }, ...(scope !== "public" ? [{ value: "user", label: t("workspaceSettings.personal") }] : []), ...(scope === "workspace_private" ? [{ value: "workspace", label: t("workspaceSettings.sharedGit") }] : [])]} onChange={value => setCredentialSource(value as typeof credentialSource)} /></PageFormField>
          {gitServices.isError && <p role="alert" className="text-xs text-destructive">{t("skill.skillCreateDialog.unableToLoadGitServicesTryAgainLater")}</p>}
          {!gitServices.isLoading && !gitServices.isError && !gitServices.data?.some((item) => item.enabled) && <p className="text-xs text-muted-foreground">{t("skill.skillCreateDialog.noGitServicesAvailableConfigureOneInPlatformAdministration")}</p>}
          <label className="grid gap-2 text-xs">{t("skill.skillCreateDialog.discoveryDirectory")}<Input disabled={pending} aria-label={t("skill.skillCreateDialog.discoveryDirectory")} value={git.discoveryRoot} onChange={(event) => setGit({ ...git, discoveryRoot: event.target.value })} placeholder="skills" /><span className="text-muted-foreground">{t("skill.skillCreateDialog.relativeDirectoryWithinTheRepositorySuchAsSkillsOr")}</span></label>
          <DisclosureRoot>
            <DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm">{t("skill.skillCreateDialog.includeAndExcludePaths")}</Button></DisclosureTrigger>
            <DisclosureContent className="mt-3 grid gap-4">
              <label className="grid gap-2 text-xs">{t("skill.skillCreateDialog.includePathsOnePerLine")}<Textarea disabled={pending} aria-label={t("skill.skillCreateDialog.includePaths")} value={git.includePaths} onChange={(event) => setGit({ ...git, includePaths: event.target.value })} placeholder="skills/review" /></label>
              <label className="grid gap-2 text-xs">{t("skill.skillCreateDialog.excludePatternsOnePerLine")}<Textarea disabled={pending} aria-label={t("skill.skillCreateDialog.excludePatterns")} value={git.excludePatterns} onChange={(event) => setGit({ ...git, excludePatterns: event.target.value })} placeholder="archive/**" /></label>
            </DisclosureContent>
          </DisclosureRoot>
        </TabsContent>
      </Tabs>
      {Boolean(notice) && <p role="alert" className="mt-4 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs">{formatError(notice)}</p>}
    </form>
  </Dialog>;
}

function lines(value: string) { return value.split("\n").map((item) => item.trim()).filter(Boolean); }

function resolveZipPublishCandidates(explicitVersion?: string): string[] {
  if (explicitVersion) return [explicitVersion];
  return Array.from({ length: 20 }, (_, index) => `1.0.${index}`);
}
