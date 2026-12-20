import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, LoaderCircle, Play, RefreshCw, Square, Trash2 } from "lucide-react";
import { useState } from "react";
import type { BrowserFeatureCommand } from "../api/generated/models";
import type { BrowserFeatureStatus } from "../api/generated/models";
import { controlBrowserFeature, getBrowserFeature, HTTPClientError } from "../lib/http-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import type { MessageKey } from "../lib/i18n";
import { createRequestId } from "../lib/request-id";
import { PageSection } from "./product/page";
import { Alert, AlertDescription } from "./ui/alert";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Switch } from "./ui/switch";
import { useI18n } from "./use-i18n";

type Action = BrowserFeatureCommand["action"];
type Mode = BrowserFeatureStatus["mode"];

const phaseLabels: Record<BrowserFeatureStatus["state"], MessageKey> = {
  not_installed: "runtimeFeatures.not_installed",
  downloading: "runtimeFeatures.downloading",
  starting: "runtimeFeatures.starting",
  running: "runtimeFeatures.running",
  stopping: "runtimeFeatures.stopping",
  stopped: "runtimeFeatures.stopped",
  uninstalling: "runtimeFeatures.uninstalling",
  failed: "runtimeFeatures.failed",
};
const modeLabels: Record<Mode, MessageKey> = {
  headless: "runtimeFeatures.modeHeadless",
  headed: "runtimeFeatures.modeHeaded",
};
const pendingStates: BrowserFeatureStatus["state"][] = ["downloading", "starting", "stopping", "uninstalling"];

function browserBadgeTone(state: BrowserFeatureStatus["state"]) {
  if (state === "running") return "success" as const;
  if (state === "failed") return "destructive" as const;
  return "muted" as const;
}

function mib(bytes: number) {
  return Math.round(bytes / (1 << 20));
}

function BrowserFeatureDetails({
  status,
  disabled,
  onAction,
}: {
  status: BrowserFeatureStatus;
  disabled: boolean;
  onAction: (action: Action, mode?: Mode) => void;
}) {
  const { t } = useI18n();
  // 运行中切换模式会重启浏览器，先记住待确认的目标模式，确认后才发送命令。
  const [confirmMode, setConfirmMode] = useState<Mode | null>(null);
  const pending = pendingStates.includes(status.state);
  const hasDownloadedCache = status.downloadCachePresent ?? (status.installed || status.downloadedBytes > 0);
  const stopping = status.state === "stopping" || status.state === "uninstalling";
  const canStop = status.state === "running" || status.state === "downloading" || status.state === "starting";
  // 旧 Runtime 或异常响应可能缺少 mode；渲染兜底为 headless，避免翻译键 undefined 让整页崩溃。
  const currentMode: Mode = status.mode === "headed" ? "headed" : "headless";
  const headed = currentMode === "headed";

  const requestMode = (mode: Mode) => {
    if (mode === currentMode) return;
    if (status.state === "running") {
      setConfirmMode(mode);
      return;
    }
    onAction(status.installed ? "start" : "enable", mode);
  };

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2 text-xs">
          <span role="status" aria-live="polite" className="inline-flex items-center gap-1.5 font-medium text-foreground">
            {pending && <LoaderCircle aria-hidden="true" className="size-3.5 animate-spin motion-reduce:animate-none" />}
            <code className="font-mono">{t("runtimeFeatures.version", { version: status.version })}</code>
          </span>
          <span className="text-border">·</span>
          <Badge tone={headed ? "info" : "muted"}>{t(modeLabels[currentMode])}</Badge>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground">
            <Switch
              aria-label={t("runtimeFeatures.headedMode")}
              checked={headed}
              disabled={disabled || pending}
              onCheckedChange={(checked) => requestMode(checked ? "headed" : "headless")}
            />
            <span>{t("runtimeFeatures.headedMode")}</span>
          </label>
          {canStop ? (
            <Button size="xs" variant="outline" disabled={disabled} onClick={() => onAction("stop")}>
              <Square aria-hidden="true" size={12} />
              {t(status.state === "downloading" ? "runtimeFeatures.cancelDownload" : "runtimeFeatures.stop")}
            </Button>
          ) : (
            !stopping && (
              <Button size="xs" variant="outline" disabled={disabled} onClick={() => onAction(status.installed ? "start" : "enable")}>
                {status.installed ? <Play aria-hidden="true" size={12} /> : <Download aria-hidden="true" size={12} />}
                {t(status.installed ? "runtimeFeatures.start" : status.state === "failed" ? "runtimeFeatures.retryDownload" : "runtimeFeatures.enable")}
              </Button>
            )
          )}
          {hasDownloadedCache && (
            <Button size="xs" variant="ghost" disabled={disabled || stopping} onClick={() => onAction("uninstall")}>
              <Trash2 aria-hidden="true" size={12} />
              {t("runtimeFeatures.uninstall")}
            </Button>
          )}
        </div>
      </div>

      <p className="m-0 text-xs leading-5 text-muted-foreground">
        {t(headed ? "runtimeFeatures.modeHeadedHint" : "runtimeFeatures.modeHeadlessHint")}
      </p>

      {status.state === "downloading" && (
        <div className="space-y-1.5 text-xs text-muted-foreground">
          <p className="m-0">
            {status.totalBytes > 0
              ? t("runtimeFeatures.downloadProgress", { downloaded: mib(status.downloadedBytes), total: mib(status.totalBytes) })
              : t("runtimeFeatures.downloadUnknown", { downloaded: mib(status.downloadedBytes) })}
          </p>
          {status.totalBytes > 0 && (
            <progress aria-label={t("runtimeFeatures.downloading")} className="h-2 w-full accent-primary" value={status.downloadedBytes} max={status.totalBytes} />
          )}
        </div>
      )}

      {status.state === "failed" && (
        <p role="alert" className="m-0 text-xs text-destructive">
          {t(
            status.errorCode === "browser_exited"
              ? "runtimeFeatures.browserExited"
              : status.errorCode === "uninstall_failed"
                ? "runtimeFeatures.uninstallFailed"
                : "runtimeFeatures.installationFailed",
          )}
        </p>
      )}

      {confirmMode && (
        <Dialog
          open
          title={t("runtimeFeatures.switchModeTitle")}
          eyebrow={t("runtimeFeatures.modeLabel")}
          onClose={() => setConfirmMode(null)}
          footer={
            <>
              <Button variant="ghost" onClick={() => setConfirmMode(null)}>
                {t("common.cancel")}
              </Button>
              <Button
                onClick={() => {
                  onAction("start", confirmMode);
                  setConfirmMode(null);
                }}
              >
                {t("runtimeFeatures.switchModeConfirm")}
              </Button>
            </>
          }
        >
          <p className="m-0 text-sm leading-relaxed text-muted-foreground">
            {t("runtimeFeatures.switchModeDescription", { mode: t(modeLabels[confirmMode]) })}
          </p>
        </Dialog>
      )}
    </div>
  );
}

/** 命令受理后继续查询真实状态；切换实例时查询和写结果均绑定原实例 ID。 */
export function RuntimeFeaturesPanel({
  environmentId,
  ready,
  active,
}: {
  environmentId: string;
  ready: boolean;
  active: boolean;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const queryKey = ["development-environment-browser-feature", environmentId];
  const feature = useQuery({
    queryKey,
    queryFn: ({ signal }) => getBrowserFeature(environmentId, signal),
    enabled: ready && active,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000, when: () => ready && active }),
  });
  const command = useMutation({
    mutationFn: (input: BrowserFeatureCommand) => controlBrowserFeature(input),
    onMutate: () => client.cancelQueries({ queryKey }),
    onSuccess: (result) =>
      client.setQueryData<BrowserFeatureStatus>(queryKey, (current) =>
        current && current.revision > result.revision ? current : result,
      ),
    onSettled: () => {
      void client.invalidateQueries({ queryKey });
    },
  });

  const status = feature.data;
  const act = (action: Action, mode?: Mode) => {
    if (!status) return;
    command.mutate({
      id: environmentId,
      action,
      operationId: createRequestId(),
      expectedRevision: status.revision,
      ...(mode ? { mode } : {}),
    });
  };

  return (
    <PageSection
      variant="separated"
      title={t("runtimeFeatures.browser")}
      description={t("runtimeFeatures.description")}
      titleAside={status && <Badge tone={browserBadgeTone(status.state)}>{t(phaseLabels[status.state])}</Badge>}
      actions={
        ready && (
          <Button size="xs" variant="ghost" disabled={feature.isFetching} onClick={() => void feature.refetch()}>
            <RefreshCw aria-hidden="true" className="size-3.5" />
            {t("runtimeFeatures.refresh")}
          </Button>
        )
      }
    >
      <div className="space-y-3">
        {!ready ? (
          <p className="m-0 text-xs leading-5 text-muted-foreground">{t("runtimeFeatures.startSandbox")}</p>
        ) : (
          <>
            {feature.isError && (
              <Alert variant="destructive">
                <AlertDescription>
                  {t(
                    feature.error instanceof HTTPClientError && feature.error.code === "runtime_feature.unsupported"
                      ? "runtimeFeatures.unsupported"
                      : "runtimeFeatures.unavailable",
                  )}
                </AlertDescription>
              </Alert>
            )}
            {feature.isPending && (
              <p role="status" className="m-0 text-xs text-muted-foreground">
                {t("runtimeFeatures.loading")}
              </p>
            )}
            {status && (
              <BrowserFeatureDetails status={status} disabled={command.isPending || feature.isError} onAction={act} />
            )}
            {command.isError && (
              <Alert variant="destructive">
                <AlertDescription>{t("runtimeFeatures.commandFailed")}</AlertDescription>
              </Alert>
            )}
          </>
        )}
        <p className="m-0 text-2xs text-muted-foreground">{t("runtimeFeatures.cacheHint")}</p>
      </div>
    </PageSection>
  );
}
