import { useEffect, useMemo, useRef, type ReactNode } from "react";
import { HelpCircle } from "lucide-react";
import { Guide as TDesignGuide, Popup as TDesignPopup, type GuideStep } from "tdesign-react";
import { cn } from "../../lib/utils";

export type { GuideStep };

const GUIDE_POPUP_MODIFIERS = [
  {
    name: "flip",
    options: {
      padding: 16,
      fallbackPlacements: ["bottom", "top", "right", "left", "bottom-start", "bottom-end"],
    },
  },
  {
    name: "preventOverflow",
    options: {
      mainAxis: true,
      altAxis: true,
      tether: false,
      padding: 16,
    },
  },
];

const GUIDE_POPPER_OPTIONS = {
  strategy: "fixed",
  modifiers: GUIDE_POPUP_MODIFIERS,
};

function focusGuideContainer(): boolean {
  const container = document.querySelector<HTMLElement>(".t-guide__tooltip, .t-guide__dialog");
  if (!container) return false;
  if (container.contains(document.activeElement)) return true;
  const preferred =
    container.querySelector<HTMLElement>(".t-guide__next:not([disabled]), .t-guide__finish:not([disabled])") ??
    container.querySelector<HTMLElement>("button:not([disabled]), [tabindex]:not([tabindex='-1'])");
  if (!preferred) return false;
  preferred.focus({ preventScroll: true });
  return true;
}

/** 封装 TDesign Guide 全屏聚光灯/对话框流程，保留主题层、视口防裁切与键盘焦点合同。 */
export function GuideOverlay({
  current,
  steps,
  prevLabel,
  nextLabel,
  skipLabel,
  finishLabel,
  onChange,
  onFinish,
  onSkip,
}: {
  current: number;
  steps: GuideStep[];
  prevLabel: string;
  nextLabel: string;
  skipLabel: string;
  finishLabel: string;
  onChange: (next: number) => void;
  onFinish: () => void;
  onSkip: () => void;
}) {
  const openerRef = useRef<HTMLElement | null>(null);
  const onSkipRef = useRef(onSkip);
  onSkipRef.current = onSkip;

  const enhancedSteps = useMemo<GuideStep[]>(
    () =>
      steps.map((step) => {
        if (step.mode === "dialog") return step;
        const existingPopper = (step.popupProps?.popperOptions as Record<string, unknown> | undefined) ?? {};
        return {
          ...step,
          popupProps: {
            ...step.popupProps,
            popperOptions: {
              ...GUIDE_POPPER_OPTIONS,
              ...existingPopper,
              modifiers: Array.isArray(existingPopper.modifiers)
                ? existingPopper.modifiers
                : GUIDE_POPUP_MODIFIERS,
            },
          },
        };
      }),
    [steps],
  );

  // 记录打开前焦点元素，卸载关闭后回焦触发入口。
  useEffect(() => {
    const active = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    openerRef.current = active && active !== document.body ? active : null;
    return () => {
      const fallback = document.querySelector<HTMLElement>('[data-guide-toggle="page"]');
      const target = openerRef.current?.isConnected ? openerRef.current : fallback;
      target?.focus({ preventScroll: true });
    };
  }, []);

  // 打开或切步后把焦点移入引导浮层内，避免焦点悬空在遮罩之后。
  useEffect(() => {
    if (current < 0) return undefined;
    let timer = 0;
    const frame = window.requestAnimationFrame(() => {
      if (!focusGuideContainer()) {
        timer = window.setTimeout(() => {
          focusGuideContainer();
        }, 60);
      }
    });
    return () => {
      window.cancelAnimationFrame(frame);
      window.clearTimeout(timer);
    };
  }, [current]);

  // 顶层 Escape 关闭导览。
  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      event.preventDefault();
      event.stopPropagation();
      onSkipRef.current();
    };
    document.addEventListener("keydown", handleKeyDown, true);
    return () => document.removeEventListener("keydown", handleKeyDown, true);
  }, []);

  // 内部滚动容器发生滚动时同步通知 TDesign Guide 刷新高亮层与浮层坐标。
  useEffect(() => {
    let rafId = 0;
    const handleScroll = () => {
      if (rafId) return;
      rafId = window.requestAnimationFrame(() => {
        rafId = 0;
        window.dispatchEvent(new Event("resize"));
      });
    };
    document.addEventListener("scroll", handleScroll, true);
    return () => {
      document.removeEventListener("scroll", handleScroll, true);
      if (rafId) window.cancelAnimationFrame(rafId);
    };
  }, []);

  return (
    <div
      data-slot="guide"
      className="[&_.t-guide__dialog]:w-[min(41rem,calc(100vw-2rem))]! [&_.t-guide__dialog]:max-w-none!"
    >
      <TDesignGuide
        current={current}
        steps={enhancedSteps}
        showOverlay
        highlightPadding={6}
        prevButtonProps={{ content: prevLabel, variant: "outline" }}
        nextButtonProps={{ content: nextLabel, theme: "primary" }}
        skipButtonProps={{ content: skipLabel, variant: "outline" }}
        finishButtonProps={{ content: finishLabel, theme: "primary" }}
        onChange={(next) => onChange(next)}
        onFinish={onFinish}
        onSkip={onSkip}
      />
    </div>
  );
}

/** 区块与工具栏旁的 ? 动态说明气泡，点击展开 TDesign Popup，支持视口防裁切与 Escape 回焦。 */
export function GuideQuestionPopup({
  open,
  onOpenChange,
  ariaLabel,
  triggerId,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  ariaLabel: string;
  triggerId: string;
  children: ReactNode;
}) {
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const onOpenChangeRef = useRef(onOpenChange);
  onOpenChangeRef.current = onOpenChange;

  useEffect(() => {
    if (!open) return undefined;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      event.preventDefault();
      event.stopPropagation();
      onOpenChangeRef.current(false);
      triggerRef.current?.focus({ preventScroll: true });
    };
    document.addEventListener("keydown", handleKeyDown, true);
    return () => document.removeEventListener("keydown", handleKeyDown, true);
  }, [open]);

  return (
    <TDesignPopup
      visible={open}
      onVisibleChange={onOpenChange}
      trigger="click"
      showArrow
      placement="bottom-left"
      popperOptions={GUIDE_POPPER_OPTIONS}
      destroyOnClose
      content={<div data-slot="guide-question-popup">{children}</div>}
    >
      <button
        ref={triggerRef}
        type="button"
        data-slot="guide-question-trigger"
        data-section-guide-trigger={triggerId}
        aria-label={ariaLabel}
        aria-expanded={open}
        className={cn(
          "inline-flex size-5 shrink-0 items-center justify-center rounded-full border text-xs transition-colors",
          open
            ? "border-console-focus bg-surface-selected text-console-action"
            : "border-border bg-surface-subtle text-muted-foreground hover:border-console-focus/50 hover:text-foreground",
        )}
      >
        <HelpCircle className="size-3.5" aria-hidden="true" />
      </button>
    </TDesignPopup>
  );
}
