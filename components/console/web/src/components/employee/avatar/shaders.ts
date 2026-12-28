export const EMPLOYEE_AVATAR_VERT_SHADER = `#version 300 es
precision highp float;
out vec2 vUv;
void main() {
  vec2 pos = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  vUv = pos;
  gl_Position = vec4(pos * 2.0 - 1.0, 0.0, 1.0);
}`;

export const EMPLOYEE_AVATAR_FRAG_SHADER = `#version 300 es
precision highp float;
in vec2 vUv;
out vec4 fragColor;

uniform float uTime;
uniform float uSize;
uniform int uShape;
uniform int uMaterial;
uniform float uDark;
uniform vec3 uBodyColor;
uniform vec3 uEyeColor;
uniform vec4 uTransform;
uniform vec2 uScale;
uniform vec2 uGaze;
uniform float uScanWave;
uniform vec4 uEyeL;
uniform vec4 uEyeR;
uniform vec4 uEyeExtra;
uniform sampler2D uGroom;

mat2 rot2(float a) {
  float c = cos(a), s = sin(a);
  return mat2(c, -s, s, c);
}

float sdRoundBox(vec2 p, vec2 b, float r) {
  vec2 q = abs(p) - b + r;
  return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - r;
}

float smin(float d1, float d2, float k) {
  float h = clamp(0.5 + 0.5 * (d2 - d1) / k, 0.0, 1.0);
  return mix(d2, d1, h) - k * h * (1.0 - h);
}

float sdHexagon(vec2 p, float r) {
  const vec3 k = vec3(-0.866025404, 0.5, 0.577350269);
  p = abs(p);
  p -= 2.0 * min(dot(k.xy, p), 0.0) * k.xy;
  p -= vec2(clamp(p.x, -k.z * r, k.z * r), r);
  return length(p) * sign(p.y);
}

float sdTrapezoid(vec2 p, float r1, float r2, float he) {
  vec2 k1 = vec2(r2, he);
  vec2 k2 = vec2(r2 - r1, 2.0 * he);
  p.x = abs(p.x);
  vec2 ca = vec2(p.x - min(p.x, (p.y < 0.0) ? r1 : r2), abs(p.y) - he);
  vec2 cb = p - k1 + k2 * clamp(dot(k1 - p, k2) / dot(k2, k2), 0.0, 1.0);
  float s = (cb.x < 0.0 && ca.y < 0.0) ? -1.0 : 1.0;
  return s * sqrt(min(dot(ca, ca), dot(cb, cb)));
}

float sdUnevenCapsuleY(vec2 p, float r1, float r2, float h) {
  p.x = abs(p.x);
  float b = (r1 - r2) / h;
  float a = sqrt(max(1e-5, 1.0 - b * b));
  float k = dot(p, vec2(-b, a));
  if (k < 0.0) return length(p) - r1;
  if (k > a * h) return length(p - vec2(0.0, h)) - r2;
  return dot(p, vec2(a, b)) - r1;
}

float sdAvatarBody(vec2 p, int shape) {
  if (shape == 0) {
    return smin(sdRoundBox(p, vec2(0.86, 0.30), 0.30), sdRoundBox(p, vec2(0.30, 0.86), 0.30), 0.28);
  }
  if (shape == 1) {
    return smin(sdRoundBox(p - vec2(0.0, 0.19), vec2(0.79, 0.52), 0.46), length(p - vec2(0.0, -0.20)) - 0.57, 0.24);
  }
  if (shape == 2) {
    float d = length(p) - 0.56;
    for (int i = 0; i < 6; i++) {
      float a = float(i) * 1.04719755;
      d = smin(d, length(p - vec2(cos(a), sin(a)) * 0.46) - 0.34, 0.11);
    }
    return d;
  }
  if (shape == 3) {
    float off = 0.33;
    float d1 = length(p - vec2(-off, -off)) - 0.46;
    float d2 = length(p - vec2( off, -off)) - 0.46;
    float d3 = length(p - vec2(-off,  off)) - 0.46;
    float d4 = length(p - vec2( off,  off)) - 0.46;
    return smin(smin(smin(d1, d2, 0.14), d3, 0.14), d4, 0.14);
  }
  if (shape == 4) {
    float base = sdRoundBox(p - vec2(0.0, 0.21), vec2(0.78, 0.31), 0.30);
    float cL = length(p - vec2(-0.38, 0.04)) - 0.37;
    float cM = length(p - vec2( 0.05, -0.21)) - 0.46;
    float cR = length(p - vec2( 0.45, 0.08)) - 0.32;
    return smin(smin(smin(base, cL, 0.13), cM, 0.14), cR, 0.12);
  }
  if (shape == 5) {
    return smin(sdTrapezoid(p - vec2(0.0, 0.02), 0.44, 0.04, 0.39) - 0.34, length(p - vec2(0.0, -0.16)) - 0.62, 0.12);
  }
  if (shape == 6) {
    if (p.y < -0.05) return length(p - vec2(0.0, -0.05)) - 0.76;
    return sdRoundBox(p - vec2(0.0, 0.02), vec2(0.76, 0.74), 0.28);
  }
  if (shape == 7) return sdHexagon(p, 0.60) - 0.21;
  if (shape == 8) {
    vec2 q = rot2(-0.22) * p;
    return smin(length(q - vec2(-0.15, 0.08)) - 0.66, length(q - vec2(0.24, -0.10)) - 0.54, 0.28);
  }
  if (shape == 9) {
    vec2 a = max(abs(p), vec2(1e-4));
    return (pow(pow(a.x, 3.7) + pow(a.y, 3.7), 1.0 / 3.7) - 0.79) * 0.94;
  }
  if (shape == 10) return length(p) - 0.84;
  if (shape == 11) return sdRoundBox(p, vec2(0.76), 0.25);
  if (shape == 12) return sdRoundBox(p, vec2(0.57, 0.84), 0.56);
  if (shape == 13) return sdRoundBox(p, vec2(0.70, 0.75), 0.18);
  if (shape == 14) return sdUnevenCapsuleY(vec2(p.x, 0.48 - p.y), 0.64, 0.21, 0.94);
  return sdRoundBox(rot2(0.78539816) * p, vec2(0.62), 0.19);
}

float sdEye(vec2 p, vec4 eye, float bend, float tilt) {
  vec2 q = rot2(-tilt) * (p - eye.xy);
  float normX = clamp(q.x / max(0.04, eye.z), -1.4, 1.4);
  q.y += bend * 0.075 * (1.0 - normX * normX * 0.85);
  return sdRoundBox(q, vec2(eye.z, eye.w), min(eye.z, eye.w));
}

float hash21(vec2 p) {
  p = fract(p * vec2(127.1, 311.7));
  p += dot(p, p + 34.23);
  return fract(p.x * p.y);
}

float vnoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = fract(p);
  vec2 u = f * f * (3.0 - 2.0 * f);
  return mix(
    mix(hash21(i), hash21(i + vec2(1.0, 0.0)), u.x),
    mix(hash21(i + vec2(0.0, 1.0)), hash21(i + vec2(1.0, 1.0)), u.x),
    u.y
  );
}

vec3 estimateNormal(vec2 p, float d, float bevel) {
  float e = 0.008;
  float dx = sdAvatarBody(p + vec2(e, 0.0), uShape) - sdAvatarBody(p - vec2(e, 0.0), uShape);
  float dy = sdAvatarBody(p + vec2(0.0, e), uShape) - sdAvatarBody(p - vec2(0.0, e), uShape);
  vec2 g = normalize(vec2(dx, dy) + 1e-6);
  float inside = clamp(-d / bevel, 0.0, 1.0);
  float z = sqrt(max(0.02, 1.0 - pow(1.0 - inside, 2.2)));
  return normalize(vec3(g * (1.0 - inside * 0.72), z));
}

vec3 spectrum(float t) {
  return 0.5 + 0.5 * cos(6.28318 * (t + vec3(0.0, 0.33, 0.67)));
}

void main() {
  vec2 scr = vec2(vUv.x * 2.0 - 1.0, (1.0 - vUv.y) * 2.0 - 1.0) * 1.24;
  float px = 2.48 / max(16.0, uSize);
  vec2 p = rot2(-uTransform.z) * (scr - uTransform.xy) / uScale;

  if (uMaterial == 2) {
    float borderW = 0.092;
    float breathFold = 0.022 * sin(uTime * 2.1) + clamp(uGaze.x * 0.03 - uGaze.y * 0.03, -0.03, 0.04);
    vec2 foldN = normalize(vec2(-0.74, 0.67));
    float side = dot(p, foldN) - (-0.68 - breathFold);
    float dShadow = sdAvatarBody(p - vec2(0.02, 0.055), uShape) - borderW;
    float shadowMask = (1.0 - smoothstep(-0.04, 0.09, dShadow)) * (side < 0.0 ? 0.0 : 1.0);
    vec4 outCol = vec4(vec3(0.0), shadowMask * (uDark > 0.5 ? 0.40 : 0.15));

    if (side >= 0.0) {
      float dBody = sdAvatarBody(p, uShape);
      float dSticker = dBody - borderW;
      float stickerCov = 1.0 - smoothstep(-px, px, dSticker);
      if (stickerCov > 0.001) {
        float bodyCov = 1.0 - smoothstep(-px, px, dBody);
        vec3 paper = uDark > 0.5 ? vec3(0.95, 0.96, 0.98) : vec3(1.0);
        paper = mix(paper, vec3(0.80, 0.83, 0.88), smoothstep(-px * 2.2, 0.0, dSticker) * (uDark > 0.5 ? 0.15 : 0.55));
        vec3 n = estimateNormal(p, dBody, 0.55);
        float dEye = min(sdEye(p, uEyeL, uEyeExtra.x, uEyeExtra.y), sdEye(p, uEyeR, uEyeExtra.z, uEyeExtra.w));
        vec3 fill = mix(uBodyColor, uEyeColor, 1.0 - smoothstep(-px, px, dEye));
        float holoPhase = dot(p, vec2(0.85, -0.55)) * 1.35 + uGaze.x * 0.65 - uGaze.y * 0.55 + n.x * 0.35;
        float sheen = pow(max(0.0, sin(holoPhase * 3.8)), 3.0) * 0.28;
        float glossBand = smoothstep(0.14, 0.0, abs(dot(p, vec2(0.7, 0.7)) - uGaze.x * 0.35 + 0.18)) * 0.22;
        vec3 frontRgb = mix(paper, fill + spectrum(holoPhase) * sheen + vec3(glossBand), bodyCov);
        vec2 pRef = p - 2.0 * side * foldN;
        float flapCov = 1.0 - smoothstep(-px, px, sdAvatarBody(pRef, uShape) - borderW);
        frontRgb *= (1.0 - exp(-side * 16.0) * 0.26 * flapCov);
        if (flapCov > 0.001) {
          float curl = clamp(side / 0.22, 0.0, 1.0);
          vec3 backPaper = mix(vec3(0.86, 0.88, 0.92), vec3(0.99, 0.99, 1.0), sqrt(curl));
          backPaper += vec3(0.08) * exp(-pow((curl - 0.32) * 5.0, 2.0));
          frontRgb = mix(frontRgb, backPaper, flapCov);
        }
        vec4 fg = vec4(frontRgb * stickerCov, stickerCov);
        outCol = fg + outCol * (1.0 - fg.a);
      }
    }
    fragColor = outCol;
    return;
  }

  if (uMaterial == 1) {
    float dRaw = sdAvatarBody(p, uShape);
    vec2 brush = (texture(uGroom, clamp(p * 0.5 + 0.5, 0.0, 1.0)).xy - 0.5) * 2.0;
    float angle = atan(p.y, p.x);
    float fringe = (vnoise(vec2(angle * 28.0, dRaw * 16.0)) - 0.5) * 0.026
                 + (vnoise(vec2(angle * 64.0 + brush.x * 4.0, 3.7)) - 0.5) * 0.015;
    float dFur = dRaw - fringe - dot(brush, normalize(p + 1e-5)) * 0.018;
    float cov = 1.0 - smoothstep(-px * 1.6, px * 1.8, dFur);
    float dFloor = length((scr - vec2(0.0, 0.94)) * vec2(1.0, 4.6)) - 0.65;
    vec4 outCol = vec4(vec3(0.0), (1.0 - smoothstep(-0.15, 0.22, dFloor)) * (uDark > 0.5 ? 0.32 : 0.12));

    if (cov > 0.001) {
      vec3 n = estimateNormal(p, dRaw, 0.64);
      vec2 flow = normalize(normalize(p * vec2(0.65, 0.45) + vec2(0.0, 0.55)) + brush * 2.35 + 1e-5);
      float strand = 0.0;
      for (int i = 0; i < 5; i++) strand += vnoise(p * 26.0 + flow * (float(i) - 2.0) * 0.85) * 0.2;
      float fineStrand = 0.0;
      for (int i = 0; i < 3; i++) fineStrand += vnoise(p * 54.0 + flow * float(i) * 0.9) / 3.0;
      float furTex = (strand - 0.5) * 0.22 + (fineStrand - 0.5) * 0.14;
      float diff = clamp(dot(n, normalize(vec3(-0.38, -0.58, 0.72))) * 0.55 + 0.52, 0.0, 1.0);
      float rim = pow(1.0 - max(0.0, n.z), 2.1);
      float groomSheen = dot(brush, vec2(-0.35, -0.55)) * 0.16 - length(brush) * 0.04;
      vec3 plushCol = uBodyColor * (0.77 + 0.34 * diff + furTex + groomSheen) + mix(uBodyColor, vec3(1.0), 0.55) * rim * 0.34;
      float dEye = min(sdEye(p, uEyeL, uEyeExtra.x, uEyeExtra.y), sdEye(p, uEyeR, uEyeExtra.z, uEyeExtra.w));
      plushCol *= mix(0.74, 1.0, smoothstep(0.0, 0.072, max(0.0, dEye)));
      float eyeCov = 1.0 - smoothstep(-px * 1.1, px * 1.1, dEye);
      if (eyeCov > 0.001) {
        vec3 bead = uEyeColor + vec3(0.14) * pow(clamp(-dEye / 0.09, 0.0, 1.0), 2.0) * max(0.0, -p.y + 0.4);
        float catchL = 1.0 - smoothstep(0.012, 0.025, length(p - (uEyeL.xy + vec2(-uEyeL.z * 0.28, -uEyeL.w * 0.32))));
        float catchR = 1.0 - smoothstep(0.012, 0.025, length(p - (uEyeR.xy + vec2(-uEyeR.z * 0.28, -uEyeR.w * 0.32))));
        bead += vec3(0.65) * (catchL + catchR) * smoothstep(0.045, 0.09, uEyeL.w) * (uEyeColor.r > 0.5 ? 0.0 : 1.0);
        plushCol = mix(plushCol, bead, eyeCov);
      }
      vec4 fg = vec4(clamp(plushCol, 0.0, 1.0) * cov, cov);
      outCol = fg + outCol * (1.0 - fg.a);
    }
    fragColor = outCol;
    return;
  }

  if (uMaterial == 3) {
    float dBody = sdAvatarBody(p, uShape);
    float cov = 1.0 - smoothstep(-px, px, dBody);
    if (cov <= 0.001) { fragColor = vec4(0.0); return; }
    vec3 n = estimateNormal(p, dBody, 0.32);
    vec3 casing = mix(vec3(0.07, 0.08, 0.10), vec3(0.16, 0.18, 0.22), pow(1.0 - n.z, 2.4));
    float cols = uSize < 64.0 ? 13.0 : 27.0;
    float pitch = 1.72 / cols;
    vec2 cellCenter = floor(p / pitch + 0.5) * pitch;
    vec2 local = (p - cellCenter) / pitch;
    float insideScreen = 1.0 - smoothstep(-0.07, -0.02, sdAvatarBody(cellCenter, uShape));
    float dEyeCell = min(sdEye(cellCenter, uEyeL, uEyeExtra.x, uEyeExtra.y), sdEye(cellCenter, uEyeR, uEyeExtra.z, uEyeExtra.w));
    float dEyeExact = min(sdEye(p, uEyeL, uEyeExtra.x, uEyeExtra.y), sdEye(p, uEyeR, uEyeExtra.z, uEyeExtra.w));
    float ledMask = 1.0 - smoothstep(-0.08, 0.09, length(local) - 0.33);
    float wave = uScanWave > 0.001 ? exp(-abs(cellCenter.y - mix(-0.9, 0.9, uScanWave)) * 8.0) * 0.38 : 0.0;
    float eyeLit = 1.0 - smoothstep(-pitch * 0.45, pitch * 0.45, mix(dEyeCell, dEyeExact, 0.35));
    vec3 activeColor = mix(max(uBodyColor, vec3(0.18, 0.32, 0.45)) * (0.72 + wave), vec3(0.98, 0.99, 1.0) * 1.15, eyeLit);
    float core = 1.0 - smoothstep(0.0, 0.32, length(local));
    float bloom = exp(-length(local) * 3.4) * (0.28 + eyeLit * 0.35);
    vec3 screenCol = mix(casing, vec3(0.035, 0.04, 0.055), ledMask * insideScreen);
    screenCol += activeColor * (ledMask * (0.68 + 0.45 * core) + bloom * 0.45) * insideScreen;
    fragColor = vec4(clamp(screenCol, 0.0, 1.0) * cov, cov);
    return;
  }

  float dBody = sdAvatarBody(p, uShape);
  float cov = 1.0 - smoothstep(-px, px, dBody);
  if (cov <= 0.001) { fragColor = vec4(0.0); return; }
  float dEye = min(sdEye(p, uEyeL, uEyeExtra.x, uEyeExtra.y), sdEye(p, uEyeR, uEyeExtra.z, uEyeExtra.w));
  vec3 col = mix(uBodyColor, uEyeColor, 1.0 - smoothstep(-px, px, dEye));
  fragColor = vec4(col * cov, cov);
}`;
