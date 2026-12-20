import { useEffect, useMemo, useState } from "react";
import { ArrowRight, Sparkles } from "lucide-react";
import type { MessageKey, Translator } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { GuideOverlay, GuideQuestionPopup, type GuideStep } from "../ui/guide";
import {
  getRouteGuideBlueprints,
  getSceneFrames,
  getSectionGuideSpec,
  PLATFORM_TOUR_BLUEPRINTS,
  resolveActiveBlueprints,
  resolveRouteGuideKey,
  resolveSafeTarget,
  resolveViewportSafePlacement,
  type AnimationScene,
  type GuideRouteKey,
  type GuideStepBlueprint,
  type SectionGuideId,
} from "./guide-catalog";

export type TourRequest =
  | { id: string; kind: "platform"; locationKey: string }
  | { id: string; kind: "page"; pathname: string; search: string; locationKey: string }
  | { id: string; kind: "section"; sectionId: SectionGuideId; locationKey: string };

function prefersReducedMotion(): boolean {
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
}

function GuideCuesRow({ cues, t }: { cues?: readonly MessageKey[]; t: Translator }) {
  if (!cues?.length) return null;
  return (
    <div data-slot="guide-cues" className="flex flex-wrap items-center gap-1 pt-0.5">
      {cues.map((key) => (
        <span
          key={key}
          className="inline-flex items-center rounded-sm border border-border bg-surface-subtle px-1.5 py-0.5 text-2xs font-medium text-foreground"
        >
          {t(key)}
        </span>
      ))}
    </div>
  );
}

function GuideMicroAnimation({
  scene,
  initialFrame = 0,
}: {
  scene: AnimationScene;
  initialFrame?: number;
}) {
  const { t } = useI18n();
  const frames = useMemo(() => getSceneFrames(scene, t), [scene, t]);
  const [idx, setIdx] = useState(initialFrame % 3);
  const [paused, setPaused] = useState(false);

  useEffect(() => {
    setIdx(initialFrame % 3);
  }, [scene, initialFrame]);

  useEffect(() => {
    if (paused || prefersReducedMotion()) return;
    const timer = window.setInterval(() => setIdx((prev) => (prev + 1) % 3), 2400);
    return () => window.clearInterval(timer);
  }, [paused, scene]);

  const active = frames[idx];

  return (
    <div
      data-slot="guide-micro-animation"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocusCapture={() => setPaused(true)}
      onBlurCapture={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
          setPaused(false);
        }
      }}
      className="mt-2 rounded-lg border border-border-soft bg-surface-subtle p-2.5 text-xs"
    >
      <div className="mb-2 flex items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
          <span className="size-1.5 rounded-full bg-console-action" aria-hidden="true" />
          {t("userGuide.animation.badge")}
        </span>
        <div className="flex items-center gap-1">
          {frames.map((frame, frameIdx) => {
            const selected = frameIdx === idx;
            return (
              <Button
                key={frame.label}
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setIdx(frameIdx)}
                aria-label={t("userGuide.animation.frameAria", { step: frameIdx + 1 })}
                className={cn(
                  "h-5 min-w-5 rounded px-1.5 text-2xs",
                  selected
                    ? "bg-console-action-fill font-semibold text-accent-foreground hover:bg-console-action-fill-hover hover:text-accent-foreground"
                    : "bg-surface-raised text-muted-foreground hover:text-foreground",
                )}
              >
                {frameIdx + 1}
              </Button>
            );
          })}
        </div>
      </div>

      <div className="flex items-center gap-1">
        {frames.map((frame, frameIdx) => {
          const isCurrent = frameIdx === idx;
          return (
            <div key={frame.label} className="flex min-w-0 flex-1 items-center gap-1">
              <div
                className={cn(
                  "min-w-0 flex-1 truncate rounded-md border px-2 py-1 text-center transition-colors",
                  isCurrent
                    ? "border-console-focus bg-surface-selected font-medium text-console-action shadow-xs"
                    : "border-border-soft bg-surface-raised text-muted-foreground",
                )}
                title={frame.label}
              >
                {frame.chip}
              </div>
              {frameIdx < frames.length - 1 && (
                <ArrowRight className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
              )}
            </div>
          );
        })}
      </div>

      <p className="mt-2 line-clamp-2 text-xs leading-snug text-muted-foreground">
        <span className="font-medium text-foreground">{active.label}: </span>
        {active.caption}
      </p>
    </div>
  );
}

function buildSteps(
  blueprints: readonly GuideStepBlueprint[],
  t: Translator,
  activeIndex: number,
): GuideStep[] {
  return blueprints.map((bp, index) => {
    const placement =
      bp.mode === "dialog" || index !== activeIndex
        ? bp.placement
        : resolveViewportSafePlacement(resolveSafeTarget(bp.selector), bp.placement);

    return {
      element: bp.mode === "dialog" ? () => document.body : () => resolveSafeTarget(bp.selector),
      mode: bp.mode,
      placement,
      highlightPadding: bp.highlightPadding,
      title: t(bp.titleKey),
      body: (
        <div className="w-72 max-w-full space-y-1.5">
          <p className="text-xs leading-relaxed text-muted-foreground">{t(bp.descKey)}</p>
          <GuideCuesRow cues={bp.cues} t={t} />
          <GuideMicroAnimation scene={bp.scene} initialFrame={bp.initialFrame} />
        </div>
      ),
    };
  });
}

export function UserGuideTourOverlay({
  request,
  currentStep,
  onStepChange,
  onClose,
}: {
  request: TourRequest;
  currentStep: number;
  onStepChange: (next: number) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const blueprints = useMemo(() => {
    if (request.kind === "platform") return resolveActiveBlueprints(PLATFORM_TOUR_BLUEPRINTS);
    if (request.kind === "page") {
      const routeKey: GuideRouteKey = resolveRouteGuideKey(request.pathname, request.search);
      return resolveActiveBlueprints(getRouteGuideBlueprints(routeKey));
    }
    return resolveActiveBlueprints(getSectionGuideSpec(request.sectionId, t).steps);
  }, [request, t]);

  const activeSteps = useMemo(() => {
    if (currentStep < 0) return [];
    return buildSteps(blueprints, t, currentStep);
  }, [blueprints, currentStep, t]);

  if (currentStep < 0 || activeSteps.length === 0) return null;

  return (
    <GuideOverlay
      key={request.id}
      current={currentStep}
      steps={activeSteps}
      prevLabel={t("userGuide.action.prev")}
      nextLabel={t("userGuide.action.next")}
      skipLabel={t("userGuide.action.skip")}
      finishLabel={t("userGuide.action.finish")}
      onChange={(next) => {
        if (next < 0) onClose();
        else onStepChange(next);
      }}
      onFinish={onClose}
      onSkip={onClose}
    />
  );
}

export function UserGuideSectionPopup({
  sectionId,
  open,
  onOpenChange,
  onStartSection,
}: {
  sectionId: SectionGuideId;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onStartSection: (sectionId: SectionGuideId) => void;
}) {
  const { t } = useI18n();
  const spec = getSectionGuideSpec(sectionId, t);

  return (
    <GuideQuestionPopup
      open={open}
      onOpenChange={onOpenChange}
      triggerId={sectionId}
      ariaLabel={t("userGuide.trigger.sectionAria", { title: spec.title })}
    >
      <div className="w-80 max-w-full space-y-2 p-1 text-xs text-foreground">
        <div className="flex items-center gap-1.5 font-semibold text-foreground">
          <Sparkles className="size-3.5 shrink-0 text-console-action" aria-hidden="true" />
          <span>{spec.title}</span>
        </div>
        <p className="leading-relaxed text-muted-foreground">{spec.summary}</p>
        <GuideMicroAnimation scene={spec.scene} initialFrame={spec.initialFrame} />
        <div className="flex items-center justify-end gap-2 pt-1">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => onOpenChange(false)}
            className="h-7 px-2 text-xs text-muted-foreground"
          >
            {t("userGuide.action.close")}
          </Button>
          <Button
            type="button"
            variant="default"
            size="sm"
            data-section-start-guide={sectionId}
            onClick={() => {
              onOpenChange(false);
              window.setTimeout(() => onStartSection(sectionId), 60);
            }}
            className="h-7 gap-1 px-2.5 text-xs"
          >
            <span>{t("userGuide.action.startSection")}</span>
            <ArrowRight className="size-3.5" aria-hidden="true" />
          </Button>
        </div>
      </div>
    </GuideQuestionPopup>
  );
}
