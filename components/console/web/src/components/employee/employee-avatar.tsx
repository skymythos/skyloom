import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import {
  ACTIVE_ANIMATION_STATES,
  AgentAvatar,
  agentAvatarAnimation,
  useAvatarMotionActive,
  type AgentAvatarState,
} from "../agent-avatar";
import { cn } from "../../lib/utils";
import type { Employee } from "../../store/colleague-store";
import { employeeBodySvgPath, employeeShapeEyeOffsetY } from "./avatar/geometry";
import {
  employeeAvatarColorNames,
  employeeAvatarColorPalette,
  employeeAvatarMaterialNames,
  employeeAvatarPresets,
  employeeAvatarShapeNames,
  employeeAvatarShapePresets,
  formatEmployeeAvatarPreset,
  isEmployeeAvatarPreset,
  legacyEmployeeAvatarPresets,
  parseEmployeeAvatarPreset,
  type EmployeeAvatarColorName,
  type EmployeeAvatarMaterialName,
  type EmployeeAvatarPreset,
  type EmployeeAvatarVisualShape,
} from "./employee-avatar-presets";
import type { MountedEmployeeAvatarCanvas } from "./avatar/webgl";

export {
  employeeAvatarColorNames,
  employeeAvatarColorPalette,
  employeeAvatarMaterialNames,
  employeeAvatarPresets,
  employeeAvatarShapeNames,
  formatEmployeeAvatarPreset,
  isEmployeeAvatarPreset,
  parseEmployeeAvatarPreset,
  type EmployeeAvatarColorName,
  type EmployeeAvatarMaterialName,
  type EmployeeAvatarPreset,
  type EmployeeAvatarVisualShape,
};

export type EmployeeAvatarDefinition = {
  preset: EmployeeAvatarPreset;
  shape: EmployeeAvatarVisualShape;
  color: EmployeeAvatarColorName;
  material: EmployeeAvatarMaterialName;
  bodyColor: string;
  eyeColor: string;
};

const basePresets: readonly EmployeeAvatarPreset[] = [
  ...legacyEmployeeAvatarPresets,
  ...employeeAvatarShapePresets.filter((item) => !item.startsWith("cloud-")),
];

export const employeeAvatarDefinitions: readonly EmployeeAvatarDefinition[] = basePresets.map((preset) => {
  const parsed = parseEmployeeAvatarPreset(preset)!;
  const palette = employeeAvatarColorPalette[parsed.color];
  return {
    preset,
    shape: parsed.shape,
    color: parsed.color,
    material: parsed.material,
    bodyColor: palette.hex,
    eyeColor: palette.eye,
  };
});

const reducedMotionQuery = "(prefers-reduced-motion: reduce)";

function subscribeReducedMotion(listener: () => void) {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return () => {};
  const media = window.matchMedia(reducedMotionQuery);
  media.addEventListener("change", listener);
  return () => media.removeEventListener("change", listener);
}

function usePrefersReducedMotion(): boolean {
  return useSyncExternalStore(
    subscribeReducedMotion,
    () => typeof window !== "undefined" && typeof window.matchMedia === "function" && window.matchMedia(reducedMotionQuery).matches,
    () => false,
  );
}

export function employeeAvatarPreset(employee: Pick<Employee, "id" | "avatarPreset" | "templateId">): EmployeeAvatarPreset {
  if (isEmployeeAvatarPreset(employee.avatarPreset)) return employee.avatarPreset;
  let seed = 2166136261;
  for (const char of employee.templateId || employee.id) seed = Math.imul(seed ^ char.charCodeAt(0), 16777619);
  return legacyEmployeeAvatarPresets[(seed >>> 0) % legacyEmployeeAvatarPresets.length];
}

export function randomEmployeeAvatar(current?: string): EmployeeAvatarPreset {
  const parsed = parseEmployeeAvatarPreset(current);
  const shapes = employeeAvatarShapeNames.filter((shape) => shape !== parsed?.shape);
  const colors = employeeAvatarColorNames.filter((color) => color !== parsed?.color);
  const rand = crypto.getRandomValues(new Uint32Array(3));
  const nextShape = shapes[rand[0] % shapes.length];
  const nextColor = colors[rand[1] % colors.length];
  const nextMaterial = employeeAvatarMaterialNames[rand[2] % employeeAvatarMaterialNames.length];
  return formatEmployeeAvatarPreset(nextShape, nextColor, nextMaterial);
}

function EmployeeEyesSvg({
  eyeColor,
  eyeY,
  eyeH,
  state,
}: {
  eyeColor: string;
  eyeY: number;
  eyeH: number;
  state: AgentAvatarState;
}) {
  if (state === "success") {
    const archY = eyeY + eyeH * 0.45;
    return (
      <g data-part="eyes" fill="none" stroke={eyeColor} strokeWidth={10} strokeLinecap="round">
        <path data-part="eye-l" d={`M -35 ${archY + 4} Q -21 ${archY - 15} -7 ${archY + 4}`} />
        <path data-part="eye-r" d={`M 7 ${archY + 4} Q 21 ${archY - 15} 35 ${archY + 4}`} />
      </g>
    );
  }
  if (state === "error") {
    return (
      <g data-part="eyes" fill={eyeColor}>
        <rect data-part="eye-l" x={-31} y={eyeY + 8} width={19} height={28} rx={9.5} transform={`rotate(-11 -21 ${eyeY + 20})`} />
        <rect data-part="eye-r" x={12} y={eyeY + 4} width={20} height={36} rx={10} transform={`rotate(11 22 ${eyeY + 20})`} />
      </g>
    );
  }
  return (
    <g data-part="eyes" fill={eyeColor}>
      <rect data-part="eye-l" x={-31} y={eyeY} width={19} height={eyeH} rx={9.5} />
      <rect data-part="eye-r" x={12} y={eyeY} width={19} height={eyeH} rx={9.5} />
    </g>
  );
}

export function EmployeeAvatarPresetView({
  preset,
  size = 32,
  label,
  frameClassName,
  state = "idle",
  animated = true,
  interactive = false,
}: {
  preset: EmployeeAvatarPreset;
  size?: number;
  label?: string;
  frameClassName?: string;
  state?: AgentAvatarState;
  animated?: boolean;
  interactive?: boolean;
}) {
  const parsed = parseEmployeeAvatarPreset(preset) ?? { shape: "cloud", color: "amber", material: "flat" };
  const palette = employeeAvatarColorPalette[parsed.color];
  const hostRef = useRef<HTMLSpanElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const mountedRef = useRef<MountedEmployeeAvatarCanvas | null>(null);
  const reducedMotion = usePrefersReducedMotion();
  const wantsMotion = animated && !reducedMotion && (ACTIVE_ANIMATION_STATES.has(state) || interactive);
  const motionActive = useAvatarMotionActive(hostRef, wantsMotion);
  const wantsWebgl = (parsed.material !== "flat" || interactive) && size >= 24;
  const [glReady, setGlReady] = useState(false);

  useEffect(() => {
    if (!wantsWebgl) {
      mountedRef.current?.destroy();
      mountedRef.current = null;
      setGlReady(false);
      return;
    }
    let cancelled = false;
    void import("./avatar/webgl").then(({ mountEmployeeAvatarCanvas }) => {
      if (cancelled || !canvasRef.current) return;
      if (mountedRef.current) {
        mountedRef.current.update({
          shape: parsed.shape,
          color: parsed.color,
          material: parsed.material,
          state,
          size,
          animated: motionActive,
          interactive: interactive && !reducedMotion,
        });
        return;
      }
      mountedRef.current = mountEmployeeAvatarCanvas(
        canvasRef.current,
        {
          shape: parsed.shape,
          color: parsed.color,
          material: parsed.material,
          state,
          size,
          animated: motionActive,
          interactive: interactive && !reducedMotion,
        },
        (ready) => {
          if (!cancelled) setGlReady(ready);
        },
      );
    });
    return () => {
      cancelled = true;
    };
  }, [wantsWebgl, parsed.shape, parsed.color, parsed.material, state, size, motionActive, interactive, reducedMotion]);

  useEffect(() => {
    return () => {
      mountedRef.current?.destroy();
      mountedRef.current = null;
    };
  }, []);

  const eyeCenterY = employeeShapeEyeOffsetY(parsed.shape) * 100;
  const eyeH = parsed.shape === "cone" || parsed.shape === "spark" ? 32 : 36;
  const eyeY = Math.round(eyeCenterY - eyeH * 0.5);
  const animatedValue = motionActive ? "true" : "false";

  return (
    <span
      ref={hostRef}
      aria-hidden={label ? undefined : true}
      data-slot="employee-avatar"
      data-avatar-preset={preset}
      data-avatar-material={parsed.material}
      data-state={state}
      data-animation={agentAvatarAnimation[state]}
      data-animated={animatedValue}
      className={cn("inline-flex shrink-0 items-center justify-center leading-none", frameClassName)}
    >
      <span
        className="fusion-avatar relative"
        data-state={state}
        data-animated={animatedValue}
        data-anim={motionActive && !glReady ? state : undefined}
        role={label ? "img" : undefined}
        aria-label={label || undefined}
      >
        <svg
          className={cn("fusion-avatar-svg col-start-1 row-start-1 block overflow-visible", glReady && "pointer-events-none opacity-0")}
          width={size}
          height={size}
          viewBox="-115 -115 230 230"
          aria-hidden="true"
        >
          <g data-part="body">
            <path d={employeeBodySvgPath(parsed.shape)} fill={palette.hex} />
            <g data-part="face">
              <EmployeeEyesSvg eyeColor={palette.eye} eyeY={eyeY} eyeH={eyeH} state={state} />
            </g>
          </g>
        </svg>
        {wantsWebgl && (
          <canvas
            ref={canvasRef}
            aria-hidden="true"
            className={cn(
              "col-start-1 row-start-1 block size-full",
              interactive && "cursor-grab active:cursor-grabbing",
              !glReady && "pointer-events-none opacity-0",
            )}
          />
        )}
      </span>
    </span>
  );
}

export function EmployeeAvatar({
  employee,
  state,
  size = 32,
  interactive = false,
}: {
  employee: Employee;
  state?: AgentAvatarState;
  size?: number;
  interactive?: boolean;
}) {
  if (employee.kind === "root") return <AgentAvatar size={size} state={state} />;
  return (
    <EmployeeAvatarPresetView
      preset={employeeAvatarPreset(employee)}
      size={size}
      state={state}
      interactive={interactive}
      frameClassName={size === 32 ? "size-8" : undefined}
    />
  );
}
