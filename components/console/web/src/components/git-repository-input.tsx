import { useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CircleHelp } from "lucide-react";
import { listGitRepositories } from "../lib/http-api";
import { useI18n } from "./use-i18n";
import { EditableCombobox } from "./ui/editable-combobox";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./ui/tooltip";
import { Button } from "./ui/button";
import { gitRepositoryValidation } from "./git-repository-validation";
import type { GitConnectorEntry } from "./git-connector-select";

type Props = { entry?: GitConnectorEntry; userId: string; index: number; value: string; onChange: (value: string) => void; disabled?: boolean; error?: string };

/** 仓库搜索与完整 URL 共用输入；正常搜索期间不提前显示格式错误。 */
export function GitRepositoryInput({ entry, userId, index, value, onChange, disabled, error }: Props) {
  const { t } = useI18n();
  const id = useId();
  const [committed, setCommitted] = useState(false);
  const authorized = entry?.status === "connected";
  const validation = entry && committed ? gitRepositoryValidation(entry.site, value) : undefined;
  const message = error || (validation ? t(`gitRepositories.error.${validation}`) : "");
  return <div className="grid min-w-0 content-start gap-2">
    <div className="flex items-center gap-2"><span id={`${id}-label`} className="text-xs font-medium">{t("gitRepositories.repository", { index })}</span>{entry && <RepositoryURLHelp entry={entry} />}</div>
    <GitRepositoryCombobox connectorId={entry?.site.id ?? ""} queryScope={[userId, entry?.credential?.revision]} enabled={authorized} labelledBy={`${id}-label`} ariaLabel={t("gitRepositories.repository", { index })} value={value} placeholder={t("gitRepositories.input")} emptyText={t("gitRepositories.empty")} failedText={t("gitRepositories.failed")} disabled={disabled || !authorized} invalid={Boolean(message)} describedBy={message ? `${id}-error` : undefined} onChange={next => { setCommitted(false); onChange(next); }} onCommit={() => setCommitted(true)} />
    {message && <p id={`${id}-error`} role="alert" className="text-xs text-destructive">{message}</p>}
  </div>;
}

type RepositoryComboboxProps = Omit<React.ComponentProps<typeof EditableCombobox>, "options"> & {
  connectorId: string; queryScope: readonly unknown[]; enabled?: boolean; valueKind?: "cloneUrl" | "fullName"; failedText: string;
};

/** 同一仓库目录与交互：克隆绑定取 URL，事件过滤取完整仓库名；手工输入由所属表单解释。 */
function GitRepositoryCombobox({ connectorId, queryScope, enabled = true, valueKind = "cloneUrl", failedText, ...props }: RepositoryComboboxProps) {
  const { t } = useI18n();
  const id = useId();
  const repositories = useQuery({ queryKey: ["git-repositories", ...queryScope, connectorId], queryFn: () => listGitRepositories(connectorId), enabled: enabled && Boolean(connectorId), retry: false });
  return <>
    <EditableCombobox {...props} placeholder={repositories.isFetching ? t("gitRepositories.loading") : props.placeholder} emptyText={repositories.isFetching ? t("gitRepositories.loading") : props.emptyText} describedBy={[props.describedBy, repositories.isError ? `${id}-status` : undefined].filter(Boolean).join(" ") || undefined} options={(repositories.data ?? []).map(item => ({ value: item[valueKind], label: item.fullName }))} />
    {repositories.isError && <div id={`${id}-status`} role="status" className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">{failedText}<Button type="button" size="sm" variant="link" onClick={() => void repositories.refetch()}>{t("common.retry")}</Button></div>}
  </>;
}

function RepositoryURLHelp({ entry }: { entry: GitConnectorEntry }) {
  const { t } = useI18n();
  const samples = repositoryURLSamples(entry.site.baseUrl);
  return <TooltipProvider delayDuration={150}><Tooltip><TooltipTrigger asChild><Button type="button" variant="ghost" size="icon" aria-label={t("gitRepositories.help")} className="size-auto p-0 rounded-sm text-muted-foreground hover:bg-transparent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"><CircleHelp className="size-3.5" /></Button></TooltipTrigger>
    <TooltipContent className="max-w-lg text-xs" side="top"><div className="grid gap-1.5">{samples.map(sample => <code key={sample} className="break-all">{sample}</code>)}<span>{t("gitRepositories.helpSuffix")}</span></div></TooltipContent>
  </Tooltip></TooltipProvider>;
}

function repositoryURLSamples(baseUrl: string) {
  try {
    const base = new URL(baseUrl);
    const path = `${base.pathname.replace(/\/$/, "")}/group/repository`;
    const https = `${base.origin}${path}.git`;
    // 与服务端规范相同：SSH 仅支持默认端口，非标准 HTTP authority 使用真实 HTTPS cloneUrl。
    return base.protocol === "https:" && !base.port ? [https, `git@${base.hostname}:${path.replace(/^\//, "")}.git`, `ssh://git@${base.hostname}${path}`] : [https];
  } catch { return []; }
}
