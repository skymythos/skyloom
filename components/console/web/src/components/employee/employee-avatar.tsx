import { AgentAvatar } from "../agent-avatar";
import type { Employee } from "../../store/colleague-store";
import {
  employeeAvatarPresets,
  employeeAvatarShapePresets,
  isEmployeeAvatarPreset,
  legacyEmployeeAvatarPresets,
  type EmployeeAvatarColorName,
  type EmployeeAvatarPreset,
  type EmployeeAvatarShapeName,
} from "./employee-avatar-presets";

export { employeeAvatarPresets, isEmployeeAvatarPreset, type EmployeeAvatarPreset };

type EmployeeAvatarVisualShape = "cloud" | EmployeeAvatarShapeName;

export type EmployeeAvatarDefinition = {
  preset: EmployeeAvatarPreset;
  shape: EmployeeAvatarVisualShape;
  color: EmployeeAvatarColorName;
  bodyColor: string;
  eyeColor: string;
};

const EMPLOYEE_EYE_COLOR = "#20252d";

const colors: Record<EmployeeAvatarColorName, string> = {
  amber: "#e6a23c",
  rose: "#e57591",
  violet: "#a58be0",
  cyan: "#53b9c5",
  lime: "#96ba52",
  blue: "#6399db",
};

export const employeeAvatarDefinitions: readonly EmployeeAvatarDefinition[] = employeeAvatarPresets.map((preset) => {
  const [shape, color] = preset.split("-") as [EmployeeAvatarVisualShape, EmployeeAvatarColorName];
  return {
    preset,
    shape,
    color,
    bodyColor: colors[color],
    eyeColor: EMPLOYEE_EYE_COLOR,
  };
});

const definitionMap = new Map(employeeAvatarDefinitions.map((item) => [item.preset, item]));

function EmployeeBodyShape({ shape, fill }: { shape: EmployeeAvatarVisualShape; fill: string }) {
  switch (shape) {
    case "cloud":
      return (
        <path
          d="M -52 62 C -82 62 -100 42 -100 16 C -100 -8 -84 -26 -62 -29 C -56 -64 -26 -88 10 -88 C 46 -88 76 -62 80 -26 C 94 -18 102 -2 102 16 C 102 44 82 62 52 62 Z"
          fill={fill}
        />
      );
    case "sphere":
      return <circle cx={0} cy={0} r={92} fill={fill} />;
    case "cube":
      return <rect x={-86} y={-86} width={172} height={172} rx={44} fill={fill} />;
    case "capsule":
      return <rect x={-66} y={-96} width={132} height={192} rx={66} fill={fill} />;
    case "cylinder":
      return <rect x={-78} y={-82} width={156} height={164} rx={34} fill={fill} />;
    case "cone":
      return (
        <path
          d="M 0 -94 C 22 -94 86 12 86 48 C 86 78 52 92 0 92 C -52 92 -86 78 -86 48 C -86 12 -22 -94 0 -94 Z"
          fill={fill}
        />
      );
    case "diamond":
      return (
        <path
          d="M 0 -96 C 18 -96 96 -18 96 0 C 96 18 18 96 0 96 C -18 96 -96 18 -96 0 C -96 -18 -18 -96 0 -96 Z"
          fill={fill}
        />
      );
  }
}

/** 旧员工没有已保存头像时，以身份种子分配稳定默认值，翻页和刷新不会变脸。 */
export function employeeAvatarPreset(employee: Pick<Employee, "id" | "avatarPreset" | "templateId">): EmployeeAvatarPreset {
  if (isEmployeeAvatarPreset(employee.avatarPreset)) return employee.avatarPreset;
  let seed = 2166136261;
  for (const char of employee.templateId || employee.id) seed = Math.imul(seed ^ char.charCodeAt(0), 16777619);
  return legacyEmployeeAvatarPresets[(seed >>> 0) % legacyEmployeeAvatarPresets.length];
}

export function randomEmployeeAvatar(current?: string): EmployeeAvatarPreset {
  const [currentShape, currentColor] = (current ?? "").split("-");
  const candidates = employeeAvatarShapePresets.filter((preset) => {
    const [shape, color] = preset.split("-");
    return shape !== currentShape && color !== currentColor;
  });
  const random = crypto.getRandomValues(new Uint32Array(1))[0];
  return candidates[random % candidates.length];
}

/** 按已保存的头像预设渲染纯平数字员工头像；聊天等紧凑场景可指定尺寸、框尺寸和可访问名称。 */
export function EmployeeAvatarPresetView({ preset, size = 32, label, frameClassName }: { preset: EmployeeAvatarPreset; size?: number; label?: string; frameClassName?: string }) {
  const def = definitionMap.get(preset) ?? employeeAvatarDefinitions[0];
  const eyeY = def.shape === "cone" ? 8 : def.shape === "cloud" ? -8 : -16;
  const eyeH = def.shape === "cone" ? 30 : 36;
  return (
    <span
      aria-hidden={label ? undefined : true}
      data-slot="employee-avatar"
      data-avatar-preset={preset}
      className={`inline-flex shrink-0 items-center justify-center leading-none${frameClassName ? ` ${frameClassName}` : ""}`}
    >
      <span
        className="fusion-avatar"
        role={label ? "img" : undefined}
        aria-label={label || undefined}
      >
        <svg className="fusion-avatar-svg block overflow-visible" width={size} height={size} viewBox="-115 -115 230 230" aria-hidden="true">
          <g data-part="body">
            <EmployeeBodyShape shape={def.shape} fill={def.bodyColor} />
            <g data-part="eyes" fill={def.eyeColor}>
              <rect x={-32} y={eyeY} width={20} height={eyeH} rx={10} />
              <rect x={12} y={eyeY} width={20} height={eyeH} rx={10} />
            </g>
          </g>
        </svg>
      </span>
    </span>
  );
}

export function EmployeeAvatar({ employee }: { employee: Employee }) {
  if (employee.kind === "root") return <AgentAvatar size={32} />;
  return <EmployeeAvatarPresetView preset={employeeAvatarPreset(employee)} frameClassName="size-8" />;
}
