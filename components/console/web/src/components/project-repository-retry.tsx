import { LocalizedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { PencilLine } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { startProjectRepositoryClone } from "../api/chat-project-repositories";
import { getUserGitCredentials, listGitConnectors, type RepositoryCloneJob } from "../lib/http-api";
import { useClientDraftScope } from "../lib/client-draft-scope";
import { acceptProjectRepositoryClone } from "./project-repository-clone-cache";
import { repositoryURLValidation } from "./session-repository-clone-dialog";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { Button } from "./ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { repositoryDirectoryError } from "./repository-directory";

type Props = {
  workspaceId: string;
  projectId: string;
  environmentKey: string;
  job: RepositoryCloneJob;
  existingDirectories: string[];
  disabled: boolean;
  onBusyChange: (busy: boolean) => void;
};

/** 失败任务只作为编辑来源；新克隆使用新命令身份，未知提交结果的重试保留同一身份。 */
export function ProjectRepositoryRetry({ workspaceId, projectId, environmentKey, job, existingDirectories, disabled, onBusyChange }: Props) { const { t, formatError } = useI18n();
  const client = useQueryClient();
  const scope = useClientDraftScope(workspaceId);
  const command = useProjectCommandIdentity();
  const fieldId = useId();
  const [open, setOpen] = useState(false);
  const [url, setURL] = useState(job.retryInput?.url ?? "");
  const [directory, setDirectory] = useState(job.retryInput?.directory ?? job.path.replace(/^repositories\//, ""));
  const [branch, setBranch] = useState(job.retryInput?.branch ?? "");
  const [connectorId, setConnectorId] = useState(job.retryInput?.connectorId ?? "");
  const [pending, setPending] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const [error, setError] = useState<unknown>("");
  const [unconfirmedFingerprint, setUnconfirmedFingerprint] = useState<string>();
  const busyRef = useRef(false);
  const busyCallback = useRef(onBusyChange);
  busyCallback.current = onBusyChange;
  const urlRef = useRef<HTMLInputElement>(null);
  const connectors = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors, enabled: open && scope.isActive, retry: false });
  const credentials = useQuery({ queryKey: ["user", scope.userId, "git-credentials"], queryFn: () => getUserGitCredentials(), enabled: open && scope.isActive, retry: false });
  const authorized = (connectors.data ?? []).filter((item) => item.enabled && credentials.data?.some((credential) => credential.connectorId === item.id && credential.configured));
  const missingConnector = Boolean(connectorId && !authorized.some((item) => item.id === connectorId));
  const urlError = url.trim() ? repositoryURLValidation(url.trim(), t) : t("catalog.projectRepositoryRetry.enterARepositoryUrl");
  const payload = { workspaceId, projectId, url: url.trim(), directory, ...(branch.trim() ? { branch: branch.trim() } : {}), ...(connectorId ? { connectorId } : {}) };
  const fingerprint = JSON.stringify([scope.userId, scope.getSnapshot(), environmentKey, payload]);
  // 回执丢失后目录可能已创建；仅原请求允许取回幂等结果，不豁免新参数的目录冲突。
  const sameUnconfirmedRequest = unconfirmedFingerprint === fingerprint;
  const directoryError = repositoryDirectoryError(directory, t, true) || (existingDirectories.includes(directory) && !sameUnconfirmedRequest ? t("catalog.projectRepositoryRetry.thisDirectoryAlreadyExistsInTheProjectChooseAnother") : "");
  const busy = disabled || pending || !scope.isActive;
  useEffect(() => { if (open) urlRef.current?.focus(); }, [open]);
  useEffect(() => () => { if (busyRef.current) { busyRef.current = false; busyCallback.current(false); } }, []);

  const submit = async () => {
    if (busyRef.current || busy || submitted || urlError || directoryError || missingConnector) return;
    const isCurrent = scope.capture();
    if (!isCurrent()) return;
    busyRef.current = true; setPending(true); onBusyChange(true); setError("");
    try {
      const accepted = await startProjectRepositoryClone({ ...payload, requestId: command.key("retry-clone", payload) }, environmentKey);
      if (!await acceptProjectRepositoryClone(client, workspaceId, environmentKey, projectId, accepted, isCurrent) || !isCurrent()) return;
      setUnconfirmedFingerprint(undefined);
      setSubmitted(true); setOpen(false);
    } catch (failure) {
      if (!isCurrent()) return;
      const code = typeof failure === "object" && failure !== null && "code" in failure ? String(failure.code) : undefined;
      setUnconfirmedFingerprint(code ? undefined : fingerprint);
      setError(code ? failure : new LocalizedError("catalog.projectRepositoryRetry.theSubmissionResultIsUnconfirmedResubmittingWillReuseThe"));
    } finally {
      busyRef.current = false;
      if (isCurrent()) {
        setPending(false); onBusyChange(false);
        void client.invalidateQueries({ queryKey: ["project-repository-clones", workspaceId, environmentKey, projectId] });
        void client.invalidateQueries({ queryKey: ["project-repositories", workspaceId, environmentKey, projectId] });
      }
    }
  };

  return <DisclosureRoot open={open} onOpenChange={setOpen} disabled={busy || submitted} className="@container/repository-retry mt-2 min-w-0">
    {submitted ? <p role="status" className="text-xs text-muted-foreground">{t("catalog.projectRepositoryRetry.retrySubmittedCheckTheLatestCloneTask")}</p> : <div className="flex justify-start"><DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm" aria-label={`${open ? t("catalog.projectRepositoryRetry.collapseEditor") : t("catalog.projectRepositoryRetry.editAndRetry")} ${job.path}`} disabled={busy}><PencilLine className="size-3.5" aria-hidden />{open ? t("catalog.projectRepositoryRetry.collapseEditor") : t("catalog.projectRepositoryRetry.editAndRetry")}</Button></DisclosureTrigger></div>}
    <DisclosureContent className="pt-2">
      <form aria-label={t("catalog.projectRepositoryRetry.retry", { value0: job.path })} aria-busy={pending || undefined} className="grid min-w-0 gap-3" onSubmit={(event) => { event.preventDefault(); void submit(); }}>
        {!job.retryInput && <p className="text-xs text-muted-foreground">{t("catalog.projectRepositoryRetry.theOriginalCloneParametersAreUnavailableEnterARepository")}</p>}
        <div className="grid min-w-0 gap-3 @lg/repository-retry:grid-cols-2">
          <label className="grid min-w-0 gap-1 text-xs">{t("catalog.projectRepositoryRetry.gitConnection")}<SelectControl ariaLabel={t("catalog.projectRepositoryRetry.retryGitConnection")} placeholder={t("catalog.projectRepositoryRetry.selectGitAuthorization")} value={connectorId || "automatic"} options={[
            { value: "automatic", label: t("catalog.projectRepositoryRetry.matchAuthorizationAutomaticallyDevelopmentMachineSsh") },
            ...authorized.map((item) => ({ value: item.id, label: item.name })),
            ...(missingConnector ? [{ value: connectorId, label: t("catalog.projectRepositoryRetry.currentlyUnavailable", { value0: connectorId }), disabled: true }] : []),
          ]} disabled={busy} onChange={(value) => { setConnectorId(value === "automatic" ? "" : value); setError(""); }} /></label>
          <label htmlFor={`${fieldId}-url`} className="grid min-w-0 gap-1 text-xs">{t("catalog.projectRepositoryRetry.repositoryUrl")}<Input id={`${fieldId}-url`} name="url" ref={urlRef} value={url} disabled={busy} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} aria-invalid={Boolean(urlError) || undefined} aria-describedby={urlError ? `${fieldId}-url-error` : undefined} onChange={(event) => { setURL(event.target.value); setError(""); }} /></label>
          <label htmlFor={`${fieldId}-directory`} className="grid min-w-0 gap-1 text-xs">{t("catalog.projectRepositoryRetry.directoryName")}<Input id={`${fieldId}-directory`} name="directory" value={directory} disabled={busy} autoCapitalize="none" autoCorrect="off" spellCheck={false} aria-invalid={Boolean(directoryError) || undefined} aria-describedby={directoryError ? `${fieldId}-directory-error` : undefined} onChange={(event) => { setDirectory(event.target.value); setError(""); }} /></label>
          <label htmlFor={`${fieldId}-branch`} className="grid min-w-0 gap-1 text-xs">{t("catalog.projectRepositoryRetry.branchOptional")}<Input id={`${fieldId}-branch`} name="branch" value={branch} disabled={busy} autoCapitalize="none" autoCorrect="off" spellCheck={false} placeholder={t("catalog.projectRepositoryRetry.repositoryDefaultBranch")} onChange={(event) => { setBranch(event.target.value); setError(""); }} /></label>
        </div>
        {urlError && <p id={`${fieldId}-url-error`} role="alert" className="text-xs text-destructive">{urlError}</p>}
        {connectors.isError || credentials.isError ? <div role="alert" className="text-xs text-destructive">{t("catalog.projectRepositoryRetry.unableToLoadGitConnectionsOrPersonalAuthorization")}<Button type="button" variant="ghost" size="sm" onClick={() => { void connectors.refetch(); void credentials.refetch(); }}>{t("catalog.projectRepositoryRetry.retryLoadingAuthorization")}</Button></div> : missingConnector && <p role="alert" className="text-xs text-destructive">{t("catalog.projectRepositoryRetry.theOriginalGitConnectionIsUnavailableOrNoLonger")}</p>}
        {directoryError && <p id={`${fieldId}-directory-error`} role="alert" className="text-xs text-destructive">{directoryError}</p>}
        {Boolean(error) && <p role="alert" className="text-xs text-destructive">{formatError(error)}</p>}
        <div className="grid min-w-0 gap-3 @lg/repository-retry:grid-cols-[minmax(0,1fr)_auto] @lg/repository-retry:items-center"><p className="min-w-0 text-xs text-muted-foreground">{t("catalog.projectRepositoryRetry.retryingKeepsTheFailureRecordAndDoesNotOverwrite")}</p><Button type="submit" className="justify-self-end" disabled={busy || Boolean(urlError || directoryError) || missingConnector}>{pending ? t("catalog.projectRepositoryRetry.submitting") : t("catalog.projectRepositoryRetry.cloneAgain")}</Button></div>
      </form>
    </DisclosureContent>
  </DisclosureRoot>;
}
