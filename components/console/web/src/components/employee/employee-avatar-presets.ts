export const legacyEmployeeAvatarPresets = [
  "cloud-amber",
  "cloud-rose",
  "cloud-violet",
  "cloud-cyan",
  "cloud-lime",
  "cloud-blue",
] as const;

const employeeAvatarColorNames = [
  "amber",
  "rose",
  "violet",
  "cyan",
  "lime",
  "blue",
] as const;

export const employeeAvatarShapeNames = [
  "sphere",
  "cube",
  "capsule",
  "cylinder",
  "cone",
  "diamond",
] as const;

export type EmployeeAvatarColorName = (typeof employeeAvatarColorNames)[number];
export type EmployeeAvatarShapeName = (typeof employeeAvatarShapeNames)[number];
export type EmployeeAvatarPreset =
  | (typeof legacyEmployeeAvatarPresets)[number]
  | `${EmployeeAvatarShapeName}-${EmployeeAvatarColorName}`;

export const employeeAvatarShapePresets: readonly EmployeeAvatarPreset[] =
  employeeAvatarShapeNames.flatMap((shape) =>
    employeeAvatarColorNames.map((color) => `${shape}-${color}` as const),
  );

export const employeeAvatarPresets: readonly EmployeeAvatarPreset[] = [
  ...legacyEmployeeAvatarPresets,
  ...employeeAvatarShapePresets,
];

const presetSet = new Set<string>(employeeAvatarPresets);

export function isEmployeeAvatarPreset(value: unknown): value is EmployeeAvatarPreset {
  return typeof value === "string" && presetSet.has(value);
}
