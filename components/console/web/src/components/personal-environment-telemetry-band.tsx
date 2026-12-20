import { useEffect, useId, useMemo, useState, type MouseEvent } from "react";
import type { DevelopmentEnvironmentMetricPoint } from "../api/generated/models";
import type { DevelopmentEnvironmentMetrics } from "../api/generated/models";
import { getDevelopmentEnvironmentMetrics } from "../lib/http-api";
import type { DevelopmentEnvironment } from "../lib/types";
import { Progress } from "./ui/progress";
import { ToggleGroup, ToggleGroupItem } from "./ui/toggle-group";
import { useI18n } from "./use-i18n";

const GIB = 1024 ** 3;
const MIB = 1024 ** 2;
const POLL_INTERVAL_MS = 10000;
const SVG_WIDTH = 280;
const SVG_HEIGHT = 44;

type MetricWindow = "15m" | "1h";

function clampPercent(value: number): number {
  if (!Number.isFinite(value) || value <= 0) return 0;
  return Math.min(100, value);
}

function metricTone(percent: number): "normal" | "warning" | "danger" {
  if (percent >= 90) return "danger";
  if (percent >= 80) return "warning";
  return "normal";
}

function valueToneClass(percent: number, muted: boolean): string {
  if (muted) return "text-muted-foreground";
  const tone = metricTone(percent);
  if (tone === "danger") return "text-destructive";
  if (tone === "warning") return "text-warning";
  return "text-foreground";
}

function progressTone(percent: number, muted: boolean): "default" | "warning" | "danger" | "muted" {
  if (muted) return "muted";
  const tone = metricTone(percent);
  if (tone === "danger") return "danger";
  if (tone === "warning") return "warning";
  return "default";
}

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 MiB";
  if (bytes >= GIB) return `${(bytes / GIB).toFixed(2)} GiB`;
  return `${Math.round(bytes / MIB)} MiB`;
}

function formatLimitBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 GiB";
  if (bytes % GIB === 0) return `${bytes / GIB} GiB`;
  if (bytes >= GIB) return `${(bytes / GIB).toFixed(1)} GiB`;
  return `${Math.round(bytes / MIB)} MiB`;
}

function formatCpuLimit(millis: number): string {
  if (millis <= 0) return "0 vCPU";
  return millis % 1000 === 0 ? `${millis / 1000} vCPU` : `${millis}m`;
}

function formatCpuUsed(millis: number): string {
  if (millis <= 0) return "0";
  return (millis / 1000).toFixed(2);
}

function buildSparkGeometry(values: number[]) {
  const height = 38;
  const padTop = 3;
  const padX = 5;
  const count = values.length;
  if (count === 0) return { line: "", area: "", points: [] as Array<{ x: number; y: number }> };
  const spanX = SVG_WIDTH - padX * 2;
  const points = values.map((value, idx) => {
    const x = count === 1 ? SVG_WIDTH - padX : padX + (idx / (count - 1)) * spanX;
    const ratio = clampPercent(value) / 100;
    const y = padTop + (1 - ratio) * (height - padTop);
    return { x, y };
  });
  const segments = points.map((pt, idx) => `${idx === 0 ? "M" : "L"}${pt.x.toFixed(1)},${pt.y.toFixed(1)}`);
  const line = count === 1 ? `M${padX},${points[0].y.toFixed(1)} L${SVG_WIDTH - padX},${points[0].y.toFixed(1)}` : segments.join(" ");
  const startX = count === 1 ? padX : points[0].x;
  const endX = points[points.length - 1].x;
  const area = `${line} L${endX.toFixed(1)},${SVG_HEIGHT} L${startX.toFixed(1)},${SVG_HEIGHT} Z`;
  return { line, area, points };
}

function fallbackMetrics(environment: DevelopmentEnvironment, window: MetricWindow, running: boolean): DevelopmentEnvironmentMetrics {
  const cpuLimitMillis = environment.cpuLimitMillis ?? environment.cpuMillis;
  const memoryLimitMiB = environment.memoryLimitMiB ?? environment.memoryMiB;
  return {
    environmentId: environment.id,
    state: running ? "unavailable" : "stopped",
    window,
    cpuLimitMillis,
    cpuUsedMillis: 0,
    cpuUtilizationPercent: 0,
    memoryLimitBytes: memoryLimitMiB * MIB,
    memoryUsedBytes: 0,
    memoryUtilizationPercent: 0,
    storageLimitBytes: environment.storageGiB * GIB,
    storageUsedBytes: 0,
    storageUtilizationPercent: 0,
    points: [],
  };
}

function SparklinePanel({
  title,
  peakLabel,
  primaryValue,
  detailValue,
  primaryToneClass,
  values,
  timestamps,
  formatHoverValue,
  accent,
  windowMinutes,
  ariaLabel,
}: {
  title: string;
  peakLabel: string;
  primaryValue: string;
  detailValue: string;
  primaryToneClass: string;
  values: number[];
  timestamps: string[];
  formatHoverValue: (index: number) => string;
  accent: "cpu" | "memory";
  windowMinutes: number;
  ariaLabel: string;
}) {
  const { t, locale } = useI18n();
  const gradientId = useId();
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const geometry = useMemo(() => buildSparkGeometry(values), [values]);
  const lastPoint = geometry.points[geometry.points.length - 1];
  const strokeClass = accent === "cpu" ? "stroke-console-action-fill" : "stroke-success";
  const dotClass = accent === "cpu" ? "fill-console-action-fill" : "fill-success";
  const areaStartClass = accent === "cpu" ? "text-console-action-fill" : "text-success";

  function handleMove(event: MouseEvent<SVGSVGElement>) {
    if (values.length === 0) return;
    const rect = event.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    const ratio = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
    setHoverIdx(Math.round(ratio * (values.length - 1)));
  }

  const hoverLabel =
    hoverIdx !== null && values[hoverIdx] !== undefined
      ? `${timestamps[hoverIdx] ? new Date(timestamps[hoverIdx]).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", second: "2-digit" }) : t("environment.developmentEnvironmentsPage.telemetryJustNow")} · ${formatHoverValue(hoverIdx)}`
      : null;

  return (
    <div className="flex min-w-0 flex-col justify-between">
      <div>
        <div className="flex items-baseline justify-between gap-2">
          <span className="text-xs font-medium text-muted-foreground">{title}</span>
          <span className="truncate text-2xs tabular-nums text-muted-foreground">{peakLabel}</span>
        </div>
        <div className="mt-1 flex items-baseline justify-between gap-2">
          <span className={`text-xl font-semibold tracking-tight tabular-nums ${primaryToneClass}`}>{primaryValue}</span>
          <span className="truncate text-xs tabular-nums text-muted-foreground">{detailValue}</span>
        </div>
      </div>

      <div className="relative mt-2.5">
        {hoverLabel && (
          <div className="pointer-events-none absolute top-0 right-0 rounded-sm border border-border bg-surface-subtle px-1.5 py-0.5 text-3xs tabular-nums text-foreground">
            {hoverLabel}
          </div>
        )}
        <svg
          className="block h-11 w-full"
          viewBox={`0 0 ${SVG_WIDTH} ${SVG_HEIGHT}`}
          preserveAspectRatio="none"
          role="img"
          aria-label={ariaLabel}
          onMouseMove={handleMove}
          onMouseLeave={() => setHoverIdx(null)}
        >
          <defs>
            <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="currentColor" stopOpacity="0.22" />
              <stop offset="100%" stopColor="currentColor" stopOpacity="0" />
            </linearGradient>
          </defs>
          <line x1="0" y1="22" x2={SVG_WIDTH} y2="22" className="stroke-border-soft" strokeDasharray="3 3" />
          {geometry.line && (
            <>
              <path d={geometry.area} className={areaStartClass} fill={`url(#${gradientId})`} />
              <path d={geometry.line} fill="none" className={strokeClass} strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
              {lastPoint && <circle cx={lastPoint.x} cy={lastPoint.y} r="3" className={dotClass} />}
            </>
          )}
        </svg>
        <div className="mt-1 flex items-center justify-between text-3xs tabular-nums text-muted-foreground">
          <span>{t("environment.developmentEnvironmentsPage.telemetryAxisAgoValue", { value1: windowMinutes })}</span>
          <span>{t("environment.developmentEnvironmentsPage.telemetryAxisNow")}</span>
        </div>
      </div>
    </div>
  );
}

function sourceSubtitleKey(state: DevelopmentEnvironmentMetrics["state"]) {
  if (state === "stopped") return "environment.developmentEnvironmentsPage.telemetrySourceStopped";
  if (state === "starting") return "environment.developmentEnvironmentsPage.telemetrySourceStarting";
  if (state === "unsupported") return "environment.developmentEnvironmentsPage.telemetrySourceUnsupported";
  if (state === "unavailable") return "environment.developmentEnvironmentsPage.telemetrySourceUnavailable";
  return "environment.developmentEnvironmentsPage.telemetrySourceRunning";
}

export function PersonalEnvironmentTelemetryBand({
  environment,
  running,
  deleted,
  active,
}: {
  environment: DevelopmentEnvironment;
  running: boolean;
  deleted: boolean;
  active: boolean;
}) {
  const { t } = useI18n();
  const [windowRange, setWindowRange] = useState<MetricWindow>("15m");
  const [metrics, setMetrics] = useState<DevelopmentEnvironmentMetrics | null>(null);
  const headingId = useId();

  useEffect(() => {
    if (!active || deleted) return;
    let disposed = false;
    let activeController: AbortController | null = null;

    async function load() {
      activeController?.abort();
      const controller = new AbortController();
      activeController = controller;
      try {
        const next = await getDevelopmentEnvironmentMetrics(environment.id, windowRange, controller.signal);
        if (!disposed && next) setMetrics(next);
      } catch (err) {
        if (controller.signal.aborted || disposed) return;
        setMetrics((prev) => prev ?? fallbackMetrics(environment, windowRange, running));
      }
    }

    void load();
    const timer = running ? window.setInterval(() => void load(), POLL_INTERVAL_MS) : undefined;
    return () => {
      disposed = true;
      activeController?.abort();
      if (timer !== undefined) window.clearInterval(timer);
    };
  }, [active, deleted, environment.id, environment.status, running, windowRange]);

  if (deleted) return null;

  const effective = metrics && metrics.environmentId === environment.id ? metrics : fallbackMetrics(environment, windowRange, running);
  const activeMetrics = effective.state === "running";
  const points: DevelopmentEnvironmentMetricPoint[] = activeMetrics ? effective.points : [];
  const cpuValues = points.map((p) => p.cpuUtilizationPercent);
  const memValues = points.map((p) => p.memoryUtilizationPercent);
  const timestamps = points.map((p) => p.timestamp);
  const windowMinutes = windowRange === "1h" ? 60 : 15;

  const peakCpu = cpuValues.length > 0 ? Math.max(...cpuValues) : effective.cpuUtilizationPercent;
  const avgCpu = cpuValues.length > 0 ? cpuValues.reduce((sum, v) => sum + v, 0) / cpuValues.length : effective.cpuUtilizationPercent;
  const peakMemBytes = points.length > 0 ? Math.max(...points.map((p) => p.memoryUsedBytes)) : effective.memoryUsedBytes;

  const diskHasSnapshot = effective.storageLimitBytes > 0 && (Boolean(effective.sampledAt) || effective.storageUsedBytes > 0);
  const diskPct = diskHasSnapshot ? clampPercent(effective.storageUtilizationPercent) : 0;
  const diskRemaining = Math.max(effective.storageLimitBytes - effective.storageUsedBytes, 0);
  const diskTone = metricTone(diskPct);

  const cpuTitle = t("environment.developmentEnvironmentsPage.telemetryCpuTitle");
  const memTitle = t("environment.developmentEnvironmentsPage.telemetryMemoryTitle");

  return (
    <section aria-labelledby={headingId} className="min-w-0 border-t border-border-soft pt-5">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-baseline gap-2.5">
          <h2 id={headingId} className="m-0 text-sm font-semibold text-foreground">
            {t("environment.developmentEnvironmentsPage.telemetryTitle")}
          </h2>
          <span className="text-xs text-muted-foreground">{t(sourceSubtitleKey(effective.state))}</span>
        </div>
        <ToggleGroup
          type="single"
          variant="segmented"
          value={windowRange}
          aria-label={t("environment.developmentEnvironmentsPage.telemetryWindowLabel")}
          onValueChange={(value) => {
            if (value === "15m" || value === "1h") setWindowRange(value);
          }}
        >
          <ToggleGroupItem value="15m">{t("environment.developmentEnvironmentsPage.telemetryWindow15m")}</ToggleGroupItem>
          <ToggleGroupItem value="1h">{t("environment.developmentEnvironmentsPage.telemetryWindow1h")}</ToggleGroupItem>
        </ToggleGroup>
      </div>

      <div className="grid min-w-0 grid-cols-1 gap-5 @3xl:grid-cols-3 @3xl:gap-0">
        <div className="min-w-0 @3xl:pr-5">
          <SparklinePanel
            title={cpuTitle}
            peakLabel={activeMetrics ? t("environment.developmentEnvironmentsPage.telemetryCpuPeakAvg", { peak: peakCpu.toFixed(1), avg: avgCpu.toFixed(1) }) : t("environment.developmentEnvironmentsPage.telemetryNoCompute")}
            primaryValue={activeMetrics ? `${effective.cpuUtilizationPercent.toFixed(1)}%` : "—"}
            detailValue={`${formatCpuUsed(activeMetrics ? effective.cpuUsedMillis : 0)} / ${formatCpuLimit(effective.cpuLimitMillis)}`}
            primaryToneClass={valueToneClass(effective.cpuUtilizationPercent, !activeMetrics)}
            values={cpuValues}
            timestamps={timestamps}
            formatHoverValue={(idx) => `${cpuValues[idx].toFixed(1)}%`}
            accent="cpu"
            windowMinutes={windowMinutes}
            ariaLabel={activeMetrics && cpuValues.length > 0 ? t("environment.developmentEnvironmentsPage.telemetryCpuChartAria", { percent: effective.cpuUtilizationPercent.toFixed(1), peak: peakCpu.toFixed(1) }) : t("environment.developmentEnvironmentsPage.telemetryChartEmptyAria", { metric: cpuTitle })}
          />
        </div>

        <div className="min-w-0 @3xl:border-l @3xl:border-border-soft @3xl:px-5">
          <SparklinePanel
            title={memTitle}
            peakLabel={activeMetrics ? t("environment.developmentEnvironmentsPage.telemetryMemoryPeak", { value1: formatBytes(peakMemBytes) }) : t("environment.developmentEnvironmentsPage.telemetryNoCompute")}
            primaryValue={activeMetrics ? `${effective.memoryUtilizationPercent.toFixed(1)}%` : "—"}
            detailValue={`${formatBytes(activeMetrics ? effective.memoryUsedBytes : 0)} / ${formatLimitBytes(effective.memoryLimitBytes)}`}
            primaryToneClass={valueToneClass(effective.memoryUtilizationPercent, !activeMetrics)}
            values={memValues}
            timestamps={timestamps}
            formatHoverValue={(idx) => formatBytes(points[idx]?.memoryUsedBytes ?? 0)}
            accent="memory"
            windowMinutes={windowMinutes}
            ariaLabel={activeMetrics && memValues.length > 0 ? t("environment.developmentEnvironmentsPage.telemetryMemoryChartAria", { used: formatBytes(effective.memoryUsedBytes), percent: effective.memoryUtilizationPercent.toFixed(1) }) : t("environment.developmentEnvironmentsPage.telemetryChartEmptyAria", { metric: memTitle })}
          />
        </div>

        <div className="flex min-w-0 flex-col justify-between @3xl:border-l @3xl:border-border-soft @3xl:pl-5">
          <div>
            <div className="flex items-baseline justify-between gap-2">
              <span className="text-xs font-medium text-muted-foreground">
                {t("environment.developmentEnvironmentsPage.telemetryDiskTitle")}
              </span>
              <span className="text-2xs tabular-nums text-muted-foreground">
                {diskHasSnapshot
                  ? t("environment.developmentEnvironmentsPage.telemetryDiskRemaining", { value1: formatBytes(diskRemaining) })
                  : formatLimitBytes(effective.storageLimitBytes)}
              </span>
            </div>
            <div className="mt-1 flex items-baseline justify-between gap-2">
              <span className={`text-xl font-semibold tracking-tight tabular-nums ${valueToneClass(diskPct, !diskHasSnapshot)}`}>
                {diskHasSnapshot ? `${diskPct.toFixed(1)}%` : "—"}
              </span>
              <span className="truncate text-xs tabular-nums text-muted-foreground">
                {diskHasSnapshot
                  ? t("environment.developmentEnvironmentsPage.telemetryDiskUsedOfLimit", {
                      used: formatBytes(effective.storageUsedBytes),
                      limit: formatLimitBytes(effective.storageLimitBytes),
                    })
                  : formatLimitBytes(effective.storageLimitBytes)}
              </span>
            </div>
          </div>

          <div className="mt-3 space-y-2">
            <Progress
              size="md"
              tone={progressTone(diskPct, !diskHasSnapshot)}
              value={diskHasSnapshot ? Math.round(diskPct) : 0}
              max={100}
              aria-label={t("environment.developmentEnvironmentsPage.telemetryDiskProgressAria")}
            />
            <p className={`m-0 truncate text-xs ${diskTone === "warning" ? "text-warning" : diskTone === "danger" ? "text-destructive" : "text-muted-foreground"}`}>
              {diskHasSnapshot && diskPct >= 80
                ? t("environment.developmentEnvironmentsPage.telemetryDiskWarnHint")
                : diskHasSnapshot
                  ? t("environment.developmentEnvironmentsPage.telemetryDiskFootHint")
                  : t("environment.developmentEnvironmentsPage.telemetryDiskQuotaPending")}
            </p>
          </div>
        </div>
      </div>
    </section>
  );
}
