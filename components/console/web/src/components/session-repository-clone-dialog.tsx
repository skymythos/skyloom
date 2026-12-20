import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { createRequestId } from "../lib/request-id";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, GitBranch, LoaderCircle } from "lucide-react";
import { useId, useRef, useState } from "react";
import { getUserGitCredentials, listGitConnectors, listGitRepositories, startChatSessionRepositoryClone } from "../lib/http-api";
import type { RepositoryCloneJob } from "../lib/http-api";
import { cloneErrorMessage } from "./session-repository-clone-errors";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { Button } from "./ui/button";
import { ComboboxControl } from "./ui/combobox";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { RepositoryDirectoryField } from "./repository-directory-field";
import { repositoryDirectory, repositoryDirectoryError } from "./repository-directory";
export { repositoryDirectory } from "./repository-directory";

interface Props {
  workspaceId: string;
  conversationId: string;
  retryInput?: RepositoryCloneJob["retryInput"];
  repositoryScope?: "project" | "conversation";
  onClose: () => void;
  onStarted: (job: RepositoryCloneJob) => void;
}

export function SessionRepositoryCloneDialog({ workspaceId, conversationId, retryInput, repositoryScope = "conversation", onClose, onStarted }: Props) {
  const { t } = useI18n();
  const id = useId();
  const client = useQueryClient();
  const initial = readRetryInput(retryInput);
  const [mode, setMode] = useState(initial ? "url" : "catalog");
  const [connectorId, setConnectorId] = useState(initial?.connectorId ?? "");
  const [repositoryUrl, setRepositoryUrl] = useState("");
  const [url, setUrl] = useState(initial?.url ?? "");
  const [branch, setBranch] = useState(initial?.branch ?? "");
  const [directory, setDirectory] = useState<string | undefined>(initial?.directory);
  const [optionsOpen, setOptionsOpen] = useState(Boolean(initial?.branch || initial?.directory && initial.directory !== repositoryDirectory(initial.url)));
  const requestIdRef = useRef<{ fingerprint: string; value: string } | undefined>(undefined);
  const connectors = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors, retry: false });
  const credentials = useQuery({ queryKey: ["user", "git-credentials"], queryFn: () => getUserGitCredentials(), retry: false });
  const catalogAvailable = connectors.isSuccess && credentials.isSuccess;
  const authorized = (connectors.data ?? []).filter((item) => item.enabled && credentials.data?.some((credential) => credential.connectorId === item.id && credential.configured));
  const effectiveConnectorId = connectorId || (authorized.length === 1 ? authorized[0].id : "");
  const selectedConnector = authorized.find((item) => item.id === effectiveConnectorId);
  const repositories = useQuery({ queryKey: ["git-repositories", effectiveConnectorId], queryFn: () => listGitRepositories(effectiveConnectorId), enabled: Boolean(catalogAvailable && selectedConnector), retry: false });
  const repository = repositories.data?.find((item) => item.cloneUrl === repositoryUrl);
  const targetURL = mode === "catalog" ? selectedConnector && repository?.cloneUrl || "" : url.trim();
  const targetDirectory = directory ?? repositoryDirectory(targetURL);
  const urlError = mode === "url" && url.trim() ? repositoryURLValidation(url.trim(), t) : "";
  const directoryError = targetURL ? repositoryDirectoryError(targetDirectory, t, Boolean(initial)) : "";
  const mutation = useMutation({
    mutationFn: (input: { url: string; branch?: string; directory: string; connectorId?: string; requestId: string }) => startChatSessionRepositoryClone({ workspaceId, conversationId, ...input }),
    onSuccess: (job) => {
      void client.invalidateQueries({ queryKey: ["chat-session-repository-clones", workspaceId, conversationId] });
      onStarted(job);
      onClose();
    },
  });
  const busy = mutation.isPending;
  const ready = Boolean(targetURL && targetDirectory && !urlError && !directoryError && (mode === "url" || catalogAvailable && repositories.isSuccess && selectedConnector && repository));
  const resetResult = () => { requestIdRef.current = undefined; mutation.reset(); };
  const failure = cloneError(mutation.error, t);
  const optionsNeedAttention = Boolean(mutation.isError && ["chat.repository_clone_existing", "chat.repository_clone_invalid"].includes(String((mutation.error as { code?: string })?.code)));
  const credentialLink = <a className="text-xs font-medium text-foreground underline underline-offset-4" href={`/w/${encodeURIComponent(workspaceId)}/connectors`}>{t("chat.sessionRepositoryCloneDialog.configurePersonalGitAuthorization")}</a>;

  const submit = () => {
    const credentialConnectorId = mode === "catalog" ? effectiveConnectorId : initial?.connectorId;
    const input = { url: targetURL, ...(credentialConnectorId ? { connectorId: credentialConnectorId } : {}), ...(branch.trim() ? { branch: branch.trim() } : {}), directory: targetDirectory };
    const fingerprint = JSON.stringify(input);
    if (!requestIdRef.current || requestIdRef.current.fingerprint !== fingerprint) requestIdRef.current = { fingerprint, value: createRequestId() };
    mutation.mutate({ ...input, requestId: requestIdRef.current.value });
  };

  return <Dialog layer="nested" open title={t("chat.sessionRepositoryCloneDialog.addRepository")} onClose={onClose} busy={busy} initialFocusSelector='[data-slot="tabs-trigger"][data-state="active"]' footer={<><Button variant="ghost" type="button" onClick={onClose}>{t("chat.sessionRepositoryCloneDialog.cancel")}</Button><Button type="submit" form={`${id}-form`} disabled={busy || !ready}>{busy ? <LoaderCircle size={14} className="animate-spin motion-reduce:animate-none" /> : <GitBranch size={14} />}{busy ? t("chat.sessionRepositoryCloneDialog.submitting") : t("chat.sessionRepositoryCloneDialog.startCloning")}</Button></>}>
    <form id={`${id}-form`} className="flex min-w-0 flex-col gap-5" onSubmit={(event) => { event.preventDefault(); if (ready && !busy) submit(); }}>
      <p className="m-0 text-xs leading-5 text-muted-foreground">{t(repositoryScope === "project" ? "chat.sessionRepositoryCloneDialog.projectScope" : "chat.sessionRepositoryCloneDialog.cloneToTheCodeDirectoryOfThe")}</p>
      <Tabs value={mode} onValueChange={(value) => { setMode(value); resetResult(); }}>
        <TabsList variant="underline" aria-label={t("chat.sessionRepositoryCloneDialog.cloneMode")}><TabsTrigger variant="underline" value="catalog" disabled={busy}>{t("chat.sessionRepositoryCloneDialog.selectRepository")}</TabsTrigger><TabsTrigger variant="underline" value="url" disabled={busy}>{t("chat.sessionRepositoryCloneDialog.enterURL")}</TabsTrigger></TabsList>
        <TabsContent value="catalog" className="mt-4 space-y-4">
          {connectors.isPending || credentials.isPending ? <p role="status" className="text-xs text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.loadingPersonalGitConnection")}</p> : connectors.isError || credentials.isError ? <div className="space-y-2"><p role="alert" className="text-xs text-destructive">{t("chat.sessionRepositoryCloneDialog.unableToReadGitConnectionOrPersonal")}</p><Button type="button" variant="outline" size="sm" onClick={() => { void connectors.refetch(); void credentials.refetch(); }}>{t("chat.sessionRepositoryCloneDialog.retryReadConnection")}</Button></div> : authorized.length === 0 && <div className="space-y-2"><p className="text-xs leading-5 text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.thereAreNoAuthorizedGitConnectionsYet")}</p>{credentialLink}</div>}
          <div className="space-y-2"><span className="text-xs font-medium">{t("chat.sessionRepositoryCloneDialog.gitConnection")}</span><SelectControl ariaLabel={t("chat.sessionRepositoryCloneDialog.gitConnection")} value={selectedConnector ? effectiveConnectorId : ""} placeholder={t("chat.sessionRepositoryCloneDialog.selectAnAuthorizedConnection")} options={authorized.map((item) => ({ value: item.id, label: item.name }))} disabled={busy || !catalogAvailable || authorized.length === 0} onChange={(value) => { setConnectorId(value); setRepositoryUrl(""); setBranch(""); setDirectory(undefined); resetResult(); }} /></div>
          <div className="space-y-2"><span className="text-xs font-medium">{t("chat.sessionRepositoryCloneDialog.codeRepository")}</span><ComboboxControl ariaLabel={t("chat.sessionRepositoryCloneDialog.codeRepository")} value={repositoryUrl} placeholder={!selectedConnector ? t("chat.sessionRepositoryCloneDialog.selectConnectionFirst") : repositories.isPending ? t("chat.sessionRepositoryCloneDialog.loadingRepository") : t("chat.sessionRepositoryCloneDialog.searchAndSelectARepository")} searchPlaceholder={t("chat.sessionRepositoryCloneDialog.searchRepositoryName")} emptyText={t("chat.sessionRepositoryCloneDialog.noMatchingRepository")} options={(repositories.data ?? []).map((item) => ({ value: item.cloneUrl, label: item.fullName }))} disabled={busy || !catalogAvailable || !selectedConnector || repositories.isPending || repositories.isError} onChange={(value) => { setConnectorId(effectiveConnectorId); setRepositoryUrl(value); setBranch(""); setDirectory(undefined); resetResult(); }} />
            {selectedConnector && repositories.isError && <div className="space-y-2"><p role="alert" className="text-xs text-destructive">{t("chat.sessionRepositoryCloneDialog.failedToReadTheRepositoryListPlease")}</p><Button type="button" variant="outline" size="sm" onClick={() => void repositories.refetch()}>{t("chat.sessionRepositoryCloneDialog.retryLoadingRepositories")}</Button></div>}
            {selectedConnector && repositories.isSuccess && repositories.data.length === 0 && <p className="text-xs text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.thisConnectionDidNotReturnAnAccessible")}</p>}
          </div>
        </TabsContent>
        <TabsContent value="url" className="mt-4 space-y-2">
          {initial?.connectorId && <p className="text-xs text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.retryConnector", { name: connectors.data?.find(item => item.id === initial.connectorId)?.name ?? initial.connectorId })}</p>}
          <label className="text-xs font-medium" htmlFor={`${id}-url`}>{t("chat.sessionRepositoryCloneDialog.gitURL")}</label>
          <Input id={`${id}-url`} value={url} disabled={busy} autoComplete="off" spellCheck={false} placeholder={t("chat.sessionRepositoryCloneDialog.httpsGithubComOrgRepoGit")} aria-invalid={Boolean(urlError)} aria-describedby={`${id}-url-help`} onChange={(event) => { setUrl(event.target.value); resetResult(); }} />
          <p id={`${id}-url-help`} className="text-xs leading-5 text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.supportsHTTPSSshAndGitHost")}</p>
          {urlError && <p role="alert" className="text-xs text-destructive">{urlError}</p>}
        </TabsContent>
      </Tabs>
      {targetURL && <RepositoryDirectoryField defaultName={repositoryDirectory(targetURL)} value={directory} onChange={value => { setDirectory(value); resetResult(); }} disabled={busy} allowNested={Boolean(initial)} inputLabel={t("chat.sessionRepositoryCloneDialog.directoryNameOptional")} />}
      <DisclosureRoot asChild open={optionsOpen || optionsNeedAttention} onOpenChange={setOptionsOpen}>
        <section className="group min-w-0 border-t border-border pt-5">
          <DisclosureTrigger asChild><Button type="button" variant="ghost" className="w-full justify-between px-0 text-left">{t("chat.sessionRepositoryCloneDialog.cloneOptions")}<ChevronDown className="size-4 transition-transform group-data-[state=open]:rotate-180" aria-hidden="true" /></Button></DisclosureTrigger>
          <DisclosureContent className="pt-3">
        <div className="min-w-0 space-y-2"><label className="text-xs font-medium" htmlFor={`${id}-branch`}>{t("chat.sessionRepositoryCloneDialog.branchOptional")}</label><Input id={`${id}-branch`} value={branch} disabled={busy} placeholder={mode === "catalog" && repository?.defaultBranch || t("chat.sessionRepositoryCloneDialog.repositoryDefaultBranch")} autoComplete="off" spellCheck={false} onChange={(event) => { setOptionsOpen(true); setBranch(event.target.value); resetResult(); }} /></div>
          </DisclosureContent>
        </section>
      </DisclosureRoot>
      {targetURL && <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
        <dt className="text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.cloneBranch")}</dt><dd className="m-0 min-w-0 break-all">{branch.trim() || (mode === "catalog" && repository?.defaultBranch) || t("chat.sessionRepositoryCloneDialog.repositoryDefaultBranch")}</dd>
        <dt className="text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.targetDirectory")}</dt><dd className="m-0 min-w-0 break-all font-mono">repositories/{targetDirectory}/</dd>
      </dl>}
      <p className="m-0 text-xs leading-5 text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.ifTheDirectoryWithTheSameName")}</p>
      {busy && <p role="status" className="m-0 text-xs leading-5 text-muted-foreground">{t("chat.sessionRepositoryCloneDialog.theBackgroundTaskIsBeingSubmittedYou")}</p>}
      {mutation.isError && <div className="space-y-2"><p role="alert" className="m-0 text-xs leading-5 text-destructive">{failure}</p>{failure === cloneErrorMessage("chat.repository_clone_authentication", undefined, t) && credentialLink}</div>}
    </form>
  </Dialog>;
}

export function repositoryURLValidation(value: string, t: Translator = fallbackTranslator): string {
  const message = t("chat.sessionRepositoryCloneDialog.pleaseEnterAValidHTTPSOr");
  if (/[\s\x00-\x1f\x7f]/.test(value)) return message;
  if (/^[a-zA-Z0-9._-]+@[a-zA-Z0-9.-]+:[^/?#][^?#]*$/.test(value)) return "";
  try {
    const parsed = new URL(value);
    if (!["http:", "https:", "ssh:"].includes(parsed.protocol) || !parsed.hostname || parsed.password || parsed.search || parsed.hash || parsed.pathname.length < 2 || parsed.protocol !== "ssh:" && parsed.username) return message;
    return "";
  } catch { return message; }
}

function cloneError(error: unknown, t: Translator = fallbackTranslator): string {
  const code = typeof error === "object" && error !== null && "code" in error ? String(error.code) : "";
  if (!code) return t("chat.sessionRepositoryCloneDialog.theSubmissionResultIsNotConfirmedYou");
  return cloneErrorMessage(code, t("chat.sessionRepositoryCloneDialog.failedToCreateACloneTaskPlease"));
}

/** 不完整的旧任务不猜测仓库目标，保持原来的空白填写入口。 */
function readRetryInput(input: unknown): RepositoryCloneJob["retryInput"] {
  if (!input || typeof input !== "object") return undefined;
  const value = input as Record<string, unknown>;
  if (typeof value.url !== "string" || typeof value.directory !== "string" || value.branch !== undefined && typeof value.branch !== "string" || value.connectorId !== undefined && typeof value.connectorId !== "string") return undefined;
  return { url: value.url, directory: value.directory, branch: value.branch as string | undefined, connectorId: value.connectorId as string | undefined };
}
