import { useEffect, useMemo, useState } from "react";
import { ArrowRight, Clock, MessageSquare, PlugZap, Sparkles, Zap } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import { ConnectorBrandIcon } from "../../assets/connectors";
import type { MessageKey, Translator } from "../../lib/i18n";
import { cn } from "../../lib/utils";
import { AgentAvatarIcon } from "../agent-avatar-icon";
import { Button } from "../ui/button";
import { GuideOverlay, GuideQuestionPopup, type GuideStep } from "../ui/guide";
import { useI18n } from "../use-i18n";
import {
  getRouteGuideBlueprints,
  getSceneFrames,
  getSectionGuideSpec,
  getVisualStageConfig,
  PLATFORM_TOUR_BLUEPRINTS,
  resolveActiveBlueprints,
  resolveRouteGuideKey,
  resolveSafeTarget,
  resolveViewportSafePlacement,
  type AnimationScene,
  type GuideRouteKey,
  type GuideStepBlueprint,
  type SectionGuideId,
  type VisualStageIconKind,
  type VisualStageKind,
} from "./guide-catalog";

export type TourRequest =
  | { id: string; kind: "platform"; locationKey: string }
  | { id: string; kind: "page"; pathname: string; search: string; locationKey: string }
  | { id: string; kind: "section"; sectionId: SectionGuideId; locationKey: string };

function prefersReducedMotion(): boolean {
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
}

function VisualStageSourceIcon({ kind }: { kind: VisualStageIconKind }) {
  if (kind === "feishu") {
    return (
      <ConnectorBrandIcon
        provider="feishu"
        className="size-4 shrink-0"
        fallback={<MessageSquare className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
      />
    );
  }
  if (kind === "schedule") return <Clock className="size-4 shrink-0 text-info" aria-hidden="true" />;
  if (kind === "webhook") return <Zap className="size-4 shrink-0 text-warning" aria-hidden="true" />;
  if (kind === "mcp") return <PlugZap className="size-4 shrink-0 text-console-action" aria-hidden="true" />;
  if (kind === "skill") return <Sparkles className="size-4 shrink-0 text-console-action" aria-hidden="true" />;
  return <AgentAvatarIcon size={16} className="shrink-0" />;
}

function GuideVisualStage({
  stage,
  initialFrame = 0,
}: {
  stage: VisualStageKind;
  initialFrame?: number;
}) {
  const { t } = useI18n();
  const cfg = useMemo(() => getVisualStageConfig(stage, t), [stage, t]);
  const [idx, setIdx] = useState(initialFrame % 3);
  const [paused, setPaused] = useState(false);

  useEffect(() => {
    setIdx(initialFrame % 3);
  }, [stage, initialFrame]);

  useEffect(() => {
    if (paused || prefersReducedMotion()) return;
    const timer = window.setInterval(() => setIdx((prev) => (prev + 1) % 3), 2400);
    return () => window.clearInterval(timer);
  }, [paused, stage]);

  const current = cfg.frames[idx];

  return (
    <div
      data-slot="guide-visual-stage"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocusCapture={() => setPaused(true)}
      onBlurCapture={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) {
          setPaused(false);
        }
      }}
      className="rounded-2xl border border-border bg-surface-subtle px-5 pt-5 pb-4 select-none"
    >
      <div className="flex items-center justify-between gap-3 py-2">
        <div className="grid w-44 shrink-0 gap-2">
          {cfg.frames.map((frame, frameIdx) => {
            const active = frameIdx === idx;
            return (
              <Button
                key={frame.source}
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setIdx(frameIdx)}
                className={cn(
                  "h-9 w-full justify-start gap-2 rounded-xl border px-3 text-left text-xs",
                  active
                    ? "border-console-action bg-background font-semibold text-foreground shadow-xs hover:bg-background"
                    : "border-transparent bg-background/55 text-muted-foreground opacity-70 hover:bg-background/80 hover:opacity-100",
                )}
              >
                <VisualStageSourceIcon kind={frame.icon} />
                <span className="truncate">{frame.source}</span>
              </Button>
            );
          })}
        </div>

        <div className="relative h-0.5 w-6 shrink-0 rounded-full bg-border-strong">
          <span
            aria-hidden="true"
            className="absolute -top-1 right-0.5 size-2.5 rounded-full bg-console-action-fill motion-safe:animate-pulse"
          />
        </div>

        <div className="flex shrink-0 flex-col items-center gap-1.5 rounded-2xl border border-border bg-background px-4 py-3.5 shadow-xs">
          <AgentAvatarIcon size={28} className="shrink-0" />
          <span className="whitespace-nowrap text-xs font-semibold text-foreground">{cfg.centerTitle}</span>
          <span className="whitespace-nowrap rounded-full bg-success-soft px-2.5 py-0.5 text-2xs font-semibold text-success">
            {cfg.centerBadge}
          </span>
        </div>

        <div className="relative h-0.5 w-6 shrink-0 rounded-full bg-border-strong">
          <span
            aria-hidden="true"
            className="absolute -top-1 right-0.5 size-2.5 rounded-full bg-console-action-fill motion-safe:animate-pulse"
          />
        </div>

        <div className="min-w-0 flex-1">
          <div className="rounded-2xl border border-console-action bg-surface-selected px-4 py-3.5 text-xs font-semibold leading-5 text-console-action">
            {current.output}
          </div>
        </div>
      </div>

      <div className="mt-3 flex items-center justify-center gap-2">
        {cfg.frames.map((frame, frameIdx) => {
          const active = frameIdx === idx;
          return (
            <Button
              key={frame.source}
              type="button"
              variant="ghost"
              size="xs"
              aria-label={t("userGuide.animation.frameAria", { step: frameIdx + 1 })}
              onClick={() => setIdx(frameIdx)}
              className={cn(
                "h-2 min-h-2 rounded-full p-0 transition-all",
                active ? "w-6 bg-console-action-fill hover:bg-console-action-fill" : "w-2 bg-border-strong hover:bg-muted-foreground",
              )}
            />
          );
        })}
      </div>
    </div>
  );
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
  onJump: (jumpPath: string) => void,
): GuideStep[] {
  return blueprints.map((bp, index) => {
    const placement =
      bp.mode === "dialog" || index !== activeIndex
        ? bp.placement
        : resolveViewportSafePlacement(resolveSafeTarget(bp.selector), bp.placement);

    if (bp.visualStage) {
      return {
        element: () => document.body,
        mode: "dialog",
        placement: "center",
        title: t(bp.titleKey),
        body: (
          <div className="w-[min(38rem,calc(100vw-4rem))] max-w-full space-y-3 pt-1">
            <GuideVisualStage stage={bp.visualStage} initialFrame={bp.initialFrame} />
            <p className="text-sm leading-6 text-muted-foreground">{t(bp.descKey)}</p>
            {(bp.contrastTagKey || (bp.jumpLabelKey && bp.jumpPath)) && (
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs">
                {bp.contrastTagKey && (
                  <span className="inline-flex min-h-6 items-center rounded-md border border-border bg-surface-subtle px-2.5 py-0.5 font-medium text-foreground">
                    {t(bp.contrastTagKey)}
                  </span>
                )}
                {bp.jumpLabelKey && bp.jumpPath && (
                  <Button
                    type="button"
                    variant="link"
                    size="inline"
                    data-slot="guide-contrast-jump"
                    onClick={() => onJump(bp.jumpPath!)}
                  >
                    {t(bp.jumpLabelKey)}
                  </Button>
                )}
              </div>
            )}
          </div>
        ),
      };
    }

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
          {!bp.compactPopup && <GuideMicroAnimation scene={bp.scene} initialFrame={bp.initialFrame} />}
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
  const location = useLocation();
  const navigate = useNavigate();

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
    const handleJump = (jumpPath: string) => {
      const wsMatch = /^\/w\/([^/]+)/.exec(location.pathname);
      const target = wsMatch ? `/w/${wsMatch[1]}/${jumpPath}` : `/${jumpPath}`;
      onClose();
      navigate(target);
    };
    return buildSteps(blueprints, t, currentStep, handleJump);
  }, [blueprints, currentStep, location.pathname, navigate, onClose, t]);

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
          <Button type="button" variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
            {t("userGuide.action.close")}
          </Button>
          <Button
            type="button"
            size="sm"
            data-section-start-guide={sectionId}
            onClick={() => {
              onOpenChange(false);
              onStartSection(sectionId);
            }}
          >
            <span>{t("userGuide.action.startSection")}</span>
          </Button>
        </div>
      </div>
    </GuideQuestionPopup>
  );
}
