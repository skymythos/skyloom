import { useI18n } from "./use-i18n";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, LoaderCircle, Plus, Settings2 } from "lucide-react";
import { useCallback, useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { startProjectRepositoryClone } from "../api/chat-project-repositories";
import { getUserGitCredentials, listGitConnectors, listGitRepositories } from "../lib/http-api";
import { createRequestId } from "../lib/request-id";
import { cloneErrorMessage } from "./session-repository-clone-errors";
import { repositoryURLValidation } from "./session-repository-clone-dialog";
import { useRepositoryAddDraft, type RepositoryAddDraft } from "./project-repository-add-draft";
import { acceptProjectRepositoryClone } from "./project-repository-clone-cache";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { Input } from "./ui/input";
import { MultiSelect } from "./ui/multi-select";
import { SelectControl } from "./ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { Textarea } from "./ui/textarea";
import { RepositoryDirectoryField } from "./repository-directory-field";
import { repositoryDirectory, repositoryDirectoryError } from "./repository-directory";

type Props = {
  workspaceId: string;
  projectId: string;
  userId?: string;
  environmentKey: string;
  existingDirectories: string[];
  onBusyChange: (busy: boolean) => void;
  disabled?: boolean;
  resourceKind?: "project" | "repository";
  triggerContainer?: HTMLElement | null;
  actionContainer?: HTMLElement | null;
};

export function ProjectRepositoryAddPanel({ workspaceId, projectId, userId, environmentKey, existingDirectories, onBusyChange, disabled = false, resourceKind = "project", triggerContainer, actionContainer }: Props) {
  const { t } = useI18n();
  const client = useQueryClient();
  const { state, store, ownerId } = useRepositoryAddDraft(workspaceId, userId, projectId, environmentKey);
  const { open, mode, urls, drafts, submitting } = state;
  const busy = disabled || submitting;
  const triggerRef = useRef<HTMLButtonElement>(null);
  const focusURLInput = useRef(false);
  const attachURLInput = useCallback((node: HTMLTextAreaElement | null) => {
    if (node && focusURLInput.current) { node.focus(); focusURLInput.current = false; }
  }, []);
  const returnToTrigger = useRef(false);
  const busyCallback = useRef(onBusyChange);
  busyCallback.current = onBusyChange;
  useEffect(() => { busyCallback.current(submitting); }, [submitting]);
  useEffect(() => () => { busyCallback.current(false); }, []);
  useEffect(() => {
    if (!busy && returnToTrigger.current) { triggerRef.current?.focus(); returnToTrigger.current = false; }
  }, [busy]);

  const connectors = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors, enabled: open, retry: false });
  const credentials = useQuery({ queryKey: ["user", ownerId, "git-credentials"], queryFn: () => getUserGitCredentials(), enabled: open, retry: false });
  const authorized = (connectors.data ?? []).filter(item => item.enabled && credentials.data?.some(credential => credential.connectorId === item.id && credential.configured));
  const connectorId = state.connectorId || (authorized.length === 1 ? authorized[0].id : "");
  const repositories = useQuery({ queryKey: ["git-repositories", ownerId, workspaceId, connectorId], queryFn: () => listGitRepositories(connectorId), enabled: open && authorized.some(item => item.id === connectorId), retry: false });
  const inputURLs = urls.split(/\r?\n/).map(url => url.trim()).filter(Boolean);
  const urlError = inputURLs.some(url => repositoryURLValidation(url, t)) ? t("catalog.projectRepositoryAddPanel.someRepositoryUrlsAreInvalidEnterOneHttpS") : "";
  const selected = drafts.filter(draft => draft.connectorId === connectorId).map(draft => draft.url);
  const clonePayload = (draft: RepositoryAddDraft) => ({ workspaceId, projectId, url: draft.url, directory: draft.directory, ...(draft.branch.trim() ? { branch: draft.branch.trim() } : {}), ...(draft.connectorId ? { connectorId: draft.connectorId } : {}) });
  const errorFor = (draft: RepositoryAddDraft) => {
    const nameError = repositoryDirectoryError(draft.directory, t);
    if (nameError) return nameError;
    if (drafts.some(other => other.id !== draft.id && other.directory === draft.directory)) return t("catalog.projectRepositoryAddPanel.duplicateDirectoryNamesInThisListRenameThem");
    // 丢失回执时目录可能已经由同一请求创建，仍须允许原身份取回受理结果。
    const unresolvedSameRequest = draft.unknownResult && draft.command?.fingerprint === JSON.stringify(clonePayload(draft));
    if (existingDirectories.includes(draft.directory) && !unresolvedSameRequest) return t(resourceKind === "repository" ? "chat.navigation.groupDirectoryExists" : "catalog.projectRepositoryAddPanel.thisDirectoryAlreadyExistsInTheProjectChooseAnother");
    return "";
  };
  const newDraft = (url: string, selectedConnector?: string): RepositoryAddDraft => ({ id: createRequestId(), url, connectorId: selectedConnector, directory: repositoryDirectory(url), branch: "", status: "draft" });
  const change = (id: string, patch: Partial<RepositoryAddDraft>) => store.update(current => ({ ...current, drafts: current.drafts.map(draft => draft.id === id ? { ...draft, ...patch } : draft) }));
  const reconcileURLs = (value: string, current: typeof state) => {
    const valid = new Set(value.split(/\r?\n/).map(url => url.trim()).filter(url => url && !repositoryURLValidation(url, t)));
    const kept = current.drafts.filter(draft => draft.connectorId || valid.has(draft.url));
    const existing = new Set([...kept.map(draft => draft.url), ...current.acceptedURLs]);
    return { ...current, urls: value, drafts: [...kept, ...[...valid].filter(url => !existing.has(url)).map(url => newDraft(url))] };
  };
  const withoutURLs = (value: string, urls: string[]) => {
    const accepted = new Set(urls);
    return value.split(/\r?\n/).filter(line => !accepted.has(line.trim())).join("\n");
  };
  const selectRepositories = (values: string[]) => {
    if (busy) return;
    store.update(current => {
      const selection = new Set(values);
      const kept = current.drafts.filter(draft => draft.connectorId !== connectorId || selection.has(draft.url));
      const existing = new Set([...kept.map(draft => draft.url), ...current.acceptedURLs]);
      return reconcileURLs(current.urls, { ...current, drafts: [...kept, ...[...selection].filter(url => !existing.has(url)).map(url => newDraft(url, connectorId))] });
    });
  };
  const jobsKey = ["project-repository-clones", workspaceId, environmentKey, projectId];
  const submit = async () => {
    if (!store.isCurrent() || store.snapshot().submitting || disabled || urlError || !drafts.length || drafts.some(errorFor)) return;
    store.update(current => ({ ...current, submitting: true }));
    try {
      for (const draft of drafts) {
        if (!store.isCurrent()) break;
        const payload = clonePayload(draft);
        const fingerprint = JSON.stringify(payload);
        const command = draft.command?.fingerprint === fingerprint ? draft.command : { fingerprint, requestId: createRequestId() };
        change(draft.id, { status: "submitting", errorCode: undefined, command });
        try {
          const job = await startProjectRepositoryClone({ ...payload, requestId: command.requestId }, environmentKey);
          if (!store.isCurrent()) break;
          const accepted = await acceptProjectRepositoryClone(client, workspaceId, environmentKey, projectId, job, store.isCurrent);
          if (!accepted || !store.isCurrent()) break;
          store.update(current => {
            const acceptedURLs = [...current.acceptedURLs, draft.url];
            return { ...current, urls: withoutURLs(current.urls, acceptedURLs), drafts: current.drafts.filter(item => item.id !== draft.id), acceptedURLs };
          });
        } catch (error) {
          if (!store.isCurrent()) break;
          const code = typeof error === "object" && error !== null && "code" in error ? String(error.code) : undefined;
          change(draft.id, { status: "error", errorCode: code, unknownResult: !code });
        }
      }
    } finally {
      if (store.isCurrent()) {
        const complete = !store.snapshot().drafts.length && !store.snapshot().urls.trim();
        if (complete) returnToTrigger.current = true;
        store.update(current => ({ ...current, submitting: false, open: complete ? false : current.open }));
        void client.invalidateQueries({ queryKey: jobsKey });
        void client.invalidateQueries({ queryKey: ["project-repositories", workspaceId, environmentKey, projectId] });
      }
    }
  };

  const trigger = <DisclosureTrigger asChild><Button ref={triggerRef} type="button" variant="outline" size="sm" disabled={busy}><Plus className="size-3.5" />{t(open ? "catalog.projectRepositoryAddPanel.collapseAdd" : "catalog.projectRepositoryAddPanel.addRepository")}</Button></DisclosureTrigger>;
  const action = open ? <Button type="button" disabled={busy || Boolean(urlError) || !drafts.length || drafts.some(errorFor)} aria-busy={submitting || undefined} onClick={() => void submit()}>{submitting && <LoaderCircle className="size-3.5 animate-spin motion-reduce:animate-none" />}{submitting ? t("catalog.projectRepositoryAddPanel.submitting") : drafts.length ? t("catalog.projectRepositoryAddPanel.addAndCloneRepositories", { count: drafts.length }) : t("catalog.projectRepositoryAddPanel.addAndClone")}</Button> : null;
  return <DisclosureRoot open={open} onOpenChange={value => { if (!busy) store.update(current => ({ ...current, open: value })); }} disabled={busy} className="min-w-0" aria-busy={submitting || undefined}>
    {triggerContainer ? createPortal(trigger, triggerContainer) : trigger}
    <DisclosureContent className="grid min-w-0 gap-3 pt-3">
      <section aria-label={t("catalog.projectRepositoryAddPanel.addGitRepositoriesInBulk")} className="@container/repository-add grid min-w-0 gap-3 border-t border-border pt-3">
        <h4 className="text-sm font-semibold">{t("catalog.projectRepositoryAddPanel.addRepository")}</h4>
        <p className="text-xs text-muted-foreground">{t("catalog.projectRepositoryAddPanel.addHint")}</p>
        <Tabs value={mode} onValueChange={value => store.update(current => ({ ...current, mode: value as "catalog" | "url" }))}>
          <TabsList aria-label={t("catalog.projectRepositoryAddPanel.repositorySource")}><TabsTrigger value="catalog" disabled={busy}>{t("catalog.projectRepositoryAddPanel.selectRepositories")}</TabsTrigger><TabsTrigger value="url" disabled={busy}>{t("catalog.projectRepositoryAddPanel.enterUrls")}</TabsTrigger></TabsList>
          <TabsContent value="catalog" className="mt-3 grid gap-3">
            {connectors.isPending || credentials.isPending ? <p role="status" className="text-xs">{t("catalog.projectRepositoryAddPanel.loadingPersonalGitConnections")}</p> : connectors.isError || credentials.isError ? <div role="alert" className="text-xs text-destructive">{t("catalog.projectRepositoryAddPanel.unableToLoadGitConnectionsOrPersonalAuthorization")}<Button type="button" variant="ghost" size="sm" onClick={() => { void connectors.refetch(); void credentials.refetch(); }}>{t("catalog.projectRepositoryAddPanel.retryLoadingConnections")}</Button></div> : !authorized.length ? <p className="text-xs text-muted-foreground">{t("catalog.projectRepositoryAddPanel.noAuthorizedGitConnectionsYouCanFirst")}<a className="underline" href={`/w/${encodeURIComponent(workspaceId)}/connectors`}>{t("catalog.projectRepositoryAddPanel.configurePersonalGitAuthorization")}</a>{t("catalog.projectRepositoryAddPanel.orEnterRepositoryUrls")}</p> : <>
              <div className="grid min-w-0 items-start gap-3 @md/repository-add:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]">
                <div className="grid min-w-0 gap-1.5"><span className="text-xs font-medium">{t("catalog.projectRepositoryAddPanel.gitConnection")}</span><SelectControl ariaLabel={t("catalog.projectRepositoryAddPanel.gitConnection")} value={connectorId} placeholder={t("catalog.projectRepositoryAddPanel.selectAnAuthorizedConnection")} options={authorized.map(item => ({ value: item.id, label: item.name }))} disabled={busy} onChange={value => store.update(current => ({ ...current, connectorId: value }))} /></div>
                <div className="grid min-w-0 gap-1.5"><span className="text-xs font-medium">{t("catalog.projectRepositoryAddPanel.codeRepositories")}</span><MultiSelect label={t("catalog.projectRepositoryAddPanel.codeRepositories")} placeholder={repositories.isPending ? t("catalog.projectRepositoryAddPanel.loadingRepositories") : t("catalog.projectRepositoryAddPanel.searchAndSelectMultipleRepositories")} searchable options={(repositories.data ?? []).filter(item => !state.acceptedURLs.includes(item.cloneUrl) && !drafts.some(draft => draft.url === item.cloneUrl && draft.connectorId !== connectorId)).map(item => ({ value: item.cloneUrl, label: item.fullName }))} value={selected} onValueChange={selectRepositories} disabled={busy || !connectorId || repositories.isPending || repositories.isError} />{repositories.isError && <div role="alert" className="text-xs text-destructive">{t("catalog.projectRepositoryAddPanel.unableToLoadTheRepositoryList")}<Button type="button" variant="ghost" size="sm" onClick={() => void repositories.refetch()}>{t("catalog.projectRepositoryAddPanel.retryLoadingRepositories")}</Button></div>}</div>
              </div>
            </>}
          </TabsContent>
          <TabsContent value="url" className="mt-3 grid gap-2"><label className="grid gap-1.5 text-xs font-medium">{t("catalog.projectRepositoryAddPanel.gitRepositoryUrlsOnePerLine")}<Textarea ref={attachURLInput} value={urls} disabled={busy} rows={3} placeholder={"https://github.com/org/frontend.git\ngit@github.com:org/backend.git"} onChange={event => store.update(current => reconcileURLs(event.target.value, current))} /></label></TabsContent>
        </Tabs>
        {urlError && <div role="alert" className="flex items-center gap-2 text-xs text-destructive"><span>{urlError}</span>{mode !== "url" && <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => { focusURLInput.current = true; store.update(current => ({ ...current, mode: "url" })); }}>{t("catalog.projectRepositoryAddPanel.fixURLs")}</Button>}</div>}
        {!!drafts.length && <section aria-label={t("catalog.projectRepositoryAddPanel.repositoriesToAdd")} className="grid min-w-0 gap-3 border-t border-border pt-3">
          <p role="status" className="text-xs text-muted-foreground">{t("catalog.projectRepositoryAddPanel.pendingCount", { count: drafts.length })}</p>
          {drafts.map((draft, index) => {
            const error = errorFor(draft);
            const expanded = Boolean(draft.advanced || error || ["chat.repository_clone_existing", "chat.repository_clone_invalid"].includes(draft.errorCode ?? ""));
            return <div key={draft.id} className="grid min-w-0 gap-2 border-b border-border pb-3 last:border-b-0">
              <div className="flex min-w-0 items-center justify-between gap-2"><p className="min-w-0 break-all text-xs font-medium">{draft.url}</p><Button type="button" variant="ghost" size="sm" disabled={busy} aria-label={t("catalog.projectRepositoryAddPanel.remove", { value0: draft.url })} onClick={() => store.update(current => ({ ...current, urls: withoutURLs(current.urls, [draft.url]), drafts: current.drafts.filter(item => item.id !== draft.id) }))}>{t("catalog.projectRepositoryAddPanel.removeText")}</Button></div>
              {!expanded && <p className="break-all text-xs text-muted-foreground">{t("gitRepositories.directory.default", { name: draft.directory })}{draft.branch ? ` · ${draft.branch}` : ""}</p>}
              <DisclosureRoot open={expanded} onOpenChange={advanced => change(draft.id, { advanced })} disabled={busy}>
                <DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm" disabled={busy} aria-label={t("catalog.projectRepositoryAddPanel.advancedOptionsNamed", { name: draft.url })} className="text-muted-foreground"><Settings2 className="size-3.5" />{t("catalog.projectRepositoryAddPanel.advancedOptions")}<ChevronDown className={expanded ? "size-3.5 rotate-180" : "size-3.5"} /></Button></DisclosureTrigger>
                <DisclosureContent className="@container/repository-options pt-3"><div className="grid min-w-0 gap-3 @lg/repository-options:grid-cols-2"><RepositoryDirectoryField index={index + 1} defaultName={repositoryDirectory(draft.url)} inputLabel={t("catalog.projectRepositoryAddPanel.directoryNameText", { value0: draft.url })} value={draft.rewriteDirectory ? draft.directory : undefined} disabled={busy} error={error} onChange={value => change(draft.id, { directory: value ?? repositoryDirectory(draft.url), rewriteDirectory: value !== undefined, advanced: true, status: "draft", errorCode: undefined, unknownResult: false })} /><label className="grid content-start gap-1 text-xs">{t("catalog.projectRepositoryAddPanel.branchOptional")}<Input aria-label={t("catalog.projectRepositoryAddPanel.branch", { value0: draft.url })} value={draft.branch} placeholder={t("catalog.projectRepositoryAddPanel.repositoryDefaultBranch")} disabled={busy} onChange={event => change(draft.id, { branch: event.target.value, advanced: true, status: "draft", errorCode: undefined, unknownResult: false })} /></label></div></DisclosureContent>
              </DisclosureRoot>
              {draft.status === "submitting" && <p role="status" className="text-xs">{t("catalog.projectRepositoryAddPanel.submitting")}</p>}
              {draft.status === "error" && <p role="alert" className="text-xs text-destructive">{draft.unknownResult ? t("catalog.projectRepositoryAddPanel.theSubmissionResultIsUnconfirmedRetryingWillReuseThe") : cloneErrorMessage(draft.errorCode, t("catalog.projectRepositoryAddPanel.submissionFailedCheckTheInputAndTryAgain"), t)}</p>}
            </div>;
          })}
        </section>}
      </section>
      {!actionContainer && action}
    </DisclosureContent>
    {actionContainer && action && createPortal(action, actionContainer)}
  </DisclosureRoot>;
}
