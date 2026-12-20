import { useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { FolderGit2, Laptop, RefreshCw } from "lucide-react";
import { Checkbox } from "./ui/checkbox";
import { Button } from "./ui/button";
import { LocalConnectorPairDialog } from "./local-connector-pair-dialog";
import { useI18n } from "./use-i18n";
import { getLocalConnectorStatus, localConnectorQueryKey, type LocalConnectorDirectory } from "../lib/local-connector-api";
import type { ChatLocalDirectoryBinding } from "../lib/types";

export function normalizeLocalDirectoryPathKey(path: string): string {
  return path.trim().replaceAll("\\", "/").replace(/\/+$/, "").toLowerCase();
}

function isLocalDirectorySelected(selected: ChatLocalDirectoryBinding[], path: string): boolean {
  const target = normalizeLocalDirectoryPathKey(path);
  return selected.some(item => normalizeLocalDirectoryPathKey(item.path) === target);
}

function toggleLocalDirectoryBinding(
  selected: ChatLocalDirectoryBinding[],
  dir: LocalConnectorDirectory,
  checked: boolean,
): ChatLocalDirectoryBinding[] {
  const key = normalizeLocalDirectoryPathKey(dir.path);
  const filtered = selected.filter(item => normalizeLocalDirectoryPathKey(item.path) !== key);
  if (!checked) return filtered;
  return [...filtered, { id: dir.id, path: dir.path, label: dir.label, branch: dir.branch }];
}

function removeLocalDirectoryBinding(
  selected: ChatLocalDirectoryBinding[],
  path: string,
): ChatLocalDirectoryBinding[] {
  const key = normalizeLocalDirectoryPathKey(path);
  return selected.filter(item => normalizeLocalDirectoryPathKey(item.path) !== key);
}

export function LocalDirectoryBindingsPicker({
  value,
  onChange,
  disabled = false,
  compact = false,
}: {
  value: ChatLocalDirectoryBinding[];
  onChange: (next: ChatLocalDirectoryBinding[]) => void;
  disabled?: boolean;
  compact?: boolean;
}) {
  const { t } = useI18n();
  const baseId = useId();
  const [pairOpen, setPairOpen] = useState(false);
  const statusQuery = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    staleTime: 10_000,
  });

  if (statusQuery.isPending) {
    return <p role="status" className="text-xs leading-5 text-muted-foreground">{t("skybot.localConnector.loadingStatus")}</p>;
  }

  if (statusQuery.isError) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
        <span>{t("skybot.localConnector.loadFailed")}</span>
        <Button type="button" size="sm" variant="outline" disabled={disabled} onClick={() => void statusQuery.refetch()}>
          <RefreshCw className="size-3.5" />
          {t("chat.localDirectories.refresh")}
        </Button>
      </div>
    );
  }

  const status = statusQuery.data;
  if (status.environmentTier === "workstation" && value.length === 0) {
    return null;
  }

  const dispatched = status.dispatchedDirectories ?? [];
  const dispatchedKeys = new Set(dispatched.map(item => normalizeLocalDirectoryPathKey(item.path)));
  const unavailableSaved = value.filter(item => !dispatchedKeys.has(normalizeLocalDirectoryPathKey(item.path)));
  const companion = status.environmentTier !== "workstation";

  return (
    <div className={compact ? "grid gap-2" : "grid gap-2.5 rounded-lg border border-border bg-muted/20 p-3"}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5 text-xs font-medium text-foreground">
          <Laptop className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
          <span className="truncate">{t("chat.localDirectories.title")}</span>
          {companion && (
            <span className="text-muted-foreground">
              · {t(status.online ? "skybot.localConnector.titleOnline" : status.state === "unpaired" ? "skybot.localConnector.titleUnpaired" : "skybot.localConnector.titleOffline")}
            </span>
          )}
        </div>
        {companion && (
          <Button type="button" size="sm" variant="outline" disabled={disabled} onClick={() => setPairOpen(true)}>
            {t("chat.localDirectories.manage")}
          </Button>
        )}
      </div>

      {companion && dispatched.length > 0 ? (
        <div role="group" aria-label={t("chat.localDirectories.title")} className="grid max-h-48 gap-1 overflow-y-auto overscroll-contain">
          {dispatched.map((dir, index) => {
            const checked = isLocalDirectorySelected(value, dir.path);
            const itemId = `${baseId}-dir-${index}`;
            return (
              <div key={dir.id || dir.path} className="flex min-w-0 items-start gap-2 rounded-lg p-2 hover:bg-muted">
                <Checkbox
                  id={itemId}
                  checked={checked}
                  disabled={disabled}
                  onCheckedChange={next => onChange(toggleLocalDirectoryBinding(value, dir, next === true))}
                />
                <label htmlFor={itemId} className="grid min-w-0 flex-1 cursor-pointer gap-0.5 text-xs">
                  <span className="flex min-w-0 items-center gap-1.5 font-medium text-foreground">
                    <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                    <span className="truncate">{dir.label || dir.path}</span>
                    {dir.branch && <span className="shrink-0 text-muted-foreground">({dir.branch})</span>}
                  </span>
                  <span className="truncate font-mono text-muted-foreground">{dir.path}</span>
                </label>
              </div>
            );
          })}
        </div>
      ) : companion ? (
        <p className="text-xs leading-5 text-muted-foreground">{t("chat.localDirectories.empty")}</p>
      ) : null}

      {unavailableSaved.length > 0 && (
        <div className="grid gap-1 border-t border-border pt-2">
          <p role="status" className="text-xs leading-5 text-warning">{t("chat.localDirectories.unavailableSaved")}</p>
          {unavailableSaved.map((item, index) => {
            const staleId = `${baseId}-stale-${index}`;
            return (
              <div key={item.path} className="flex min-w-0 items-start gap-2 rounded-lg p-2 hover:bg-muted">
                <Checkbox
                  id={staleId}
                  checked
                  disabled={disabled}
                  onCheckedChange={() => onChange(removeLocalDirectoryBinding(value, item.path))}
                />
                <label htmlFor={staleId} className="grid min-w-0 flex-1 cursor-pointer gap-0.5 text-xs">
                  <span className="truncate font-medium text-foreground">{item.label || item.path}</span>
                  <span className="truncate font-mono text-muted-foreground">{item.path}</span>
                </label>
              </div>
            );
          })}
        </div>
      )}

      {pairOpen && <LocalConnectorPairDialog open={pairOpen} onClose={() => setPairOpen(false)} />}
    </div>
  );
}
