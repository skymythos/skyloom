import { useEffect, useRef, useState } from "react";
import { BrandLogo } from "./brand-logo";
import { useConsolePreferences } from "./console-preferences";
import { useI18n } from "./use-i18n";

type PointerState = {
  x: number;
  y: number;
  tx: number;
  ty: number;
  active: number;
  targetActive: number;
  initialized: boolean;
};

type TrailPoint = { x: number; y: number; t: number };
type Shockwave = { x: number; y: number; startedAt: number };

const MATRIX_STEP = 11;

const MATRIX_PALETTE = {
  light: {
    baseRgb: [15, 23, 42] as const,
    baseAlpha: 0.1,
    activeRgb: [15, 23, 42] as const,
    activeAlpha: 0.38,
    hoverRgb: [49, 86, 255] as const,
  },
  dark: {
    baseRgb: [255, 255, 255] as const,
    baseAlpha: 0.085,
    activeRgb: [255, 255, 255] as const,
    activeAlpha: 0.34,
    hoverRgb: [118, 152, 255] as const,
  },
};

function prefersReducedMotion(): boolean {
  try {
    return typeof window !== "undefined"
      && typeof window.matchMedia === "function"
      && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  } catch {
    return false;
  }
}

function distSegment(px: number, py: number, ax: number, ay: number, bx: number, by: number): number {
  const vx = bx - ax;
  const vy = by - ay;
  const wx = px - ax;
  const wy = py - ay;
  const len2 = vx * vx + vy * vy;
  const t = len2 > 0 ? Math.max(0, Math.min(1, (wx * vx + wy * vy) / len2)) : 0;
  const dx = px - (ax + t * vx);
  const dy = py - (ay + t * vy);
  return Math.sqrt(dx * dx + dy * dy);
}

function sdfStroke(distance: number, thickness: number): number {
  const edge = 0.018;
  if (distance <= thickness - edge) return 1;
  if (distance >= thickness + edge) return 0;
  return 1 - (distance - (thickness - edge)) / (2 * edge);
}

function evalGlyphCode(u: number, v: number): number {
  if (u < 0 || u > 1 || v < 0 || v > 1) return 0;
  const l1 = distSegment(u, v, 0.3, 0.28, 0.12, 0.5);
  const l2 = distSegment(u, v, 0.12, 0.5, 0.3, 0.72);
  const sl = distSegment(u, v, 0.57, 0.22, 0.43, 0.78);
  const r1 = distSegment(u, v, 0.7, 0.28, 0.88, 0.5);
  const r2 = distSegment(u, v, 0.88, 0.5, 0.7, 0.72);
  return Math.max(
    sdfStroke(l1, 0.048),
    sdfStroke(l2, 0.048),
    sdfStroke(sl, 0.046),
    sdfStroke(r1, 0.048),
    sdfStroke(r2, 0.048),
  );
}

/** 登录页左侧品牌介绍与鼠标联动点阵。 */
export function LoginShowcase() {
  const { t } = useI18n();
  const { resolvedTheme } = useConsolePreferences();

  const [reducedMotion, setReducedMotion] = useState<boolean>(() => prefersReducedMotion());

  const paneRef = useRef<HTMLElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const telemetryRef = useRef<HTMLSpanElement>(null);

  const themeRef = useRef(resolvedTheme);
  themeRef.current = resolvedTheme;
  const reducedMotionRef = useRef(reducedMotion);
  reducedMotionRef.current = reducedMotion;

  const paintStaticRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const media = window.matchMedia("(prefers-reduced-motion: reduce)");
    const update = () => setReducedMotion(media.matches);
    update();
    media.addEventListener?.("change", update);
    return () => media.removeEventListener?.("change", update);
  }, []);

  useEffect(() => {
    if (telemetryRef.current) {
      telemetryRef.current.textContent = t("auth.loginPage.matrixIdleTelemetry");
    }
  }, [t]);

  useEffect(() => {
    const pane = paneRef.current;
    const canvas = canvasRef.current;
    if (!pane || !canvas) return;
    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    let canvasW = 0;
    let canvasH = 0;
    let dpr = 1;
    let rafId = 0;
    let unmounted = false;

    const pointer: PointerState = {
      x: 0,
      y: 0,
      tx: 0,
      ty: 0,
      active: 0,
      targetActive: 0,
      initialized: false,
    };
    let pointerTrail: TrailPoint[] = [];
    let shockwaves: Shockwave[] = [];
    const colCurveY: number[] = [];

    const resizeCanvas = () => {
      const rect = pane.getBoundingClientRect();
      dpr = Math.min(window.devicePixelRatio || 1, 2);
      canvasW = Math.max(1, Math.floor(rect.width));
      canvasH = Math.max(1, Math.floor(rect.height));
      canvas.width = Math.floor(canvasW * dpr);
      canvas.height = Math.floor(canvasH * dpr);
    };

    const drawFrame = (now: number) => {
      const palette = MATRIX_PALETTE[themeRef.current];
      const reduce = reducedMotionRef.current;

      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, canvasW, canvasH);

      const cols = Math.ceil(canvasW / MATRIX_STEP);
      const rows = Math.ceil(canvasH / MATRIX_STEP);

      if (!reduce) {
        pointer.x += (pointer.tx - pointer.x) * 0.22;
        pointer.y += (pointer.ty - pointer.y) * 0.22;
        pointer.active += (pointer.targetActive - pointer.active) * 0.14;
        pointerTrail = pointerTrail.filter((pt) => now - pt.t <= 420);
        shockwaves = shockwaves.filter((sw) => now - sw.startedAt <= 850);
      } else {
        pointer.active = 0;
        pointerTrail = [];
        shockwaves = [];
      }

      const pxNorm = canvasW > 0 ? pointer.x / canvasW - 0.5 : 0;
      const pyNorm = canvasH > 0 ? pointer.y / canvasH - 0.5 : 0;

      const boxW = Math.max(340, Math.min(canvasW * 0.54, canvasH * 0.52, 700));
      const boxH = boxW * 0.6;
      const boxX = Math.max(32, canvasW * 0.1) + (reduce ? 0 : pxNorm * 16 * pointer.active);
      const boxY = canvasH - boxH - Math.max(48, canvasH * 0.08) + (reduce ? 0 : pyNorm * 14 * pointer.active);

      const sweep = (now * 0.00022) % 1;
      const wavePhase = reduce ? 0 : now * 0.00065;
      const pointerRadius = 175;
      const pointerRadiusSq = pointerRadius * pointerRadius;
      const trailRadius = 88;
      const trailRadiusSq = trailRadius * trailRadius;
      const axisBand = MATRIX_STEP * 0.55;
      const maxDim = Math.max(canvasW, canvasH);

      for (let ci = 0; ci <= cols; ci++) {
        const nxPre = (ci * MATRIX_STEP + 5) / canvasW;
        colCurveY[ci] = 0.88 - nxPre * 0.78 + Math.sin(nxPre * Math.PI * 1.6 + wavePhase) * 0.065;
      }

      for (let r = 0; r <= rows; r++) {
        const y = r * MATRIX_STEP + 5;
        const ny = canvasH > 0 ? y / canvasH : 0;
        const v = (y - boxY) / boxH;
        const pdy = y - pointer.y;
        const absPdy = Math.abs(pdy);

        for (let c = 0; c <= cols; c++) {
          const x = c * MATRIX_STEP + 5;
          const nx = canvasW > 0 ? x / canvasW : 0;
          const u = (x - boxX) / boxW;

          const glyphWeight = evalGlyphCode(u, v);

          let waveVal = 0;
          const distBand = Math.abs(ny - colCurveY[c]);
          if (distBand < 0.2) {
            let bandEnv = 1 - distBand / 0.2;
            bandEnv = bandEnv * bandEnv;
            const rippleStrand = 0.55 + 0.45 * Math.sin(distBand * 52 + nx * 10 - wavePhase * 2.2);
            waveVal = bandEnv * rippleStrand;
          }

          let shimmer = 0;
          if (!reduce) {
            const dxSweep = nx - sweep;
            if (dxSweep > -0.18 && dxSweep < 0.18) {
              const cVal = Math.cos((dxSweep / 0.18) * (Math.PI / 2));
              shimmer = cVal * cVal * 0.25;
            }
          }

          let drawX = x;
          let drawY = y;
          let radius = 1.05 + glyphWeight * 2.35 + shimmer * 0.25 + waveVal * 0.82;
          let alpha = palette.baseAlpha + glyphWeight * (palette.activeAlpha - palette.baseAlpha) + shimmer * 0.035 + waveVal * 0.11;
          let hoverMix = Math.max(glyphWeight * (0.14 + shimmer * 0.55), waveVal * 0.26);

          if (!reduce && pointer.active > 0.005) {
            const pdx = x - pointer.x;
            const absPdx = Math.abs(pdx);
            const dist2 = pdx * pdx + pdy * pdy;
            if (dist2 < pointerRadiusSq) {
              const dist = Math.sqrt(dist2);
              const falloff = 1 - dist / pointerRadius;
              const smooth = falloff * falloff * (3 - 2 * falloff) * pointer.active;
              const push = Math.sin(falloff * Math.PI) * 5.4 * pointer.active;
              if (dist > 0.5) {
                drawX += (pdx / dist) * push;
                drawY += (pdy / dist) * push;
              }
              radius += smooth * 1.75;
              hoverMix = Math.max(hoverMix, smooth * 0.85);
              alpha += smooth * 0.42;
            }

            if (pointer.active > 0.01) {
              let axisMix = 0;
              if (absPdx < axisBand && absPdy < 260) {
                axisMix = Math.max(axisMix, (1 - absPdy / 260) * pointer.active);
              }
              if (absPdy < axisBand && absPdx < 260) {
                axisMix = Math.max(axisMix, (1 - absPdx / 260) * pointer.active);
              }
              if (axisMix > 0) {
                radius += axisMix * 0.45;
                alpha += axisMix * 0.14;
                hoverMix = Math.max(hoverMix, axisMix * 0.42);
              }
            }
          }

          if (!reduce && pointerTrail.length > 0) {
            for (let ti = 0; ti < pointerTrail.length; ti++) {
              const pt = pointerTrail[ti];
              const ptAge = now - pt.t;
              if (ptAge >= 0 && ptAge <= 420) {
                const tdx = x - pt.x;
                const tdy = y - pt.y;
                const td2 = tdx * tdx + tdy * tdy;
                if (td2 < trailRadiusSq) {
                  const td = Math.sqrt(td2);
                  const tf = (1 - td / trailRadius) * (1 - ptAge / 420);
                  radius += tf * 0.85;
                  alpha += tf * 0.18;
                  hoverMix = Math.max(hoverMix, tf * 0.55);
                }
              }
            }
          }

          if (!reduce && shockwaves.length > 0) {
            for (let k = 0; k < shockwaves.length; k++) {
              const sw = shockwaves[k];
              const age = now - sw.startedAt;
              if (age >= 0 && age <= 850) {
                const waveR = (age / 850) * maxDim * 0.65;
                const sdx = x - sw.x;
                const sdy = y - sw.y;
                const dSw = Math.sqrt(sdx * sdx + sdy * sdy);
                const ringDist = Math.abs(dSw - waveR);
                if (ringDist < 44) {
                  const ringFactor = (1 - ringDist / 44) * (1 - age / 850);
                  if (dSw > 0.5) {
                    drawX += (sdx / dSw) * ringFactor * 3.8;
                    drawY += (sdy / dSw) * ringFactor * 3.8;
                  }
                  radius += ringFactor * 1.4;
                  hoverMix = Math.max(hoverMix, ringFactor * 0.75);
                  alpha += ringFactor * 0.32;
                }
              }
            }
          }

          const srcRgb = glyphWeight > 0.15 ? palette.activeRgb : palette.baseRgb;
          let rOut: number = srcRgb[0];
          let gOut: number = srcRgb[1];
          let bOut: number = srcRgb[2];
          if (hoverMix > 0.02) {
            const mix = Math.min(1, hoverMix);
            rOut = Math.round(srcRgb[0] + (palette.hoverRgb[0] - srcRgb[0]) * mix);
            gOut = Math.round(srcRgb[1] + (palette.hoverRgb[1] - srcRgb[1]) * mix);
            bOut = Math.round(srcRgb[2] + (palette.hoverRgb[2] - srcRgb[2]) * mix);
          }

          ctx.fillStyle = `rgba(${rOut}, ${gOut}, ${bOut}, ${Math.min(0.92, alpha).toFixed(3)})`;
          ctx.beginPath();
          ctx.arc(drawX, drawY, radius, 0, Math.PI * 2);
          ctx.fill();
        }
      }
    };

    const startLoop = () => {
      if (unmounted || reducedMotionRef.current || document.visibilityState === "hidden" || rafId !== 0) return;
      rafId = window.requestAnimationFrame(scheduleFrame);
    };

    const scheduleFrame = (now: number) => {
      rafId = 0;
      if (unmounted) return;
      drawFrame(now);
      const hasInteractiveMotion =
        pointer.targetActive > 0
        || pointer.active > 0.005
        || pointerTrail.length > 0
        || shockwaves.length > 0;
      if (!reducedMotionRef.current && document.visibilityState !== "hidden" && hasInteractiveMotion) {
        rafId = window.requestAnimationFrame(scheduleFrame);
      }
    };

    paintStaticRef.current = () => {
      drawFrame(0);
    };

    const updatePointer = (event: PointerEvent) => {
      const rect = pane.getBoundingClientRect();
      const tx = event.clientX - rect.left;
      const ty = event.clientY - rect.top;
      if (!pointer.initialized || pointer.targetActive === 0) {
        pointer.x = tx;
        pointer.y = ty;
        pointer.initialized = true;
      }
      pointer.tx = tx;
      pointer.ty = ty;
      pointer.targetActive = 1;

      if (!reducedMotionRef.current) {
        const lastPt = pointerTrail.length > 0 ? pointerTrail[pointerTrail.length - 1] : null;
        const ddx = lastPt ? tx - lastPt.x : 999;
        const ddy = lastPt ? ty - lastPt.y : 999;
        if (ddx * ddx + ddy * ddy >= 100) {
          pointerTrail.push({ x: tx, y: ty, t: performance.now() });
          if (pointerTrail.length > 10) pointerTrail.shift();
        }
      }

      if (telemetryRef.current) {
        const gx = String(Math.max(0, Math.floor(tx / MATRIX_STEP))).padStart(2, "0");
        const gy = String(Math.max(0, Math.floor(ty / MATRIX_STEP))).padStart(2, "0");
        telemetryRef.current.textContent = t("auth.loginPage.matrixGridTelemetry", { x: gx, y: gy });
      }
      startLoop();
    };

    const handlePointerLeave = () => {
      pointer.targetActive = 0;
      if (telemetryRef.current) {
        telemetryRef.current.textContent = t("auth.loginPage.matrixIdleTelemetry");
      }
      startLoop();
    };

    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target instanceof Element ? event.target : null;
      if (target?.closest("button, a") || reducedMotionRef.current) return;
      const rect = pane.getBoundingClientRect();
      shockwaves.push({
        x: event.clientX - rect.left,
        y: event.clientY - rect.top,
        startedAt: performance.now(),
      });
      if (shockwaves.length > 3) shockwaves = shockwaves.slice(-3);
      startLoop();
    };

    const handleVisibilityChange = () => {
      if (document.visibilityState === "hidden" && rafId !== 0) {
        window.cancelAnimationFrame(rafId);
        rafId = 0;
      }
    };

    resizeCanvas();
    const observer = typeof ResizeObserver !== "undefined"
      ? new ResizeObserver(() => {
        resizeCanvas();
        drawFrame(0);
      })
      : null;
    observer?.observe(pane);

    pane.addEventListener("pointerenter", updatePointer);
    pane.addEventListener("pointermove", updatePointer);
    pane.addEventListener("pointerleave", handlePointerLeave);
    pane.addEventListener("pointerdown", handlePointerDown);
    document.addEventListener("visibilitychange", handleVisibilityChange);

    drawFrame(0);

    return () => {
      unmounted = true;
      paintStaticRef.current = null;
      if (rafId !== 0) window.cancelAnimationFrame(rafId);
      observer?.disconnect();
      pane.removeEventListener("pointerenter", updatePointer);
      pane.removeEventListener("pointermove", updatePointer);
      pane.removeEventListener("pointerleave", handlePointerLeave);
      pane.removeEventListener("pointerdown", handlePointerDown);
      document.removeEventListener("visibilitychange", handleVisibilityChange);
    };
  }, [reducedMotion, t]);

  useEffect(() => {
    if (reducedMotion) paintStaticRef.current?.();
  }, [reducedMotion, resolvedTheme]);

  return (
    <section
      ref={paneRef}
      aria-labelledby="fusion-intro"
      className="group/showcase relative isolate flex min-w-0 flex-col justify-between overflow-hidden border-r border-border-soft bg-surface-subtle/50 px-8 py-6 xl:px-12 xl:py-8 2xl:px-14"
    >
      <canvas ref={canvasRef} aria-hidden="true" className="pointer-events-none absolute inset-0 -z-10 block size-full" />

      <header className="flex min-h-9 items-center justify-between gap-4 border-b border-border-soft pb-3.5">
        <BrandLogo className="h-7 w-40 max-w-full" />
        <div className="flex flex-wrap items-center justify-end gap-2.5">
          <span
            ref={telemetryRef}
            className="inline-flex h-6 items-center rounded-full border border-border bg-surface-raised/70 px-2.5 font-mono text-3xs tracking-wider text-muted-foreground transition-colors group-hover/showcase:border-border-strong group-hover/showcase:text-console-secondary"
          >
            {t("auth.loginPage.matrixIdleTelemetry")}
          </span>
          <span className="inline-flex items-center gap-2 text-xs font-medium tracking-wide text-muted-foreground">
            <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-success ring-3 ring-success-soft" />
            <span>{t("auth.loginPage.yourAiEngineeringWorkspace")}</span>
          </span>
        </div>
      </header>

      <div className="flex flex-1 flex-col justify-center pt-6 pb-24 xl:pl-10 xl:pt-8 xl:pb-36 2xl:pl-16 2xl:pb-44">
        <div className="max-w-3xl">
          <p className="mb-5 inline-flex items-center gap-2.5 text-xs font-medium tracking-widest text-muted-foreground uppercase">
            <span aria-hidden="true" className="h-0.5 w-7 bg-agent" />SkyMythos
          </p>
          <h2 id="fusion-intro" className="text-balance text-3xl leading-tight font-semibold tracking-tight text-foreground xl:text-4xl xl:leading-tight 2xl:text-5xl 2xl:leading-tight">
            {t("auth.loginPage.showcaseHeadline")}
          </h2>
          <p className="mt-4 max-w-2xl text-pretty text-sm leading-7 text-console-secondary xl:mt-5 xl:text-base xl:leading-7 2xl:text-lg 2xl:leading-8">
            {t("auth.loginPage.showcaseDescription")}
          </p>
          <p className="mt-7 hidden text-xs text-muted-foreground xl:block">
            {t("auth.loginPage.showcaseInteractHint")}
          </p>
        </div>
      </div>
    </section>
  );
}
