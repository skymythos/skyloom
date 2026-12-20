import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useIsMutating } from "@tanstack/react-query";
import { Plus, X } from "lucide-react";
import type { ChatRepositoryBinding } from "../lib/types";
import { useGitCatalog, type GitBindingDraft, type GitRepositoryDraft } from "../lib/use-git-catalog";
import { ConnectorStatusLabel } from "../pages/connector-presentation";
import { createRequestId } from "../lib/request-id";
import { ConnectorOAuthProvider } from "../pages/connector-oauth";
import { ConnectorDraftProvider, connectorDraftKey, useConnectorDrafts } from "../pages/connector-drafts";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";
import { GitConnectorSelect, type GitConnectorEntry } from "./git-connector-select";
import { GitRepositoryInput } from "./git-repository-input";
import { normalizeGitRepository } from "./git-repository-validation";
import { RepositoryDirectoryField } from "./repository-directory-field";
import { repositoryDirectory, repositoryDirectoryError } from "./repository-directory";

export { useGitCatalog, type GitBindingDraft, type GitRepositoryDraft };
const LazyConnectorCredentialDialog = lazy(() =>
  import("../pages/connector-credential-dialog").then((module) => ({ default: module.ConnectorCredentialDialog })),
);
type Props = { workspaceId: string; userId: string; value: GitRepositoryDraft[]; onChange: (next: GitRepositoryDraft[]) => void; disabled?: boolean; onValidityChange?: (valid: boolean) => void; entries?: GitConnectorEntry[]; errors?: Record<string, string> };

/** 仓库草稿完全由父表单拥有；本组件只维护短暂浮层与非持久化凭据。 */
export function GitRepositoriesEditor(props: Props) {
  return <ConnectorDraftProvider key={`${props.userId}:${props.workspaceId}`} scope={`git-repositories:${props.userId}:${props.workspaceId}`}><ConnectorOAuthProvider><RepositoriesEditor {...props} /></ConnectorOAuthProvider></ConnectorDraftProvider>;
}

function RepositoriesEditor({ workspaceId, userId, value, onChange, disabled, onValidityChange, entries: supplied, errors }: Props) {
  const { t } = useI18n();
  const catalog = useGitCatalog(workspaceId, userId, supplied);
  const duplicateIds = duplicateRepositories(value, catalog.entries);
  const available = catalog.entries.filter(entry => entry.status === "connected");
  const [configuration, setConfiguration] = useState<GitConnectorEntry | null>(null);
  const configurationTrigger = useRef<HTMLButtonElement>(null);
  const valid = value.every(row => {
    const entry = catalog.entries.find(item => item.site.id === row.connectorId);
    return entry?.status === "connected" && Boolean(normalizeGitRepository(entry.site, row.repository)) && !repositoryDirectoryError(row.directoryName ?? repositoryDirectory(row.repository.trim()), t) && !duplicateIds.has(row.id) && !errors?.[row.id];
  });
  useEffect(() => onValidityChange?.(valid), [valid, onValidityChange]);
  const update = (id: string, patch: Partial<GitRepositoryDraft>) => onChange(value.map(row => row.id === id ? { ...row, ...patch } : row));
  return <section aria-label={t("gitRepositories.title")} className="grid min-w-0 gap-4">
    <div className="flex items-center justify-between gap-3"><h3 className="text-xs font-medium">{t("gitRepositories.title")}</h3><Button type="button" size="sm" variant="outline" disabled={disabled || catalog.loading || !available.length} onClick={() => onChange([...value, { id: createRequestId(), connectorId: available[0]!.site.id, repository: "" }])}><Plus className="size-3.5" />{t("gitRepositories.add")}</Button></div>
    {catalog.loading && <p role="status" className="text-xs text-muted-foreground">{t("gitRepositories.catalogLoading")}</p>}
    {catalog.failed && <div role="alert" className="flex items-center gap-2 text-xs text-destructive">{t("gitRepositories.catalogFailed")}<Button type="button" size="sm" variant="link" onClick={catalog.retry}>{t("common.retry")}</Button></div>}
    {!catalog.loading && !catalog.failed && !catalog.entries.length && <p className="text-xs text-muted-foreground">{t("gitRepositories.noConnectors")}</p>}
    {value.map((row, index) => <RepositoryRow key={row.id} row={row} workspaceId={workspaceId} index={index + 1} entries={catalog.entries} userId={userId} disabled={disabled} error={errors?.[row.id] || (duplicateIds.has(row.id) ? t("gitRepositories.error.duplicate") : undefined)} onChange={patch => update(row.id, patch)} onRemove={() => onChange(value.filter(item => item.id !== row.id))} />)}
    <div className="flex items-start justify-between gap-3 text-xs text-muted-foreground">
      <div className="min-w-0">{!catalog.loading && !catalog.failed && catalog.entries.length > 0 && (!available.length ? <p>{t("gitRepositories.setupRequired")}</p> : !value.length && <p>{t("gitRepositories.optionalHint")}</p>)}</div>
      <Button ref={configurationTrigger} type="button" size="inline" variant="link" className="shrink-0 text-xs" disabled={disabled || catalog.loading || !catalog.entries.length} onClick={() => setConfiguration(catalog.entries.find(entry => entry.status !== "connected") ?? catalog.entries[0]!)}>{t("gitRepositories.configureConnections")}</Button>
    </div>
    {configuration && <RepositoryCredentialSettings selected={configuration} entries={catalog.entries} userId={userId} workspaceId={workspaceId} fallbackFocusRef={configurationTrigger} onSelect={setConfiguration} onClose={() => setConfiguration(null)} />}
  </section>;
}

function RepositoryRow({ row, workspaceId, index, entries, userId, disabled, error, onChange, onRemove }: { row: GitRepositoryDraft; workspaceId: string; index: number; entries: GitConnectorEntry[]; userId: string; disabled?: boolean; error?: string; onChange: (patch: Partial<GitRepositoryDraft>) => void; onRemove: () => void }) {
  const { t } = useI18n();
  const selected = entries.find(item => item.site.id === row.connectorId);
  const [configuration, setConfiguration] = useState<GitConnectorEntry | null>(null);
  const configure = useRef<HTMLButtonElement>(null);
  const editable = selected && selected.status !== "loading" && selected.status !== "unknown";
  const current = configuration ? entries.find(item => item.id === configuration.id) ?? { ...configuration, status: "unknown" as const } : null;
  return <div className="flex min-w-0 items-start gap-2">
    <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,3fr)_minmax(0,7fr)] gap-3">
      <div className="grid min-w-0 content-start gap-2"><span className="text-xs font-medium">{t("gitRepositories.connector", { index })}</span><GitConnectorSelect ariaLabel={t("gitRepositories.connector", { index })} value={row.connectorId} placeholder={t("gitRepositories.selectConnector")} entries={entries.filter(entry => entry.status === "connected")} disabled={disabled} onChange={connectorId => onChange({ connectorId, repository: "", directoryName: undefined })} />
        {selected && <Button ref={configure} type="button" variant="link" size="inline" className="w-fit text-xs" disabled={disabled || !editable} onClick={() => setConfiguration(selected)}>{t(selected.status === "connected" ? "gitRepositories.manage" : "gitRepositories.configure")}</Button>}
        {selected && selected.status !== "connected" && <p className="text-xs text-muted-foreground">{t(editable ? "gitRepositories.needsCredential" : "gitRepositories.unavailable")}</p>}
      </div>
      <div className="grid min-w-0 content-start gap-3">
        <GitRepositoryInput key={row.connectorId} entry={selected} userId={userId} index={index} value={row.repository} disabled={disabled} onChange={repository => onChange({ repository, directoryName: undefined })} error={error} />
        {selected && normalizeGitRepository(selected.site, row.repository) && <RepositoryDirectoryField index={index} defaultName={repositoryDirectory(row.repository.trim())} value={row.directoryName} disabled={disabled} onChange={directoryName => onChange({ directoryName })} />}
      </div>
    </div>
    <Button type="button" size="icon" variant="ghost" className="mt-6 shrink-0" aria-label={t("gitRepositories.remove", { index })} disabled={disabled} onClick={onRemove}><X className="size-4" /></Button>
    {current && <Suspense fallback={null}><LazyConnectorCredentialDialog layer="nested" entry={current} userId={userId} workspaceId={workspaceId} fallbackFocusRef={configure} onClose={() => setConfiguration(null)} /></Suspense>}
  </div>;
}

function duplicateRepositories(rows: GitRepositoryDraft[], entries: GitConnectorEntry[]) {
  const seen = new Map<string, string>();
  const duplicates = new Set<string>();
  for (const row of rows) {
    const entry = entries.find(item => item.site.id === row.connectorId);
    const repository = entry && normalizeGitRepository(entry.site, row.repository);
    if (!repository) continue;
    const previous = seen.get(repository.key);
    if (previous) { duplicates.add(previous); duplicates.add(row.id); }
    else seen.set(repository.key, row.id);
  }
  return duplicates;
}

/** 历史绑定保留原始身份；当前连接已删除或不可见时显示不可用，不静默删减。 */
export function GitRepositoriesSummary({ workspaceId, userId, bindings }: { workspaceId: string; userId: string; bindings: ChatRepositoryBinding[] }) {
  const { t } = useI18n();
  const catalog = useGitCatalog(workspaceId, userId);
  if (!bindings.length) return null;
  return <ul className="grid min-w-0 gap-3" aria-label={t("gitRepositories.summary")}>{bindings.map((binding, index) => {
    const entry = catalog.entries.find(item => item.site.id === binding.connectorId);
    return <li key={`${binding.connectorId}:${binding.repositoryUrl}:${index}`} className="grid min-w-0 gap-1 text-xs">
      <div className="flex min-w-0 items-center gap-2"><span className="truncate font-medium">{binding.fullName || binding.repositoryUrl}</span><span className="shrink-0 text-muted-foreground">{entry?.name || binding.connectorId}</span>{entry ? <ConnectorStatusLabel status={entry.status} /> : <span className="shrink-0 text-muted-foreground">{t(catalog.loading ? "common.loading" : "gitRepositories.bindingUnavailable")}</span>}</div>
      {binding.fullName && <span className="break-all text-muted-foreground">{binding.repositoryUrl}</span>}
      {binding.directory && <span className="break-all text-muted-foreground">{t("gitRepositories.directory.saved", { name: binding.directory.split("/").at(-1)! })}</span>}
    </li>;
  })}</ul>;
}

function RepositoryCredentialSettings({ selected, entries, userId, workspaceId, fallbackFocusRef, onSelect, onClose }: { selected: GitConnectorEntry; entries: GitConnectorEntry[]; userId: string; workspaceId: string; fallbackFocusRef: React.RefObject<HTMLElement | null>; onSelect: (entry: GitConnectorEntry) => void; onClose: () => void }) {
  const { t } = useI18n();
  const drafts = useConnectorDrafts();
  const pending = useIsMutating({ mutationKey: ["connector-write", drafts.scope] }) > 0;
  const entry = entries.find(item => item.id === selected.id) ?? { ...selected, status: "unknown" as const };
  return <Suspense fallback={null}><LazyConnectorCredentialDialog key={entry.id} layer="nested" entry={entry} userId={userId} workspaceId={workspaceId} fallbackFocusRef={fallbackFocusRef} onClose={onClose} selector={<div className="grid gap-2"><span className="text-xs font-medium">{t("gitRepositories.selectConnector")}</span><GitConnectorSelect ariaLabel={t("gitRepositories.selectConnector")} value={entry.site.id} placeholder={t("gitRepositories.selectConnector")} entries={entries} disabled={pending} onChange={id => {
    const next = entries.find(item => item.site.id === id);
    if (!pending && next) { drafts.discard(connectorDraftKey(entry.kind, entry.id)); onSelect(next); }
  }} /></div>} /></Suspense>;
}
