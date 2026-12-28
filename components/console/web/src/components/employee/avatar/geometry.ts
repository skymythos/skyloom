import type { EmployeeAvatarVisualShape } from "../employee-avatar-presets";

const SHAPE_CODES: Record<EmployeeAvatarVisualShape, number> = {
  spark: 0,
  mochi: 1,
  bloom: 2,
  clover: 3,
  cloud: 4,
  shield: 5,
  dome: 6,
  hexagon: 7,
  pebble: 8,
  squircle: 9,
  sphere: 10,
  cube: 11,
  capsule: 12,
  cylinder: 13,
  cone: 14,
  diamond: 15,
};

const SHAPE_EYE_OFFSET_Y: Record<EmployeeAvatarVisualShape, number> = {
  spark: -0.02,
  mochi: 0.03,
  bloom: -0.02,
  clover: -0.03,
  cloud: 0.0,
  shield: -0.05,
  dome: -0.02,
  hexagon: -0.03,
  pebble: -0.02,
  squircle: -0.04,
  sphere: -0.05,
  cube: -0.04,
  capsule: -0.05,
  cylinder: -0.04,
  cone: 0.07,
  diamond: -0.03,
};

export function employeeShapeCode(shape: EmployeeAvatarVisualShape): number {
  return SHAPE_CODES[shape];
}

export function employeeShapeEyeOffsetY(shape: EmployeeAvatarVisualShape): number {
  return SHAPE_EYE_OFFSET_Y[shape];
}

function sdRoundBox(px: number, py: number, bx: number, by: number, r: number): number {
  const qx = Math.abs(px) - bx + r;
  const qy = Math.abs(py) - by + r;
  return Math.min(Math.max(qx, qy), 0) + Math.hypot(Math.max(qx, 0), Math.max(qy, 0)) - r;
}

function smin(d1: number, d2: number, k: number): number {
  const h = Math.max(0, Math.min(1, 0.5 + (0.5 * (d2 - d1)) / k));
  return d2 * (1 - h) + d1 * h - k * h * (1 - h);
}

function sdHexagon(px: number, py: number, r: number): number {
  const kx = -0.866025404;
  const ky = 0.5;
  const kz = 0.577350269;
  let x = Math.abs(px);
  let y = Math.abs(py);
  const dotK = Math.min(kx * x + ky * y, 0);
  x -= 2 * dotK * kx;
  y -= 2 * dotK * ky;
  x -= Math.max(-r * kz, Math.min(r * kz, x));
  y -= r;
  return Math.hypot(x, y) * (y < 0 ? -1 : 1);
}

function sdTrapezoid(px: number, py: number, r1: number, r2: number, he: number): number {
  const k1x = r2;
  const k1y = he;
  const k2x = r2 - r1;
  const k2y = 2 * he;
  const ax = Math.abs(px);
  const cax = ax - Math.min(ax, py < 0 ? r1 : r2);
  const cay = Math.abs(py) - he;
  const t = Math.max(0, Math.min(1, ((k1x - ax) * k2x + (k1y - py) * k2y) / (k2x * k2x + k2y * k2y)));
  const cbx = ax - k1x + k2x * t;
  const cby = py - k1y + k2y * t;
  const s = cbx < 0 && cay < 0 ? -1 : 1;
  return s * Math.sqrt(Math.min(cax * cax + cay * cay, cbx * cbx + cby * cby));
}

function sdUnevenCapsuleY(px: number, py: number, r1: number, r2: number, h: number): number {
  const ax = Math.abs(px);
  const b = (r1 - r2) / h;
  const a = Math.sqrt(Math.max(1e-5, 1 - b * b));
  const k = ax * -b + py * a;
  if (k < 0) return Math.hypot(ax, py) - r1;
  if (k > a * h) return Math.hypot(ax, py - h) - r2;
  return ax * a + py * b - r1;
}

export function sdEmployeeBody(px: number, py: number, code: number): number {
  switch (code) {
    case 0:
      return smin(sdRoundBox(px, py, 0.86, 0.3, 0.3), sdRoundBox(px, py, 0.3, 0.86, 0.3), 0.28);
    case 1:
      return smin(sdRoundBox(px, py - 0.19, 0.79, 0.52, 0.46), Math.hypot(px, py + 0.2) - 0.57, 0.24);
    case 2: {
      let d = Math.hypot(px, py) - 0.56;
      for (let i = 0; i < 6; i++) {
        const a = (i * Math.PI) / 3;
        d = smin(d, Math.hypot(px - Math.cos(a) * 0.46, py - Math.sin(a) * 0.46) - 0.34, 0.11);
      }
      return d;
    }
    case 3: {
      const off = 0.33;
      const d1 = Math.hypot(px + off, py + off) - 0.46;
      const d2 = Math.hypot(px - off, py + off) - 0.46;
      const d3 = Math.hypot(px + off, py - off) - 0.46;
      const d4 = Math.hypot(px - off, py - off) - 0.46;
      return smin(smin(smin(d1, d2, 0.14), d3, 0.14), d4, 0.14);
    }
    case 4: {
      const base = sdRoundBox(px, py - 0.21, 0.78, 0.31, 0.3);
      const cL = Math.hypot(px + 0.38, py - 0.04) - 0.37;
      const cM = Math.hypot(px - 0.05, py + 0.21) - 0.46;
      const cR = Math.hypot(px - 0.45, py - 0.08) - 0.32;
      return smin(smin(smin(base, cL, 0.13), cM, 0.14), cR, 0.12);
    }
    case 5:
      return smin(sdTrapezoid(px, py - 0.02, 0.44, 0.04, 0.39) - 0.34, Math.hypot(px, py + 0.16) - 0.62, 0.12);
    case 6:
      return py < -0.05 ? Math.hypot(px, py + 0.05) - 0.76 : sdRoundBox(px, py - 0.02, 0.76, 0.74, 0.28);
    case 7:
      return sdHexagon(px, py, 0.6) - 0.21;
    case 8: {
      const c = Math.cos(-0.22);
      const s = Math.sin(-0.22);
      const qx = c * px + s * py;
      const qy = -s * px + c * py;
      return smin(Math.hypot(qx + 0.15, qy - 0.08) - 0.66, Math.hypot(qx - 0.24, qy + 0.1) - 0.54, 0.28);
    }
    case 9: {
      const ax = Math.max(1e-4, Math.abs(px));
      const ay = Math.max(1e-4, Math.abs(py));
      return (Math.pow(Math.pow(ax, 3.7) + Math.pow(ay, 3.7), 1 / 3.7) - 0.79) * 0.94;
    }
    case 10:
      return Math.hypot(px, py) - 0.84;
    case 11:
      return sdRoundBox(px, py, 0.76, 0.76, 0.25);
    case 12:
      return sdRoundBox(px, py, 0.57, 0.84, 0.56);
    case 13:
      return sdRoundBox(px, py, 0.7, 0.75, 0.18);
    case 14:
      return sdUnevenCapsuleY(px, 0.48 - py, 0.64, 0.21, 0.94);
    default: {
      const c = Math.SQRT1_2;
      return sdRoundBox(c * (px + py), c * (py - px), 0.62, 0.62, 0.19);
    }
  }
}

const svgPathCache = new Map<number, string>();

export function employeeBodySvgPath(shape: EmployeeAvatarVisualShape): string {
  const code = SHAPE_CODES[shape];
  const cached = svgPathCache.get(code);
  if (cached) return cached;
  const count = 72;
  const points: Array<[number, number]> = [];
  for (let i = 0; i < count; i++) {
    const angle = (i / count) * Math.PI * 2;
    const ca = Math.cos(angle);
    const sa = Math.sin(angle);
    let lo = 0.18;
    let hi = 1.18;
    for (let step = 0; step < 11; step++) {
      const mid = (lo + hi) * 0.5;
      if (sdEmployeeBody(ca * mid, sa * mid, code) < 0) lo = mid;
      else hi = mid;
    }
    const radius = (lo + hi) * 0.5 * 100;
    points.push([ca * radius, sa * radius]);
  }
  let path = `M ${points[0][0].toFixed(2)} ${points[0][1].toFixed(2)}`;
  for (let i = 0; i < count; i++) {
    const p0 = points[(i - 1 + count) % count];
    const p1 = points[i];
    const p2 = points[(i + 1) % count];
    const p3 = points[(i + 2) % count];
    const c1x = p1[0] + (p2[0] - p0[0]) / 6;
    const c1y = p1[1] + (p2[1] - p0[1]) / 6;
    const c2x = p2[0] - (p3[0] - p1[0]) / 6;
    const c2y = p2[1] - (p3[1] - p1[1]) / 6;
    path += ` C ${c1x.toFixed(2)} ${c1y.toFixed(2)} ${c2x.toFixed(2)} ${c2y.toFixed(2)} ${p2[0].toFixed(2)} ${p2[1].toFixed(2)}`;
  }
  path += " Z";
  svgPathCache.set(code, path);
  return path;
}
