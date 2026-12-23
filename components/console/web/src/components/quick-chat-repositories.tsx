import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useQueries } from "@tanstack/react-query";
import { GitBranch } from "lucide-react";
import { listGitRepositories } from "../lib/http-api";
import { LocalizedError } from "../lib/i18n-errors";
import { createRequestId } from "../lib/request-id";
import type { ChatLocalDirectoryBinding, ChatRepositoryBinding } from "../lib/types";
import { useGitCatalog, type GitRepositoryDraft } from "../lib/use-git-catalog";
import type { GitConnectorEntry } from "./git-connector-select";
import { normalizeGitRepository } from "./git-repository-validation";
import { LocalDirectoryBindingsPicker } from "./local-directory-bindings-picker";
import { repositoryDirectory, repositoryDirectoryIssue } from "./repository-directory";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { PopoverTrigger, SelectionPopover, SelectionPopoverContent } from "./ui/popover";

const LazyGitRepositoriesEditor = lazy(() =>
  import("./git-repositories-editor").then((module) => ({ default: module.GitRepositoriesEditor })),
);

type Props = {
  workspaceId: string;
  userId: string;
  value: GitRepositoryDraft[];
  onChange: (next: GitRepositoryDraft[]) => void;
  localDirectories?: ChatLocalDirectoryBinding[];
  onLocalDirectoriesChange?: (next: ChatLocalDirectoryBinding[]) => void;
  disabled?: boolean;
  onValidityChange?: (valid: boolean) => void;
};
type RepositoryOption = { key: string; connectorId: string; repository: string; name: string; connectorName: string };

/** 父组件拥有仓库草稿；身份或工作区切换时重置搜索和临时配置浮层。 */
export function QuickChatRepositories(props: Props) {
  return <RepositoryPicker key={`${props.userId}:${props.workspaceId}`} {...props} />;
}

function useRepositoryOptions(entries: GitConnectorEntry[], userId: string, enabled: boolean) {
  const connected = entries.filter(entry => entry.status === "connected");
  const queries = useQueries({ queries: connected.map(entry => ({
    queryKey: ["git-repositories", userId, entry.site.id, entry.credential?.revision],
    queryFn: () => listGitRepositories(entry.site.id), enabled, retry: false,
  })) });
  const options: RepositoryOption[] = [];
  queries.forEach((query, index) => {
    const entry = connected[index]!;
    for (const item of query.isError ? [] : query.data ?? []) {
      const repository = normalizeGitRepository(entry.site, item.cloneUrl);
      if (!repository || item.connectorId !== entry.site.id) continue;
      const key = `${entry.site.id}:${repository.key}`;
      if (!options.some(option => option.key === key)) options.push({ key, connectorId: entry.site.id, repository: repository.repositoryUrl, name: item.fullName || repository.fullName, connectorName: entry.name });
    }
  });
  return { options, loading: enabled && queries.some(query => query.isPending), failed: queries.some(query => query.isError), retry: () => queries.forEach(query => { void query.refetch(); }) };
}

function repositoriesValid(value: GitRepositoryDraft[], entries: GitConnectorEntry[]) {
  const seen = new Set<string>();
  return value.every(row => {
    const entry = entries.find(item => item.site.id === row.connectorId && item.status === "connected");
    const repository = entry && normalizeGitRepository(entry.site, row.repository);
    if (!repository || repositoryDirectoryIssue(row.directoryName ?? repositoryDirectory(row.repository.trim())) || seen.has(repository.key)) return false;
    seen.add(repository.key);
    return true;
  });
}

function RepositoryPicker({ workspaceId, userId, value, onChange, localDirectories = [], onLocalDirectoriesChange, disabled, onValidityChange }: Props) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [settings, setSettings] = useState(false);
  const catalog = useGitCatalog(workspaceId, userId, undefined, open || settings || value.length > 0);
  const [query, setQuery] = useState("");
  const trigger = useRef<HTMLButtonElement>(null);
  const repositories = useRepositoryOptions(catalog.entries, userId, open && !disabled && !catalog.failed);
  const valid = repositoriesValid(value, catalog.failed ? [] : catalog.entries);
  useEffect(() => onValidityChange?.(valid), [valid, onValidityChange]);
  const visible = repositories.options.filter(item => `${item.name} ${item.connectorName}`.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()));
  const selected = (option: RepositoryOption) => value.filter(row => {
    const entry = catalog.entries.find(item => item.site.id === row.connectorId);
    const repository = entry && normalizeGitRepository(entry.site, row.repository);
    return repository && `${row.connectorId}:${repository.key}` === option.key;
  });
  const toggle = (option: RepositoryOption, checked: boolean) => {
    const ids = new Set(selected(option).map(row => row.id));
    onChange(checked ? [...value.filter(row => !ids.has(row.id)), { id: createRequestId(), connectorId: option.connectorId, repository: option.repository }] : value.filter(row => !ids.has(row.id)));
  };
  const buttonLabel = value.length > 0 && localDirectories.length > 0
    ? t("chat.quickRepositories.selectedMixed", { repos: value.length, local: localDirectories.length })
    : localDirectories.length > 0
      ? t("chat.quickRepositories.selectedLocal", { count: localDirectories.length })
      : t(value.length ? "chat.quickRepositories.selected" : "chat.quickRepositories.link", { count: value.length });
  return <div data-slot="quick-chat-repositories" className="grid min-w-0 gap-2">
    <div className="flex min-w-0 items-center">
      <SelectionPopover open={open && !disabled} onOpenChange={next => { setOpen(next); if (!next) setQuery(""); }}>
        <PopoverTrigger asChild><Button ref={trigger} type="button" size="sm" variant="ghost" disabled={disabled} aria-label={t("chat.quickRepositories.link")} className="h-7 min-h-7 px-2.5 text-xs text-muted-foreground hover:text-foreground"><GitBranch className="size-3.5" />{buttonLabel}</Button></PopoverTrigger>
        <SelectionPopoverContent align="start" aria-label={t("chat.quickRepositories.link")} className="flex w-96 flex-col gap-2 text-xs">
          {onLocalDirectoriesChange && (
            <div className="grid gap-1.5 border-b border-border pb-2">
              <LocalDirectoryBindingsPicker compact value={localDirectories} onChange={onLocalDirectoriesChange} disabled={disabled} />
              <p className="text-xs leading-5 text-muted-foreground">{t("chat.quickRepositories.localDefaultHint")}</p>
            </div>
          )}
          <Input aria-label={t("chat.quickRepositories.search")} placeholder={t("chat.quickRepositories.search")} value={query} onChange={event => setQuery(event.target.value)} />
          <RepositoryOptions options={visible} selected={option => selected(option).length > 0} onToggle={toggle} disabled={disabled || catalog.failed || catalog.loading} />
          {(catalog.loading || repositories.loading) && <p role="status" className="px-2 py-3 text-muted-foreground">{t("gitRepositories.loading")}</p>}
          {catalog.failed && <div role="alert" className="flex items-center gap-2 text-destructive">{t("gitRepositories.catalogFailed")}<Button type="button" size="sm" variant="link" onClick={catalog.retry}>{t("common.retry")}</Button></div>}
          {!catalog.failed && repositories.failed && <div role="alert" className="grid gap-1 text-destructive">{t("chat.quickRepositories.failed")}<Button type="button" size="sm" variant="link" className="w-fit" onClick={repositories.retry}>{t("common.retry")}</Button></div>}
          {!catalog.loading && !repositories.loading && !catalog.failed && !repositories.failed && visible.length === 0 && <p role="status" className="px-2 py-3 text-muted-foreground">{t(query.trim() ? "chat.quickRepositories.noMatches" : "chat.quickRepositories.empty")}</p>}
          <div className="flex shrink-0 items-center justify-between gap-2 border-t border-border pt-2">
            <Button type="button" size="sm" variant="ghost" disabled={disabled} onClick={() => { onChange([]); onLocalDirectoriesChange?.([]); }}>{t("chat.quickRepositories.clear")}</Button>
            <Button type="button" size="sm" variant="ghost" onClick={() => { setOpen(false); setQuery(""); setSettings(true); }}>{t("chat.quickRepositories.more")}</Button>
          </div>
        </SelectionPopoverContent>
      </SelectionPopover>

    </div>
    {value.length > 0 && !valid && <p role="alert" className="text-xs text-destructive">{t("chat.quickRepositories.invalid")}</p>}
    <Dialog open={settings && !disabled} title={t("chat.quickRepositories.settings")} className="w-3xl" fallbackFocusRef={trigger} onClose={() => setSettings(false)} footer={<Button type="button" onClick={() => setSettings(false)}>{t("common.doneSelecting")}</Button>}>
      {settings && !disabled && (
        <Suspense fallback={null}>
          <LazyGitRepositoriesEditor workspaceId={workspaceId} userId={userId} value={value} onChange={onChange} disabled={disabled} />
        </Suspense>
      )}
    </Dialog>
  </div>;
}

function RepositoryOptions({ options, selected, onToggle, disabled }: { options: RepositoryOption[]; selected: (option: RepositoryOption) => boolean; onToggle: (option: RepositoryOption, checked: boolean) => void; disabled?: boolean }) {
  const { t } = useI18n();
  return <div role="group" aria-label={t("chat.quickRepositories.link")} className="grid min-h-0 gap-1 overflow-y-auto overscroll-contain">{options.map(option => <label key={option.key} className="flex min-w-0 cursor-pointer items-start gap-2 rounded-lg p-2 hover:bg-muted"><Checkbox checked={selected(option)} disabled={disabled} onCheckedChange={checked => onToggle(option, checked === true)} /><span className="grid min-w-0 gap-1"><span className="break-words [overflow-wrap:anywhere]">{option.name}</span><span className="text-muted-foreground">{option.connectorName}</span></span></label>)}</div>;
}

/** 提交前还须使用 onValidityChange 检查当前授权与治理状态；服务端验证最终访问权限。 */
export function quickChatRepositoryBindings(rows: GitRepositoryDraft[]): ChatRepositoryBinding[] {
  return rows.map(row => {
    if (!row.connectorId.trim() || !row.repository.trim()) throw new LocalizedError("gitRepositories.error.required");
    const issue = repositoryDirectoryIssue(row.directoryName ?? repositoryDirectory(row.repository.trim()));
    if (issue) throw new LocalizedError(issue);
    return { connectorId: row.connectorId, repositoryUrl: row.repository.trim(), ...(row.directoryName !== undefined ? { directoryName: row.directoryName } : {}) };
  });
}
