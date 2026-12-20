import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { Translator } from "../lib/i18n";
import { onboardingKey, getOnboardingState, saveOnboardingState, type OnboardingState } from "../lib/onboarding-api";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Popover, PopoverAnchor, PopoverContent } from "./ui/popover";

const steps = [
  { target: "assistant", title: "shell.coreFeatureTour.assistantTitle", description: "shell.coreFeatureTour.assistantDescription" },
  { target: "knowledge", title: "shell.coreFeatureTour.knowledgeTitle", description: "shell.coreFeatureTour.knowledgeDescription" },
  { target: "marketplace", title: "shell.coreFeatureTour.marketplaceTitle", description: "shell.coreFeatureTour.marketplaceDescription" },
  { target: "connectors", title: "shell.coreFeatureTour.connectorsTitle", description: "shell.coreFeatureTour.connectorsDescription" },
  { target: "sandbox", title: "shell.coreFeatureTour.sandboxTitle", description: "shell.coreFeatureTour.sandboxDescription" },
] as const;
const highlightClasses = ["ring-2", "ring-ring", "ring-inset"] as const;
const popoverTransitionClasses = ["transition-transform", "duration-300", "ease-out", "motion-reduce:transition-none"] as const;

type SaveAction = "complete-tour" | "dismiss-tour";

function isRevisionConflict(error: unknown) {
  return Boolean(error && typeof error === "object" && "status" in error && error.status === 409);
}

function useTourPersistence(userId: string, setClosedByUser: (value: boolean) => void, setSaveError: (value: "failed" | "conflict" | null) => void) {
  const queryClient = useQueryClient();
  const queryKey = onboardingKey(userId);
  const onboarding = useQuery({ queryKey, queryFn: getOnboardingState, enabled: Boolean(userId), retry: false });
  const save = useMutation({
    mutationFn: ({ action }: { action: SaveAction }) => {
      const current = queryClient.getQueryData<OnboardingState>(queryKey);
      if (!current) throw new Error("onboarding state unavailable");
      return saveOnboardingState(action, current.revision);
    },
    onSuccess: (next) => {
      queryClient.setQueryData(queryKey, next);
      setClosedByUser(true);
      setSaveError(null);
    },
    onError: async (error) => {
      setSaveError(isRevisionConflict(error) ? "conflict" : "failed");
      if (isRevisionConflict(error)) await onboarding.refetch();
    },
  });
  return { onboarding, save };
}

function useTourAnchor(open: boolean, stepIndex: number) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const [targetMissing, setTargetMissing] = useState(false);
  const activeHighlight = useRef<{ element: HTMLElement; addedClasses: string[] } | null>(null);
  useEffect(() => {
    if (!open) return;
    let stopped = false;
    let observer: MutationObserver | undefined;
    let timeout: number | undefined;
    const clearHighlight = () => {
      const previous = activeHighlight.current;
      if (!previous) return;
      for (const className of previous.addedClasses) previous.element.classList.remove(className);
      activeHighlight.current = null;
    };
    const locate = () => {
      if (stopped) return false;
      const target = document.querySelector<HTMLElement>(`[data-tour="${steps[stepIndex].target}"]`);
      if (!target) return false;
      clearHighlight();
      const added = highlightClasses.filter((className) => !target.classList.contains(className));
      target.classList.add(...added);
      activeHighlight.current = { element: target, addedClasses: added };
      setAnchor(target);
      setTargetMissing(false);
      const reducedMotion = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
      target.scrollIntoView?.({ behavior: reducedMotion ? "auto" : "smooth", block: "nearest", inline: "nearest" });
      observer?.disconnect();
      if (timeout !== undefined) window.clearTimeout(timeout);
      return true;
    };
    setAnchor(null);
    setTargetMissing(false);
    clearHighlight();
    if (!locate()) {
      observer = new MutationObserver(() => { locate(); });
      observer.observe(document.documentElement, { childList: true, subtree: true });
      timeout = window.setTimeout(() => {
        if (!locate()) setTargetMissing(true);
        observer?.disconnect();
      }, 1200);
    }
    return () => {
      stopped = true;
      observer?.disconnect();
      if (timeout !== undefined) window.clearTimeout(timeout);
      clearHighlight();
      setAnchor(null);
    };
  }, [open, stepIndex]);
  return { anchor, targetMissing };
}

function usePopoverWrapperTransition(contentElement: HTMLDivElement | null) {
  useEffect(() => {
    const wrapper = contentElement?.closest<HTMLElement>("[data-radix-popper-content-wrapper]");
    if (!wrapper) return;
    const added = popoverTransitionClasses.filter((className) => !wrapper.classList.contains(className));
    let settleFrame = 0;
    let enableFrame = 0;
    settleFrame = window.requestAnimationFrame(() => {
      enableFrame = window.requestAnimationFrame(() => wrapper.classList.add(...added));
    });
    return () => {
      window.cancelAnimationFrame(settleFrame);
      window.cancelAnimationFrame(enableFrame);
      for (const className of added) wrapper.classList.remove(className);
    };
  }, [contentElement]);
}

function TourDialog({ t, stepIndex, targetMissing, saveError, savePending, retryAction, onSave, onClose, onPrevious, onNext, anchor, }: {
  t: Translator; stepIndex: number; targetMissing: boolean; saveError: "failed" | "conflict" | null; savePending: boolean;
  retryAction: SaveAction; onSave: (action: SaveAction) => void; onClose: () => void; onPrevious: () => void; onNext: () => void; anchor: HTMLElement | null;
}) {
  const headingId = useId();
  const descriptionId = useId();
  const openingFocusGuard = useRef(true);
  const [contentElement, setContentElement] = useState<HTMLDivElement | null>(null);
  const step = steps[stepIndex];
  const virtualRef = useMemo(() => ({ current: anchor }), [anchor]);
  usePopoverWrapperTransition(contentElement);
  useEffect(() => {
    openingFocusGuard.current = true;
    const frame = window.requestAnimationFrame(() => { openingFocusGuard.current = false; });
    return () => window.cancelAnimationFrame(frame);
  }, []);
  return <Popover open onOpenChange={(nextOpen) => { if (!nextOpen) onClose(); }}>
    <PopoverAnchor virtualRef={virtualRef} />
    <PopoverContent ref={setContentElement} role="dialog" aria-labelledby={headingId} aria-describedby={descriptionId} side={stepIndex >= 3 ? "right" : "bottom"} align="start" className="grid w-80 gap-3 p-4 shadow-lg motion-reduce:transition-none" onEscapeKeyDown={(event) => { event.preventDefault(); onSave("dismiss-tour"); }} onFocusOutside={(event) => { if (openingFocusGuard.current) { event.preventDefault(); openingFocusGuard.current = false; } }} onCloseAutoFocus={(event) => {
      event.preventDefault();
      const fallback = document.querySelector<HTMLElement>('[data-tour="assistant"]');
      const focusTarget = anchor?.isConnected ? anchor : fallback;
      focusTarget?.focus({ preventScroll: true });
    }}>
      <div className="grid gap-1">
        <p className="text-2xs text-muted-foreground">{t("shell.coreFeatureTour.stepCount", { current: stepIndex + 1, total: steps.length })}</p>
        <h2 id={headingId} className="text-sm font-semibold">{t(step.title)}</h2>
        <p id={descriptionId} className="text-xs leading-5 text-muted-foreground">{t(step.description)}</p>
      </div>
      {targetMissing && <p className="rounded-md bg-muted p-2 text-xs leading-5 text-muted-foreground" role="status">{t("shell.coreFeatureTour.targetUnavailable")}</p>}
      {saveError && <div className="grid gap-2" role="alert"><p className="text-xs leading-5 text-destructive">{t(saveError === "conflict" ? "shell.coreFeatureTour.revisionChanged" : "shell.coreFeatureTour.saveFailed")}</p><Button type="button" variant="outline" size="sm" disabled={savePending} onClick={() => onSave(retryAction)}>{t("shell.coreFeatureTour.retry")}</Button></div>}
      <div className="flex items-center gap-2">
        <Button type="button" variant="ghost" size="sm" disabled={stepIndex === 0 || savePending} onClick={onPrevious}>{t("shell.coreFeatureTour.previous")}</Button>
        <span className="ml-auto" />
        {stepIndex < steps.length - 1 ? <Button type="button" size="sm" disabled={savePending} onClick={onNext}>{t("shell.coreFeatureTour.next")}</Button> : <Button type="button" size="sm" disabled={savePending} onClick={() => onSave("complete-tour")}>{t("shell.coreFeatureTour.complete")}</Button>}
        <Button type="button" variant="ghost" size="sm" disabled={savePending} onClick={() => onSave("dismiss-tour")}>{t("shell.coreFeatureTour.skip")}</Button>
      </div>
    </PopoverContent>
  </Popover>;
}

/** 首次设置后的功能介绍；完成和跳过均按服务端 revision 保存。 */
export function CoreFeatureTour({ userId, workspaceId }: { userId: string; workspaceId: string }) {
  const { t } = useI18n();
  const [stepIndex, setStepIndex] = useState(0);
  const [closedByUser, setClosedByUser] = useState(false);
  const [saveError, setSaveError] = useState<"failed" | "conflict" | null>(null);
  const { onboarding, save } = useTourPersistence(userId, setClosedByUser, setSaveError);
  const automaticOpen = Boolean(onboarding.data?.setupCompleted && !onboarding.data.tourCompleted && !onboarding.data.tourDismissed);
  const open = Boolean(userId && workspaceId && automaticOpen && !closedByUser);
  const { anchor, targetMissing } = useTourAnchor(open, stepIndex);
  if (!userId || !workspaceId || !open) return null;
  const saveAction = (action: SaveAction) => {
    setSaveError(null);
    save.mutate({ action });
  };
  return <TourDialog t={t} stepIndex={stepIndex} targetMissing={targetMissing} saveError={saveError} savePending={save.isPending} retryAction={save.variables?.action ?? "complete-tour"} onSave={saveAction} onClose={() => setClosedByUser(true)} onPrevious={() => setStepIndex((current) => Math.max(0, current - 1))} onNext={() => setStepIndex((current) => Math.min(steps.length - 1, current + 1))} anchor={anchor} />;
}
