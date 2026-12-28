import type { AgentAvatarState } from "../../agent-avatar";
import {
  buildEmployeeAvatarFrame,
  buildFallbackSvgDataUrl,
  drawFallbackVectorPoster,
  smoothAvatarPulse,
  type EmployeeAvatarFrame,
  type EmployeeAvatarGesture,
} from "./pose";
import {
  employeeAvatarColorPalette,
  parseEmployeeAvatarPreset,
  type EmployeeAvatarColorName,
  type EmployeeAvatarMaterialName,
  type EmployeeAvatarPreset,
  type EmployeeAvatarVisualShape,
} from "../employee-avatar-presets";
import { EMPLOYEE_AVATAR_FRAG_SHADER, EMPLOYEE_AVATAR_VERT_SHADER } from "./shaders";

export type EmployeeImAvatarBackground = "tinted" | "dark" | "transparent";

export type EmployeeAvatarCanvasOptions = {
  shape: EmployeeAvatarVisualShape;
  color: EmployeeAvatarColorName;
  material: EmployeeAvatarMaterialName;
  state: AgentAvatarState;
  size: number;
  animated: boolean;
  interactive: boolean;
};

export type MountedEmployeeAvatarCanvas = {
  update(next: EmployeeAvatarCanvasOptions): void;
  destroy(): void;
};

const GROOM_SIZE = 16;
const MATERIAL_CODES: Record<EmployeeAvatarMaterialName, number> = {
  flat: 0,
  plush: 1,
  sticker: 2,
  matrix: 3,
};

type SharedGLDevice = {
  draw(
    frame: EmployeeAvatarFrame,
    material: EmployeeAvatarMaterialName,
    groomBytes: Uint8Array,
    pxSize: number,
    cssSize: number,
    darkFlag: boolean,
  ): HTMLCanvasElement | null;
};

let cachedDevice: SharedGLDevice | null | undefined;

function getSharedGLDevice(): SharedGLDevice | null {
  if (cachedDevice !== undefined) return cachedDevice;
  if (typeof document === "undefined") {
    cachedDevice = null;
    return null;
  }
  const surface = document.createElement("canvas");
  let gl: WebGL2RenderingContext | null = null;
  try {
    gl = surface.getContext("webgl2", {
      alpha: true,
      premultipliedAlpha: true,
      antialias: false,
      depth: false,
      stencil: false,
      preserveDrawingBuffer: true,
    });
  } catch {
    gl = null;
  }
  if (!gl || typeof gl.createShader !== "function") {
    cachedDevice = null;
    return null;
  }

  const compile = (type: number, source: string) => {
    const shader = gl!.createShader(type);
    if (!shader) return null;
    gl!.shaderSource(shader, source);
    gl!.compileShader(shader);
    if (!gl!.getShaderParameter(shader, gl!.COMPILE_STATUS)) {
      gl!.deleteShader(shader);
      return null;
    }
    return shader;
  };

  const vs = compile(gl.VERTEX_SHADER, EMPLOYEE_AVATAR_VERT_SHADER);
  const fs = compile(gl.FRAGMENT_SHADER, EMPLOYEE_AVATAR_FRAG_SHADER);
  if (!vs || !fs) {
    cachedDevice = null;
    return null;
  }
  const program = gl.createProgram();
  if (!program) {
    cachedDevice = null;
    return null;
  }
  gl.attachShader(program, vs);
  gl.attachShader(program, fs);
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    cachedDevice = null;
    return null;
  }

  const vao = gl.createVertexArray();
  const groomTex = gl.createTexture();
  gl.bindTexture(gl.TEXTURE_2D, groomTex);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
  const neutral = new Uint8Array(GROOM_SIZE * GROOM_SIZE * 4).fill(128);
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, GROOM_SIZE, GROOM_SIZE, 0, gl.RGBA, gl.UNSIGNED_BYTE, neutral);

  const locs = {
    uTime: gl.getUniformLocation(program, "uTime"),
    uSize: gl.getUniformLocation(program, "uSize"),
    uShape: gl.getUniformLocation(program, "uShape"),
    uMaterial: gl.getUniformLocation(program, "uMaterial"),
    uDark: gl.getUniformLocation(program, "uDark"),
    uBodyColor: gl.getUniformLocation(program, "uBodyColor"),
    uEyeColor: gl.getUniformLocation(program, "uEyeColor"),
    uTransform: gl.getUniformLocation(program, "uTransform"),
    uScale: gl.getUniformLocation(program, "uScale"),
    uGaze: gl.getUniformLocation(program, "uGaze"),
    uScanWave: gl.getUniformLocation(program, "uScanWave"),
    uEyeL: gl.getUniformLocation(program, "uEyeL"),
    uEyeR: gl.getUniformLocation(program, "uEyeR"),
    uEyeExtra: gl.getUniformLocation(program, "uEyeExtra"),
    uGroom: gl.getUniformLocation(program, "uGroom"),
  };

  surface.addEventListener("webglcontextlost", (event) => {
    event.preventDefault();
    cachedDevice = undefined;
  });

  cachedDevice = {
    draw(frame, material, groomBytes, pxSize, cssSize, darkFlag) {
      if (gl!.isContextLost()) {
        cachedDevice = undefined;
        return null;
      }
      if (surface.width !== pxSize || surface.height !== pxSize) {
        surface.width = pxSize;
        surface.height = pxSize;
      }
      gl!.viewport(0, 0, pxSize, pxSize);
      gl!.useProgram(program);
      gl!.bindVertexArray(vao);
      gl!.activeTexture(gl!.TEXTURE0);
      gl!.bindTexture(gl!.TEXTURE_2D, groomTex);
      gl!.texSubImage2D(gl!.TEXTURE_2D, 0, 0, 0, GROOM_SIZE, GROOM_SIZE, gl!.RGBA, gl!.UNSIGNED_BYTE, groomBytes);
      gl!.uniform1i(locs.uGroom, 0);
      gl!.uniform1f(locs.uTime, frame.nowSec);
      gl!.uniform1f(locs.uSize, cssSize);
      gl!.uniform1i(locs.uShape, frame.shapeCode);
      gl!.uniform1i(locs.uMaterial, MATERIAL_CODES[material]);
      gl!.uniform1f(locs.uDark, darkFlag ? 1 : 0);
      gl!.uniform3fv(locs.uBodyColor, frame.bodyRgb);
      gl!.uniform3fv(locs.uEyeColor, frame.eyeRgb);
      gl!.uniform4f(locs.uTransform, frame.bodyX, frame.bodyY, frame.bodyRot, 0);
      gl!.uniform2f(locs.uScale, frame.scaleX, frame.scaleY);
      gl!.uniform2f(locs.uGaze, frame.gazeX, frame.gazeY);
      gl!.uniform1f(locs.uScanWave, frame.scanWave);
      gl!.uniform4f(locs.uEyeL, frame.leftEye.x, frame.leftEye.y, frame.leftEye.w, frame.leftEye.h);
      gl!.uniform4f(locs.uEyeR, frame.rightEye.x, frame.rightEye.y, frame.rightEye.w, frame.rightEye.h);
      gl!.uniform4f(locs.uEyeExtra, frame.leftEye.bend, frame.leftEye.tilt, frame.rightEye.bend, frame.rightEye.tilt);
      gl!.clearColor(0, 0, 0, 0);
      gl!.clear(gl!.COLOR_BUFFER_BIT);
      gl!.drawArrays(gl!.TRIANGLES, 0, 3);
      return surface;
    },
  };
  return cachedDevice;
}

let seedCounter = 0;

export function mountEmployeeAvatarCanvas(
  canvas: HTMLCanvasElement,
  initial: EmployeeAvatarCanvasOptions,
  onStatus?: (ready: boolean) => void,
): MountedEmployeeAvatarCanvas | null {
  const device = getSharedGLDevice();
  const ctx2d = device ? canvas.getContext("2d") : null;
  if (!device || !ctx2d || typeof ctx2d.drawImage !== "function") {
    onStatus?.(false);
    return null;
  }

  let options = initial;
  let destroyed = false;
  let rafId = 0;
  let lastSec = performance.now() / 1000;
  const seedOffset = (seedCounter++ * 0.537) % 1.8;

  let pointerX = 0;
  let pointerY = 0;
  let pointerInside = false;
  let lastLocalX: number | null = null;
  let lastLocalY: number | null = null;
  let gazeX = 0;
  let gazeY = 0;
  let velX = 0;
  let velY = 0;
  let gesture: EmployeeAvatarGesture | null = null;

  const groomVec = new Float32Array(GROOM_SIZE * GROOM_SIZE * 2);
  const groomBytes = new Uint8Array(GROOM_SIZE * GROOM_SIZE * 4).fill(128);
  let groomActive = false;

  const syncGroomBytes = () => {
    for (let i = 0; i < GROOM_SIZE * GROOM_SIZE; i++) {
      groomBytes[i * 4] = Math.round((Math.max(-1, Math.min(1, groomVec[i * 2])) * 0.5 + 0.5) * 255);
      groomBytes[i * 4 + 1] = Math.round((Math.max(-1, Math.min(1, groomVec[i * 2 + 1])) * 0.5 + 0.5) * 255);
      groomBytes[i * 4 + 2] = 128;
      groomBytes[i * 4 + 3] = 255;
    }
  };
  syncGroomBytes();

  const applyBrush = (nx: number, ny: number, dx: number, dy: number) => {
    const mag = Math.hypot(dx, dy);
    const strength = Math.min(1, mag * 14);
    if (strength < 0.005) return;
    const gx = (nx * 0.5 + 0.5) * (GROOM_SIZE - 1);
    const gy = (ny * 0.5 + 0.5) * (GROOM_SIZE - 1);
    const dirX = (dx / (mag + 1e-5)) * strength;
    const dirY = (dy / (mag + 1e-5)) * strength;
    for (let y = 0; y < GROOM_SIZE; y++) {
      for (let x = 0; x < GROOM_SIZE; x++) {
        const dist2 = (x - gx) * (x - gx) + (y - gy) * (y - gy);
        const w = Math.exp(-dist2 / 4.2) * 0.68;
        if (w > 0.01) {
          const idx = (y * GROOM_SIZE + x) * 2;
          groomVec[idx] = Math.max(-1, Math.min(1, groomVec[idx] * (1 - w * 0.45) + dirX * w));
          groomVec[idx + 1] = Math.max(-1, Math.min(1, groomVec[idx + 1] * (1 - w * 0.45) + dirY * w));
        }
      }
    }
    groomActive = true;
    syncGroomBytes();
  };

  const shouldKeepRunning = () =>
    options.animated || pointerInside || groomActive || gesture !== null || Math.hypot(velX, velY) > 0.004 || Math.hypot(gazeX, gazeY) > 0.004;

  const paint = (nowMs: number) => {
    rafId = 0;
    if (destroyed) return;
    const nowSec = nowMs / 1000;
    const dt = Math.min(0.05, Math.max(0.001, nowSec - lastSec));
    lastSec = nowSec;

    if (groomActive) {
      const decay = Math.pow(0.72, dt);
      let maxMag = 0;
      for (let i = 0; i < groomVec.length; i++) {
        groomVec[i] *= decay;
        maxMag = Math.max(maxMag, Math.abs(groomVec[i]));
      }
      syncGroomBytes();
      groomActive = maxMag > 0.003;
    }

    let targetGX = pointerInside ? pointerX * 0.85 : 0;
    let targetGY = pointerInside ? pointerY * 0.75 : 0;
    const st = options.state;
    if (options.animated) {
      const t = nowSec + seedOffset;
      if (st === "thinking") {
        const phase = (t % 4.8) / 4.8;
        targetGX = -0.38 + smoothAvatarPulse(phase, 0.15, 0.3, 0.65, 0.82) * 0.72 + (pointerInside ? pointerX * 0.25 : 0);
        targetGY = -0.44 - Math.sin(t * 2) * 0.06;
      } else if (st === "searching") {
        targetGX = Math.tanh(Math.sin(t * 4.2) * 2.2) * 0.56;
        targetGY = -0.1 + Math.cos(t * 8.4) * 0.08;
      } else if (st === "working") {
        targetGX = (pointerInside ? pointerX * 0.3 : 0) + Math.sin(t * 2.8) * 0.16;
        targetGY = 0.15;
      } else if (st === "listening") {
        targetGX = pointerInside ? pointerX * 0.95 : 0.12;
        targetGY = pointerInside ? pointerY * 0.85 : -0.08;
      } else if (st === "error") {
        targetGY = 0.26;
      }
    }

    if (gesture) {
      const el = nowSec - gesture.start;
      if ((gesture.kind === "wink" && el > 0.48) || (gesture.kind === "nod" && el > 0.62) || (gesture.kind === "hop" && el > 0.68)) {
        gesture = null;
      } else if (gesture.kind === "nod") {
        targetGY += Math.sin((el / 0.62) * Math.PI * 2) * (1 - el / 0.62) * 0.55;
      }
    }

    const omega = 14;
    velX += (omega * omega * (targetGX - gazeX) - 2 * omega * velX) * dt;
    velY += (omega * omega * (targetGY - gazeY) - 2 * omega * velY) * dt;
    gazeX += velX * dt;
    gazeY += velY * dt;

    const staticPoster = !options.animated && !pointerInside && gesture === null;
    const frame = buildEmployeeAvatarFrame(options.shape, options.color, st, nowSec, gazeX, gazeY, gesture, staticPoster, seedOffset);
    const dpr = Math.min(typeof window !== "undefined" ? window.devicePixelRatio || 1 : 1, 2.5);
    const cssSize = Math.max(16, options.size);
    const pxSize = Math.max(32, Math.round(cssSize * dpr));
    if (canvas.width !== pxSize || canvas.height !== pxSize) {
      canvas.width = pxSize;
      canvas.height = pxSize;
    }

    const src = getSharedGLDevice()?.draw(frame, options.material, groomBytes, pxSize, cssSize, frame.isDark);
    if (!src) {
      onStatus?.(false);
      return;
    }
    ctx2d.clearRect(0, 0, pxSize, pxSize);
    ctx2d.drawImage(src, 0, 0);
    onStatus?.(true);

    if (shouldKeepRunning()) rafId = requestAnimationFrame(paint);
  };

  const ensureLoop = () => {
    if (!destroyed && rafId === 0) {
      lastSec = performance.now() / 1000;
      rafId = requestAnimationFrame(paint);
    }
  };

  const onPointerMove = (e: PointerEvent) => {
    if (!options.interactive) return;
    const rect = canvas.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    pointerX = Math.max(-1, Math.min(1, ((e.clientX - rect.left) / rect.width) * 2 - 1));
    pointerY = Math.max(-1, Math.min(1, ((e.clientY - rect.top) / rect.height) * 2 - 1));
    pointerInside = true;
    const cx = pointerX * 1.24;
    const cy = pointerY * 1.24;
    if (options.material === "plush" && lastLocalX !== null && lastLocalY !== null) {
      applyBrush(cx, cy, cx - lastLocalX, cy - lastLocalY);
    }
    lastLocalX = cx;
    lastLocalY = cy;
    ensureLoop();
  };

  const onPointerLeave = () => {
    pointerInside = false;
    lastLocalX = null;
    lastLocalY = null;
    ensureLoop();
  };

  const onClick = () => {
    if (!options.interactive) return;
    const gestures = ["wink", "nod", "hop"] as const;
    gesture = { kind: gestures[Math.floor(Math.random() * gestures.length)], start: performance.now() / 1000 };
    ensureLoop();
  };

  canvas.addEventListener("pointermove", onPointerMove);
  canvas.addEventListener("pointerleave", onPointerLeave);
  canvas.addEventListener("click", onClick);
  ensureLoop();

  return {
    update(next) {
      options = next;
      ensureLoop();
    },
    destroy() {
      destroyed = true;
      if (rafId) cancelAnimationFrame(rafId);
      canvas.removeEventListener("pointermove", onPointerMove);
      canvas.removeEventListener("pointerleave", onPointerLeave);
      canvas.removeEventListener("click", onClick);
    },
  };
}

export function renderEmployeeImIconToCanvas(
  targetCanvas: HTMLCanvasElement,
  input: { preset: EmployeeAvatarPreset; background: EmployeeImAvatarBackground; size: number },
): void {
  const parsed = parseEmployeeAvatarPreset(input.preset) ?? { shape: "cloud", color: "blue", material: "flat" };
  const outSize = input.size;
  targetCanvas.width = outSize;
  targetCanvas.height = outSize;
  const ctx = targetCanvas.getContext("2d");
  if (!ctx || typeof ctx.fillRect !== "function") return;
  if (typeof ctx.clearRect === "function") ctx.clearRect(0, 0, outSize, outSize);

  const palette = employeeAvatarColorPalette[parsed.color];
  if (input.background === "tinted") {
    if (typeof ctx.createLinearGradient === "function") {
      const grad = ctx.createLinearGradient(0, 0, outSize, outSize);
      grad.addColorStop(0, palette.tintLight[0]);
      grad.addColorStop(1, palette.tintLight[1]);
      ctx.fillStyle = grad;
    } else {
      ctx.fillStyle = palette.tintLight[0];
    }
    ctx.fillRect(0, 0, outSize, outSize);
  } else if (input.background === "dark") {
    if (typeof ctx.createLinearGradient === "function") {
      const grad = ctx.createLinearGradient(0, 0, outSize, outSize);
      grad.addColorStop(0, "#191c24");
      grad.addColorStop(1, "#101218");
      ctx.fillStyle = grad;
    } else {
      ctx.fillStyle = "#141720";
    }
    ctx.fillRect(0, 0, outSize, outSize);
  }

  const poster = buildEmployeeAvatarFrame(parsed.shape, parsed.color, "idle", 1.2, 0.16, -0.08, null, true, 0);
  const pad = input.background === "transparent" ? Math.round(outSize * 0.04) : Math.round(outSize * 0.11);
  const drawW = outSize - pad * 2;
  const neutralGroom = new Uint8Array(GROOM_SIZE * GROOM_SIZE * 4).fill(128);
  const rendered = getSharedGLDevice()?.draw(poster, parsed.material, neutralGroom, drawW, drawW, input.background === "dark");

  if (rendered && typeof ctx.drawImage === "function") {
    ctx.drawImage(rendered, pad, pad, drawW, drawW);
    return;
  }
  drawFallbackVectorPoster(ctx, poster, outSize, drawW);
}

export function downloadEmployeeImAvatarPng(input: {
  preset: EmployeeAvatarPreset;
  background: EmployeeImAvatarBackground;
  employeeName?: string;
}): string {
  const slug = (input.employeeName ?? "")
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9\u4e00-\u9fa5_-]+/g, "-")
    .replace(/^-+|-+$/g, "");
  const filename = slug ? `${slug}-${input.preset}-512.png` : `fusion-avatar-${input.preset}-512.png`;
  if (typeof document === "undefined") return filename;
  const parsed = parseEmployeeAvatarPreset(input.preset) ?? { shape: "cloud", color: "blue", material: "flat" };
  const exportCanvas = document.createElement("canvas");
  renderEmployeeImIconToCanvas(exportCanvas, { preset: input.preset, background: input.background, size: 512 });
  let href = "";
  try {
    const raw = typeof exportCanvas.toDataURL === "function" ? exportCanvas.toDataURL("image/png") : "";
    if (raw.startsWith("data:image/png")) href = raw;
  } catch {
    href = "";
  }
  if (!href) {
    const poster = buildEmployeeAvatarFrame(parsed.shape, parsed.color, "idle", 1.2, 0.16, -0.08, null, true, 0);
    const bg =
      input.background === "tinted"
        ? employeeAvatarColorPalette[parsed.color].tintLight[0]
        : input.background === "dark"
          ? "#141720"
          : null;
    href = buildFallbackSvgDataUrl(poster, bg);
  }
  const anchor = document.createElement("a");
  anchor.href = href;
  anchor.download = filename;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  return filename;
}
