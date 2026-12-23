import { ExternalLink, Keyboard, LoaderCircle, MoreHorizontal, Play, RefreshCw, Square } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { browserPreviewViewURL, type BrowserPreviewAPI, type BrowserPreviewEnvironment, type BrowserPreviewFile, type BrowserPreviewStatus } from "../lib/browser-preview-api";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Textarea } from "./ui/textarea";
import { Toolbar, ToolbarButton } from "./ui/toolbar";
import { useI18n } from "./use-i18n";
import { useBrowserPreview } from "./use-browser-preview";

export function BrowserPreviewPanel({ environment, workspaceId, conversationId, active, file, api }: {
  environment: BrowserPreviewEnvironment; workspaceId: string; conversationId: string; active: boolean;
  file?: BrowserPreviewFile; api?: BrowserPreviewAPI;
}) {
  const { t, formatError } = useI18n();
  const model = useBrowserPreview(environment, active, { workspaceId, conversationId }, file, api);
  const [reload, setReload] = useState(0);
  const [textOpen, setTextOpen] = useState(false);
  const [unsupportedScope, setUnsupportedScope] = useState("");
  const contextScope = JSON.stringify([environment.ownerId, environment.id, environment.generation, workspaceId, conversationId]);
  const viewId = useId();
  const state = model.status.data;
  const agentViewOnly = Boolean(state?.agentControl || state?.agentViewOnly);
  useEffect(() => { if (agentViewOnly) setTextOpen(false); }, [agentViewOnly]);
  useEffect(() => { setTextOpen(false); }, [contextScope]);
  const generationReady = state?.generation === environment.generation;
  const running = generationReady && state?.state === "running";
  const viewURL = state ? browserPreviewViewURL(state, environment, window.location.origin) : undefined;
  const transitioning = generationReady && (state?.state === "starting" || state?.state === "downloading" || state?.state === "stopping");
  const error = model.error ?? model.status.error;
  return <section className="flex min-h-0 min-w-0 flex-1 flex-col bg-background" aria-label={t("browserPreview.title")}>
    <BrowserPreviewToolbar model={model} running={running} transitioning={transitioning} generationReady={generationReady} viewURL={viewURL} viewId={viewId} agentViewOnly={agentViewOnly} onAgent={() => {
        setUnsupportedScope("");
        if (agentViewOnly) void model.disableAgent().catch(() => {});
        else if (state?.agentSupported) void model.enableAgent().catch(() => {});
        else setUnsupportedScope(contextScope);
      }}
      onReconnect={() => { setReload(value => value + 1); void model.status.refetch(); }} onText={() => setTextOpen(true)} />
    {error && <div className="mx-3 mt-3 flex shrink-0 items-center justify-between gap-2 rounded-lg bg-destructive-soft px-3 py-2">
      <p role="alert" className="text-xs text-destructive">{formatError(error)}</p>
      <Button type="button" variant="ghost" size="xs" onClick={() => void model.status.refetch()}>{t("browserPreview.retry")}</Button>
    </div>}
    {unsupportedScope === contextScope && running && !state?.agentSupported && <p role="alert" className="px-3 py-2 text-xs text-destructive">{t("browserPreview.agentUnsupported")}</p>}
    {model.pendingFile && <p role="status" className="shrink-0 truncate px-3 py-2 text-xs text-muted-foreground">{t("browserPreview.openingFile", { path: model.pendingFile.path })}</p>}
    {running && state?.errorCode && <DownloadNotice code={state.errorCode} />}
    {running && !model.stopping && !model.status.isError ? viewURL ? <iframe id={viewId} key={`${environment.id}/${environment.generation}/${state.sessionId}/${reload}`} src={active ? viewURL : undefined} title={t("browserPreview.view")} className="block min-h-0 w-full flex-1 border-0 bg-background" sandbox="allow-scripts allow-same-origin allow-forms" referrerPolicy="no-referrer" allow="clipboard-read; clipboard-write" allowFullScreen />
      : <p role="alert" className="px-3 py-2 text-xs text-destructive">{t("browserPreview.invalidView")}</p>
      : !transitioning && !model.busy && <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 overflow-y-auto p-4 text-center">
        <p className="max-w-sm text-sm text-muted-foreground">{t("browserPreview.description")}</p>
        <p className="max-w-sm text-xs text-muted-foreground">{t("browserPreview.scope")}</p>
      </div>}
    <BrowserTextDialog key={`${contextScope}/${state?.sessionId}`} open={textOpen && running && !agentViewOnly} onOpenChange={setTextOpen} busy={model.busy} onSend={model.sendText} />
  </section>;
}

function BrowserPreviewToolbar({ model, running, transitioning, generationReady, viewURL, viewId, agentViewOnly, onAgent, onReconnect, onText }: {
  model: ReturnType<typeof useBrowserPreview>; running: boolean; transitioning: boolean; generationReady: boolean;
  viewURL?: string; viewId: string; agentViewOnly: boolean; onAgent: () => void; onReconnect: () => void; onText: () => void;
}) {
  const { t } = useI18n();
  const startRef = useRef<HTMLButtonElement>(null);
  const restoreStartFocus = useRef(false);
  const stopDisabled = model.busy || model.status.data?.state === "stopping";
  useEffect(() => {
    if (!restoreStartFocus.current || model.busy) return;
    restoreStartFocus.current = false;
    startRef.current?.focus({ preventScroll: true });
  }, [model.busy, running, transitioning, model.error]);
  return <Toolbar aria-label={t("browserPreview.toolbar")} aria-controls={running && viewURL ? viewId : undefined}
    className="shrink-0 gap-1 border-b border-border bg-muted/20 px-2 py-1.5" data-slot="browser-preview-toolbar">
    <PreviewState status={model.status.data} loading={model.status.isPending} />
    {running && <>
      <span role="separator" aria-orientation="vertical" className="h-5 shrink-0 border-l border-border" />
      <div role="group" aria-label={t("browserPreview.viewActions")} className="flex shrink-0 items-center gap-1">
        <ToolbarButton type="button" size="icon" variant="ghost" className="size-8 min-h-8" aria-label={t("browserPreview.reconnect")} title={t("browserPreview.reconnect")} disabled={model.busy} onClick={onReconnect}><RefreshCw aria-hidden="true" className="size-4" /></ToolbarButton>
        <ToolbarButton type="button" size="icon" variant="ghost" className="size-8 min-h-8" aria-label={t("browserPreview.text")} title={t("browserPreview.text")} disabled={model.busy || agentViewOnly} onClick={onText}><Keyboard aria-hidden="true" className="size-4" /></ToolbarButton>
        <ToolbarButton type="button" size="icon" variant="ghost" className="size-8 min-h-8" aria-label={t("browserPreview.newWindow")} title={t("browserPreview.newWindow")} disabled={!viewURL || model.stopping} onClick={() => { if (viewURL) window.open(viewURL, "_blank", "noopener,noreferrer"); }}><ExternalLink aria-hidden="true" className="size-4" /></ToolbarButton>
      </div>
      <ToolbarButton type="button" variant="outline" className="h-8 min-h-8 px-1.5 text-xs" aria-label={t(agentViewOnly ? "browserPreview.agentDisable" : "browserPreview.agentEnable")} title={t(agentViewOnly ? "browserPreview.agentDisable" : "browserPreview.agentEnable")} disabled={model.busy} onClick={onAgent}>{t(agentViewOnly ? "browserPreview.agentDisable" : "browserPreview.agentEnable")}</ToolbarButton>
    </>}
    {running || transitioning ? <DropdownMenu>
      <DropdownMenuTrigger asChild disabled={stopDisabled}><ToolbarButton type="button" size="icon" variant="ghost" className="ml-auto size-8 min-h-8" disabled={stopDisabled} aria-label={t("browserPreview.moreActions")} title={t("browserPreview.moreActions")}><MoreHorizontal aria-hidden="true" className="size-4" /></ToolbarButton></DropdownMenuTrigger>
      <DropdownMenuContent align="end"><DropdownMenuItem disabled={stopDisabled} onSelect={() => { restoreStartFocus.current = true; void model.stop().catch(() => {}); }}><Square aria-hidden="true" className="size-4" />{t("browserPreview.stop")}</DropdownMenuItem></DropdownMenuContent>
    </DropdownMenu> : <ToolbarButton ref={startRef} type="button" className="ml-auto" variant="outline" disabled={model.busy || !generationReady || model.status.isError} onClick={() => void model.start().catch(() => {})}>
      {model.busy ? <LoaderCircle aria-hidden="true" className="size-4 animate-spin" /> : <Play aria-hidden="true" className="size-4" />}{t("browserPreview.start")}
    </ToolbarButton>}
  </Toolbar>;
}

function PreviewState({ status, loading }: { status?: BrowserPreviewStatus; loading: boolean }) {
  const { t, locale } = useI18n();
  const label = loading ? t("browserPreview.loading") : !status ? t("browserPreview.statusUnknown") : status.state === "running" ? t(status.agentControl ? "browserPreview.agentEnabled" : status.agentViewOnly ? "browserPreview.agentViewOnly" : "browserPreview.running") : status.state === "starting" ? t("browserPreview.starting") : status.state === "downloading" ? t("browserPreview.downloading") : status.state === "stopping" ? t("browserPreview.stopping") : status.state === "failed" ? t("browserPreview.failed") : t("browserPreview.stopped");
  const bytes = (value: number) => `${new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(value / 1048576)} MiB`;
  const pending = loading || status?.state === "downloading" || status?.state === "starting" || status?.state === "stopping";
  return <div role="status" className="flex min-w-12 items-center gap-2 text-xs text-muted-foreground">
    {pending ? <LoaderCircle aria-hidden="true" className="size-3.5 shrink-0 animate-spin" /> : <span aria-hidden="true" className={`size-1.5 shrink-0 rounded-full ${status?.state === "running" ? "bg-success" : status?.state === "failed" ? "bg-destructive" : "bg-muted-foreground"}`} />}
    <div className="min-w-0"><span className="block truncate" title={label}>{label}</span>
      {status?.state === "downloading" && <span className="block truncate text-2xs">{status.totalBytes > 0 ? t("browserPreview.downloadProgress", { downloaded: bytes(status.downloadedBytes), total: bytes(status.totalBytes) }) : t("browserPreview.downloadUnknown", { downloaded: bytes(status.downloadedBytes) })}</span>}
    </div>
  </div>;
}

function BrowserTextDialog({ open, onOpenChange, busy, onSend }: { open: boolean; onOpenChange: (open: boolean) => void; busy: boolean; onSend: (text: string) => Promise<unknown> }) {
  const { t, formatError } = useI18n();
  const id = useId();
  const [text, setText] = useState("");
  const [error, setError] = useState<unknown>();
  const tooLong = new TextEncoder().encode(text).byteLength > 16 * 1024;
  const send = async () => {
    if (!text || tooLong) return;
    const submitted = text;
    setError(undefined);
    try { await onSend(submitted); setText(current => current === submitted ? "" : current); }
    catch (next) { setError(next); }
  };
  return <Dialog open={open} title={t("browserPreview.text")} onClose={() => onOpenChange(false)} busy={busy} closeDisabled={busy} bodyClassName="space-y-3"
    footer={<Button type="button" disabled={busy || !text || tooLong} onClick={() => void send()}>{busy ? t("browserPreview.sendingText") : t("browserPreview.sendText")}</Button>}>
    <p className="text-sm text-muted-foreground">{t("browserPreview.textHelp")}</p>
    <label htmlFor={id} className="text-sm font-medium">{t("browserPreview.textValue")}</label>
    <Textarea id={id} value={text} onChange={event => setText(event.target.value)} aria-invalid={tooLong || undefined} aria-describedby={tooLong ? `${id}-limit` : undefined} />
    {tooLong && <p id={`${id}-limit`} role="alert" className="text-xs text-destructive">{t("browserPreview.textTooLong")}</p>}
    {Boolean(error) && <p role="alert" className="text-xs text-destructive">{formatError(error)}</p>}
  </Dialog>;
}

function DownloadNotice({ code }: { code: string }) {
  const { t } = useI18n();
  const text = code === "download_import_failed" ? t("browserPreview.downloadImportFailed") : code === "download_capacity" ? t("browserPreview.downloadCapacity") : code === "download_events_disconnected" ? t("browserPreview.downloadDisconnected") : undefined;
  return text ? <p role="alert" className="mx-3 mt-3 shrink-0 rounded-lg bg-warning-soft px-3 py-2 text-xs text-warning">{text}</p> : null;
}
