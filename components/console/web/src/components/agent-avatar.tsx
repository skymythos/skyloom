import { useEffect, useRef, useState, type RefObject } from "react";
import { cn } from "../lib/utils";
import { useInteractionInactive } from "./ui/interaction-boundary";

export type AvatarIdentity = "agent" | "assistant";

export const agentAvatarStates = [
  "idle",
  "connecting",
  "thinking",
  "searching",
  "working",
  "speaking",
  "listening",
  "success",
  "error",
] as const;

export type AgentAvatarState = (typeof agentAvatarStates)[number];

export const agentAvatarAnimation: Record<AgentAvatarState, string> = {
  idle: "idle",
  connecting: "waking",
  thinking: "thinking",
  searching: "searching",
  working: "working",
  speaking: "excited",
  listening: "listening",
  success: "happy",
  error: "sad",
};

type AgentAvatarProps = {
  identity?: AvatarIdentity;
  state?: AgentAvatarState;
  size?: number | string;
  className?: string;
  label?: string;
  animated?: boolean;
};

type AvatarVisibilityListener = (inView: boolean) => void;
let activeObserverCtor: typeof IntersectionObserver | undefined;
let activeObserver: IntersectionObserver | undefined;
const observerListeners = new Map<Element, AvatarVisibilityListener>();

function observeAvatarOnscreen(element: Element, onChange: AvatarVisibilityListener): () => void {
  const ObserverCtor = typeof IntersectionObserver === "function" ? IntersectionObserver : undefined;
  if (!ObserverCtor) return () => {};
  if (!activeObserver || activeObserverCtor !== ObserverCtor) {
    activeObserver?.disconnect();
    observerListeners.clear();
    activeObserverCtor = ObserverCtor;
    activeObserver = new ObserverCtor((entries) => {
      for (const entry of entries) {
        observerListeners.get(entry.target)?.(entry.isIntersecting);
      }
    });
  }
  observerListeners.set(element, onChange);
  activeObserver.observe(element);
  return () => {
    if (observerListeners.get(element) === onChange) {
      observerListeners.delete(element);
    }
    activeObserver?.unobserve?.(element);
    if (observerListeners.size === 0 && activeObserver) {
      activeObserver.disconnect();
      activeObserver = undefined;
      activeObserverCtor = undefined;
    }
  };
}

function useAvatarOnscreen(host: RefObject<HTMLSpanElement | null>, enabled: boolean) {
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === "undefined");
  useEffect(() => {
    if (!enabled || !host.current || typeof IntersectionObserver === "undefined") return;
    return observeAvatarOnscreen(host.current, setVisible);
  }, [enabled, host]);
  return visible;
}

function useDocumentVisible(enabled: boolean) {
  const [visible, setVisible] = useState(() => typeof document === "undefined" || document.visibilityState !== "hidden");
  useEffect(() => {
    if (!enabled || typeof document === "undefined") return;
    const sync = () => setVisible(document.visibilityState !== "hidden");
    sync();
    document.addEventListener("visibilitychange", sync);
    return () => document.removeEventListener("visibilitychange", sync);
  }, [enabled]);
  return visible;
}

export const ACTIVE_ANIMATION_STATES: ReadonlySet<AgentAvatarState> = new Set([
  "connecting",
  "thinking",
  "searching",
  "working",
  "speaking",
  "listening",
]);

export function useAvatarMotionActive(host: RefObject<HTMLElement | null>, shouldAnimate: boolean): boolean {
  const inactive = useInteractionInactive();
  const onscreen = useAvatarOnscreen(host as RefObject<HTMLSpanElement | null>, shouldAnimate && !inactive);
  const pageVisible = useDocumentVisible(shouldAnimate && !inactive);
  return shouldAnimate && !inactive && onscreen && pageVisible;
}

function AvatarEyes({ eyeColor, eyeY, eyeH, state }: { eyeColor: string; eyeY: number; eyeH: number; state: AgentAvatarState }) {
  if (state === "success") {
    return (
      <g data-part="eyes" fill="none" stroke={eyeColor} strokeWidth={11.5} strokeLinecap="round">
        <path data-part="eye-l" d="M -39 2 Q -23 -20 -7 2" />
        <path data-part="eye-r" d="M 7 2 Q 23 -20 39 2" />
      </g>
    );
  }
  if (state === "error") {
    return (
      <g data-part="eyes" fill={eyeColor}>
        <rect data-part="eye-l" x={-34} y={eyeY + 12} width={21} height={32} rx={10.5} transform="rotate(-10 -23 -4)" />
        <rect data-part="eye-r" x={12} y={eyeY + 6} width={22} height={44} rx={11} transform="rotate(10 23 -4)" />
      </g>
    );
  }
  return (
    <g data-part="eyes" fill={eyeColor}>
      <rect data-part="eye-l" x={-34} y={eyeY} width={22} height={eyeH} rx={11} />
      <rect data-part="eye-r" x={12} y={eyeY} width={22} height={eyeH} rx={11} />
    </g>
  );
}

/** 渲染纯平哑光 Agent / Assistant SVG 头像，仅在入屏、激活且页面可见时启用活跃状态动画。 */
export function AgentAvatar({ identity = "agent", state = "idle", size = 20, className, label, animated = true }: AgentAvatarProps) {
  const host = useRef<HTMLSpanElement>(null);
  const shouldAnimate = animated && ACTIVE_ANIMATION_STATES.has(state);
  const animate = useAvatarMotionActive(host, shouldAnimate);
  const isAssistant = identity === "assistant";
  const eyeColor = isAssistant ? "#111316" : "#ffffff";
  const eyeY = isAssistant ? -28 : -32;
  const eyeH = isAssistant ? 48 : 56;
  const animatedValue = animate ? "true" : "false";

  return (
    <span
      ref={host}
      className={cn("inline-flex shrink-0 items-center justify-center leading-none [&>.fusion-avatar]:block", className)}
      data-animation={agentAvatarAnimation[state]}
      data-state={state}
      data-avatar-identity={identity}
      data-animated={animatedValue}
      aria-hidden={label ? undefined : true}
    >
      <span
        className="fusion-avatar"
        data-state={state}
        data-animated={animatedValue}
        data-anim={animate ? state : undefined}
        role={label ? "img" : undefined}
        aria-label={label || undefined}
      >
        <svg className="fusion-avatar-svg block overflow-visible" width={size} height={size} viewBox="-120 -120 240 240" aria-hidden="true">
          <g data-part="body">
            {isAssistant ? (
              <rect x={-94} y={-94} width={188} height={188} rx={54} fill="#e65c5c" data-part="head" />
            ) : (
              <circle cx={0} cy={0} r={102} fill="#000000" data-part="head" />
            )}
            <g data-part="face">
              <AvatarEyes eyeColor={eyeColor} eyeY={eyeY} eyeH={eyeH} state={state} />
            </g>
          </g>
        </svg>
      </span>
    </span>
  );
}

export { AgentAvatarIcon } from "./agent-avatar-icon";

export function AssistantAvatar(props: Omit<AgentAvatarProps, "identity">) {
  return <AgentAvatar {...props} identity="assistant" />;
}
