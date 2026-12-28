export const legacyEmployeeAvatarPresets = [
  "cloud-amber",
  "cloud-rose",
  "cloud-violet",
  "cloud-cyan",
  "cloud-lime",
  "cloud-blue",
] as const;

export const employeeAvatarColorNames = [
  "amber",
  "rose",
  "violet",
  "cyan",
  "lime",
  "blue",
] as const;

export const employeeAvatarShapeNames = [
  "spark",
  "mochi",
  "bloom",
  "clover",
  "cloud",
  "shield",
  "dome",
  "hexagon",
  "pebble",
  "squircle",
] as const;

export const legacyEmployeeAvatarShapeNames = [
  "sphere",
  "cube",
  "capsule",
  "cylinder",
  "cone",
  "diamond",
] as const;

export const employeeAvatarMaterialNames = [
  "flat",
  "plush",
  "sticker",
  "matrix",
] as const;

export type EmployeeAvatarColorName = (typeof employeeAvatarColorNames)[number];
export type EmployeeAvatarShapeName = (typeof employeeAvatarShapeNames)[number];
export type EmployeeAvatarLegacyShapeName = (typeof legacyEmployeeAvatarShapeNames)[number];
export type EmployeeAvatarVisualShape = EmployeeAvatarShapeName | EmployeeAvatarLegacyShapeName;
export type EmployeeAvatarMaterialName = (typeof employeeAvatarMaterialNames)[number];
export type EmployeeAvatarBasePreset = `${EmployeeAvatarVisualShape}-${EmployeeAvatarColorName}`;
export type EmployeeAvatarPreset =
  | EmployeeAvatarBasePreset
  | `${EmployeeAvatarVisualShape}-${EmployeeAvatarColorName}-${EmployeeAvatarMaterialName}`;

export type ParsedEmployeeAvatarPreset = {
  shape: EmployeeAvatarVisualShape;
  color: EmployeeAvatarColorName;
  material: EmployeeAvatarMaterialName;
};

export const employeeAvatarColorPalette: Record<
  EmployeeAvatarColorName,
  { hex: string; rgb: readonly [number, number, number]; tintLight: readonly [string, string]; eye: string }
> = {
  amber: { hex: "#ea9f38", rgb: [0.918, 0.624, 0.22], tintLight: ["#fdf3e4", "#fae4c4"], eye: "#211f1c" },
  rose: { hex: "#e7718f", rgb: [0.906, 0.443, 0.561], tintLight: ["#fdecf0", "#fad7e0"], eye: "#231c21" },
  violet: { hex: "#9d82e3", rgb: [0.616, 0.51, 0.89], tintLight: ["#f2edfd", "#e3d9fb"], eye: "#1c1e28" },
  cyan: { hex: "#46b8c6", rgb: [0.275, 0.722, 0.776], tintLight: ["#e6f7f9", "#cef0f4"], eye: "#172328" },
  lime: { hex: "#8ebc4b", rgb: [0.557, 0.737, 0.294], tintLight: ["#f0f7e6", "#dfefc9"], eye: "#1c2318" },
  blue: { hex: "#5b95df", rgb: [0.357, 0.584, 0.875], tintLight: ["#eaf2fd", "#d6e7fb"], eye: "#19212c" },
};

const allVisualShapes: readonly EmployeeAvatarVisualShape[] = [
  ...employeeAvatarShapeNames,
  ...legacyEmployeeAvatarShapeNames,
];

const shapeSet = new Set<string>(allVisualShapes);
const colorSet = new Set<string>(employeeAvatarColorNames);
const materialSet = new Set<string>(employeeAvatarMaterialNames);

export const employeeAvatarShapePresets: readonly EmployeeAvatarPreset[] =
  employeeAvatarShapeNames.flatMap((shape) =>
    employeeAvatarColorNames.map((color) => `${shape}-${color}` as const),
  );

export const employeeAvatarPresets: readonly EmployeeAvatarPreset[] =
  allVisualShapes.flatMap((shape) =>
    employeeAvatarColorNames.flatMap((color) => [
      `${shape}-${color}` as const,
      ...employeeAvatarMaterialNames.map((material) => `${shape}-${color}-${material}` as const),
    ]),
  );

export function parseEmployeeAvatarPreset(value: unknown): ParsedEmployeeAvatarPreset | undefined {
  if (typeof value !== "string" || value.length === 0) return undefined;
  const parts = value.split("-");
  if (parts.length !== 2 && parts.length !== 3) return undefined;
  const [shape, color, rawMaterial] = parts;
  if (!shapeSet.has(shape) || !colorSet.has(color)) return undefined;
  const material = rawMaterial ?? "flat";
  if (!materialSet.has(material)) return undefined;
  return {
    shape: shape as EmployeeAvatarVisualShape,
    color: color as EmployeeAvatarColorName,
    material: material as EmployeeAvatarMaterialName,
  };
}

export function formatEmployeeAvatarPreset(
  shape: EmployeeAvatarVisualShape,
  color: EmployeeAvatarColorName,
  material: EmployeeAvatarMaterialName = "flat",
): EmployeeAvatarPreset {
  return material === "flat" ? `${shape}-${color}` : `${shape}-${color}-${material}`;
}

export function isEmployeeAvatarPreset(value: unknown): value is EmployeeAvatarPreset {
  return parseEmployeeAvatarPreset(value) !== undefined;
}
