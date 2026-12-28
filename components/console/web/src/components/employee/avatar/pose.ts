import type { AgentAvatarState } from "../../agent-avatar";
import { employeeBodySvgPath, employeeShapeCode, employeeShapeEyeOffsetY } from "./geometry";
import {
  employeeAvatarColorPalette,
  type EmployeeAvatarColorName,
  type EmployeeAvatarVisualShape,
} from "../employee-avatar-presets";

export type EmployeeAvatarGesture = {
  kind: "wink" | "nod" | "hop";
  start: number;
};

export type EmployeeAvatarFrame = {
  nowSec: number;
  isDark: boolean;
  shapeCode: number;
  shape: EmployeeAvatarVisualShape;
  bodyRgb: readonly [number, number, number];
  bodyHex: string;
  eyeRgb: readonly [number, number, number];
  eyeHex: string;
  bodyX: number;
  bodyY: number;
  bodyRot: number;
  scaleX: number;
  scaleY: number;
  gazeX: number;
  gazeY: number;
  scanWave: number;
  leftEye: { x: number; y: number; w: number; h: number; bend: number; tilt: number };
  rightEye: { x: number; y: number; w: number; h: number; bend: number; tilt: number };
};

function hexToRgbUnit(hex: string): readonly [number, number, number] {
  const n = Number.parseInt(hex.slice(1), 16);
  return [((n >> 16) & 255) / 255, ((n >> 8) & 255) / 255, (n & 255) / 255];
}

export function smoothAvatarPulse(t: number, a: number, b: number, c: number, d: number): number {
  if (t <= a || t >= d) return 0;
  if (t < b) {
    const u = (t - a) / (b - a);
    return u * u * (3 - 2 * u);
  }
  if (t <= c) return 1;
  const u = (t - c) / (d - c);
  return 1 - u * u * (3 - 2 * u);
}

function detectDarkTheme(): boolean {
  if (typeof document === "undefined") return false;
  const root = document.documentElement;
  return (
    root.classList.contains("dark") ||
    root.getAttribute("data-theme") === "dark" ||
    root.getAttribute("theme-mode") === "dark"
  );
}

export function buildEmployeeAvatarFrame(
  shape: EmployeeAvatarVisualShape,
  color: EmployeeAvatarColorName,
  avatarState: AgentAvatarState,
  nowSec: number,
  gazeX: number,
  gazeY: number,
  gesture: EmployeeAvatarGesture | null,
  staticPoster: boolean,
  blinkSeedOffset: number,
): EmployeeAvatarFrame {
  let bodyX = 0;
  let bodyY = 0;
  let bodyRot = 0;
  let squash = 0;
  let openL = 1;
  let openR = 1;
  let bendL = 0;
  let bendR = 0;
  let tiltL = 0;
  let tiltR = 0;
  let eyeScale = 1;
  let scanWave = 0;

  if (!staticPoster) {
    const t = nowSec + blinkSeedOffset;
    const breath = Math.sin(t * 2.3);
    bodyY += breath * 0.014;
    squash += breath * 0.01;
    const naturalBlink = smoothAvatarPulse(t % 4.1, 3.62, 3.7, 3.75, 3.86);

    if (avatarState === "thinking") {
      const phase = (t % 4.8) / 4.8;
      const lookSide = smoothAvatarPulse(phase, 0.15, 0.3, 0.65, 0.82);
      bodyRot = (-4 + lookSide * 8) * (Math.PI / 180);
      bodyY -= 0.02;
      openL = 0.86;
      openR = 0.92;
      const dbl = smoothAvatarPulse(phase, 0.42, 0.45, 0.46, 0.49) + smoothAvatarPulse(phase, 0.51, 0.54, 0.55, 0.58);
      openL *= 1 - Math.min(0.95, dbl);
      openR *= 1 - Math.min(0.95, dbl);
      scanWave = (t * 0.65) % 1;
    } else if (avatarState === "searching") {
      const step = Math.tanh(Math.sin(t * 4.2) * 2.2);
      bodyX = step * 0.035;
      bodyRot = step * 0.055;
      openL = 0.9;
      openR = 0.9;
      scanWave = (t * 1.25) % 1;
    } else if (avatarState === "working") {
      const beat = Math.abs(Math.sin(t * 6.2));
      bodyY = beat * 0.028 - 0.01;
      squash = beat * 0.035;
      openL = 0.74;
      openR = 0.74;
      tiltL = 6;
      tiltR = -6;
    } else if (avatarState === "speaking") {
      const env = 0.5 + 0.5 * Math.sin(t * 8.5) * Math.cos(t * 5.3);
      bodyY = -env * 0.048;
      squash = -env * 0.038 + 0.015;
      eyeScale = 1 + env * 0.07;
      bendL = 0.22 * env;
      bendR = 0.22 * env;
    } else if (avatarState === "listening") {
      bodyRot = 0.065;
      bodyY = -0.018 + Math.sin(t * 1.8) * 0.016;
      eyeScale = 1.09;
    } else if (avatarState === "connecting") {
      const p = (t % 2.4) / 2.4;
      const wake = 0.5 - 0.5 * Math.cos(p * Math.PI * 2);
      bodyY = (1 - wake) * 0.05 - 0.02;
      openL = 0.25 + wake * 0.75;
      openR = 0.25 + wake * 0.75;
      squash = (1 - wake) * 0.04;
      scanWave = p;
    } else if (avatarState === "success") {
      bendL = 0.85;
      bendR = 0.85;
      openL = 0.34;
      openR = 0.34;
      bodyY = -0.03 + Math.sin(t * 3.4) * 0.022;
    } else if (avatarState === "error") {
      tiltL = -13;
      tiltR = 13;
      openL = 0.68;
      openR = 0.82;
      bodyY = 0.03;
      bodyRot = -0.04;
    }

    if (avatarState !== "success" && avatarState !== "connecting") {
      openL *= 1 - naturalBlink * 0.92;
      openR *= 1 - naturalBlink * 0.92;
    }

    if (gesture) {
      const elapsed = nowSec - gesture.start;
      if (gesture.kind === "wink" && elapsed <= 0.48) {
        const w = smoothAvatarPulse(elapsed, 0, 0.11, 0.26, 0.48);
        openR *= 1 - w * 0.92;
        bendR = Math.max(bendR, w * 0.75);
        bodyRot += w * 0.08;
      } else if (gesture.kind === "nod" && elapsed <= 0.62) {
        const n = Math.sin((elapsed / 0.62) * Math.PI * 2) * (1 - elapsed / 0.62);
        bodyY += n * 0.075;
        squash += n * 0.045;
      } else if (gesture.kind === "hop" && elapsed <= 0.68) {
        const jump = Math.sin((elapsed / 0.68) * Math.PI);
        bodyY -= jump * 0.16;
        squash -= jump * 0.07 - (1 - jump) * 0.03;
        bendL = Math.max(bendL, jump * 0.75);
        bendR = Math.max(bendR, jump * 0.75);
        if (jump > 0.35) {
          openL = Math.min(openL, 0.42);
          openR = Math.min(openR, 0.42);
        }
      }
    }
  } else if (avatarState === "success") {
    bendL = 0.85;
    bendR = 0.85;
    openL = 0.34;
    openR = 0.34;
  } else if (avatarState === "error") {
    tiltL = -13;
    tiltR = 13;
    openL = 0.68;
    openR = 0.82;
  }

  const shapeCode = employeeShapeCode(shape);
  const eyeOffsetY = employeeShapeEyeOffsetY(shape);
  const yaw = gazeX * 0.48;
  const pitch = gazeY * 0.38;
  const sepAngle = 0.29;
  const radiusX = shapeCode === 0 ? 0.6 : 0.68;

  const projectEye = (sign: -1 | 1) => {
    const theta = yaw + sign * sepAngle;
    const x = Math.sin(theta) * Math.cos(pitch) * radiusX;
    const y = eyeOffsetY + Math.sin(pitch) * 0.44;
    const z = Math.cos(theta) * Math.cos(pitch);
    return { x, y, wScale: Math.max(0.6, z) };
  };

  const leftP = projectEye(-1);
  const rightP = projectEye(1);
  const palette = employeeAvatarColorPalette[color];
  const baseEyeW = (shapeCode === 0 ? 0.096 : 0.104) * eyeScale;
  const baseEyeH = (shapeCode === 0 || shape === "cone" ? 0.172 : 0.192) * eyeScale;

  return {
    nowSec,
    isDark: detectDarkTheme(),
    shapeCode,
    shape,
    bodyRgb: palette.rgb,
    bodyHex: palette.hex,
    eyeRgb: hexToRgbUnit(palette.eye),
    eyeHex: palette.eye,
    bodyX: bodyX + gazeX * 0.032,
    bodyY: bodyY + gazeY * 0.022,
    bodyRot: bodyRot + gazeX * 0.038,
    scaleX: 1 + squash,
    scaleY: 1 - squash,
    gazeX,
    gazeY,
    scanWave,
    leftEye: {
      x: leftP.x,
      y: leftP.y,
      w: baseEyeW * leftP.wScale * (1 + bendL * 0.42),
      h: Math.max(0.028, baseEyeH * openL),
      bend: bendL,
      tilt: (tiltL * Math.PI) / 180,
    },
    rightEye: {
      x: rightP.x,
      y: rightP.y,
      w: baseEyeW * rightP.wScale * (1 + bendR * 0.42),
      h: Math.max(0.028, baseEyeH * openR),
      bend: bendR,
      tilt: (tiltR * Math.PI) / 180,
    },
  };
}

export function drawFallbackVectorPoster(ctx: CanvasRenderingContext2D, poster: EmployeeAvatarFrame, outSize: number, drawW: number) {
  if (typeof ctx.save !== "function" || typeof ctx.translate !== "function") return;
  const scale = drawW / 240;
  ctx.save();
  ctx.translate(outSize / 2, outSize / 2);
  ctx.scale(scale, scale);
  if (typeof Path2D === "function" && typeof ctx.fill === "function") {
    ctx.fillStyle = poster.bodyHex;
    ctx.fill(new Path2D(employeeBodySvgPath(poster.shape)));
  } else if (typeof ctx.arc === "function") {
    ctx.fillStyle = poster.bodyHex;
    ctx.beginPath();
    ctx.arc(0, 0, 84, 0, Math.PI * 2);
    ctx.fill();
  }
  for (const eye of [poster.leftEye, poster.rightEye]) {
    ctx.save();
    ctx.translate(eye.x * 100, eye.y * 100);
    ctx.rotate(eye.tilt);
    ctx.fillStyle = poster.eyeHex;
    const w = eye.w * 200;
    const h = eye.h * 200;
    const r = Math.min(w, h) * 0.5;
    ctx.beginPath();
    if (typeof ctx.roundRect === "function") ctx.roundRect(-w / 2, -h / 2, w, h, r);
    else if (typeof ctx.rect === "function") ctx.rect(-w / 2, -h / 2, w, h);
    ctx.fill();
    ctx.restore();
  }
  ctx.restore();
}

export function buildFallbackSvgDataUrl(poster: EmployeeAvatarFrame, bgColor: string | null): string {
  const bgRect = bgColor ? `<rect x="-135" y="-135" width="270" height="270" fill="${bgColor}"/>` : "";
  const body = `<path d="${employeeBodySvgPath(poster.shape)}" fill="${poster.bodyHex}"/>`;
  const eyes = [poster.leftEye, poster.rightEye]
    .map((eye) => {
      const w = (eye.w * 200).toFixed(1);
      const h = (eye.h * 200).toFixed(1);
      const r = (Math.min(eye.w, eye.h) * 100).toFixed(1);
      return `<rect x="${(-eye.w * 100).toFixed(1)}" y="${(-eye.h * 100).toFixed(1)}" width="${w}" height="${h}" rx="${r}" fill="${poster.eyeHex}" transform="translate(${(eye.x * 100).toFixed(1)} ${(eye.y * 100).toFixed(1)})"/>`;
    })
    .join("");
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512" viewBox="-135 -135 270 270">${bgRect}${body}${eyes}</svg>`;
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}
