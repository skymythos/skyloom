/**
 * 真实浏览器 DOM 几何不变量引擎（第三层门禁）。
 * 导出 `evaluatePageLayout(page, options)` 与可序列化的 `probeLayoutInvariants(options)`。
 */
import { execFileSync } from "node:child_process";
import { existsSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const LAYOUT_INVARIANT_RULES = [
  "track-alignment",
  "control-height-wrap",
  "row-vertical-center",
  "container-clip-overflow",
  "interactive-overlap",
  "nested-vertical-scroll",
  "control-text-truncation",
  "section-adjacent-clearance",
];

function describeNode(el) {
  if (!el || el.nodeType !== 1) return "unknown";
  const tag = el.tagName.toLowerCase();
  const id = el.id ? `#${el.id}` : "";
  const slot = el.getAttribute("data-slot");
  const role = el.getAttribute("role");
  const raw = (el.textContent || "").replace(/\s+/g, " ").trim();
  return `${tag}${id}${slot ? `[data-slot="${slot}"]` : ""}${role ? `[role="${role}"]` : ""}${raw ? ` "${raw.slice(0, 28)}"` : ""}`;
}

function isClippedToZero(el, style) {
  if (style.display === "none") return true;
  if (style.visibility === "hidden" || style.visibility === "collapse") return true;
  if (Number.parseFloat(style.opacity) <= 0) return true;
  const rect = el.getBoundingClientRect();
  return rect.width < 2 || rect.height < 2;
}

function getEffectiveRect(el) {
  const clipModes = new Set(["hidden", "clip", "scroll", "auto"]);
  let { left, top, right, bottom } = el.getBoundingClientRect();
  for (let cur = el.parentElement; cur && cur !== document.documentElement; cur = cur.parentElement) {
    const cs = getComputedStyle(cur);
    const clipsX = clipModes.has(cs.overflowX);
    const clipsY = clipModes.has(cs.overflowY);
    if (!clipsX && !clipsY) continue;
    const cr = cur.getBoundingClientRect();
    if (clipsX) { left = Math.max(left, cr.left); right = Math.min(right, cr.right); }
    if (clipsY) { top = Math.max(top, cr.top); bottom = Math.min(bottom, cr.bottom); }
    if (right - left < 2 || bottom - top < 2) return null;
  }
  return { left, top, right, bottom, width: right - left, height: bottom - top };
}

function isElementVisible(el) {
  if (!el || el.nodeType !== 1) return false;
  if (typeof el.checkVisibility === "function" && !el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true })) {
    return false;
  }
  if (isClippedToZero(el, getComputedStyle(el))) return false;
  return getEffectiveRect(el) !== null;
}

function measureControlHeightToken() {
  const probe = document.createElement("div");
  probe.style.cssText = "position:absolute;left:-9999px;top:0;height:var(--td-comp-size-m);width:1px;pointer-events:none;";
  document.body.append(probe);
  const height = Number.parseFloat(getComputedStyle(probe).height);
  probe.remove();
  return Number.isFinite(height) && height > 0 ? height : null;
}

function isTopLevelInTrack(el, track) {
  for (let cur = el.parentElement; cur && cur !== track; cur = cur.parentElement) {
    if (cur.matches('[data-slot="page-section"], [role="dialog"], [role="alertdialog"], [data-slot="drawer-content"], [data-slot="card"], [data-slot="table-container"]')) {
      return false;
    }
  }
  return true;
}

function collectTrackGroups() {
  const selector = '[data-slot="page-header"], [data-slot="page-toolbar"], [data-slot="page-section"], [data-slot="table-container"]';
  const groups = new Map();
  for (const el of document.querySelectorAll(selector)) {
    if (!isElementVisible(el)) continue;
    const track = el.closest('[data-slot="page-column"], [data-slot="page-frame"]');
    if (!track || !isTopLevelInTrack(el, track)) continue;
    if (!groups.has(track)) groups.set(track, []);
    groups.get(track).push({ el, rect: el.getBoundingClientRect() });
  }
  return groups;
}

function findTrackReference(track, items) {
  const tr = track.getBoundingClientRect();
  const cs = getComputedStyle(track);
  const padL = Number.parseFloat(cs.paddingLeft) || 0;
  const padR = Number.parseFloat(cs.paddingRight) || 0;
  const borL = Number.parseFloat(cs.borderLeftWidth) || 0;
  const borR = Number.parseFloat(cs.borderRightWidth) || 0;
  const contentLeft = tr.left + padL + borL;
  const contentWidth = tr.width - padL - padR - borL - borR;
  return items.find((item) => Math.abs(item.rect.left - contentLeft) <= 1.5 && Math.abs(item.rect.width - contentWidth) <= 1.5) ?? items[0];
}

function checkTrackAlignment(violations, metrics) {
  for (const [track, items] of collectTrackGroups().entries()) {
    if (items.length < 2) continue;
    metrics.checkedTracks += 1;
    const ref = findTrackReference(track, items);
    for (const item of items) {
      const leftDelta = Math.abs(item.rect.left - ref.rect.left);
      const widthDelta = Math.abs(item.rect.width - ref.rect.width);
      if (leftDelta > 1.5 || widthDelta > 1.5) {
        violations.push({
          rule: "track-alignment",
          severity: "error",
          selector: describeNode(item.el),
          message: `Track alignment mismatch: left delta ${leftDelta.toFixed(1)}px, width delta ${widthDelta.toFixed(1)}px (limit 1.5px)`,
          details: { track: describeNode(track), reference: describeNode(ref.el), leftDelta, widthDelta, actualLeft: item.rect.left, expectedLeft: ref.rect.left, actualWidth: item.rect.width, expectedWidth: ref.rect.width },
        });
      }
    }
  }
}

function isControlExempt(el) {
  if (el.classList.contains("h-auto") || el.getAttribute("data-size") === "icon") return true;
  if (el.hasAttribute("data-multiline") || el.hasAttribute("data-wrap")) return true;
  return Boolean(el.closest('[data-multiline="true"], [data-wrap="true"]'));
}

function checkControlHeightWrap(violations, metrics) {
  const expected = measureControlHeightToken();
  metrics.controlHeightTokenPx = expected;
  if (!expected) return;
  const selector = 'button.t-button.t-size-m, [data-slot="select-trigger"], [data-slot="combobox-trigger"], input.t-input';
  for (const el of document.querySelectorAll(selector)) {
    if (!isElementVisible(el) || isControlExempt(el)) continue;
    metrics.checkedControls += 1;
    const rect = el.getBoundingClientRect();
    if (rect.height > expected + 4) {
      violations.push({
        rule: "control-height-wrap",
        severity: "error",
        selector: describeNode(el),
        message: `Control height ${rect.height.toFixed(1)}px exceeds --td-comp-size-m (${expected.toFixed(1)}px) + 4px`,
        details: { expectedHeight: expected, actualHeight: rect.height, delta: rect.height - expected },
      });
    }
  }
}

function groupRowItems(items) {
  const rows = [];
  for (const item of items) {
    const match = rows.find((row) => row.some((other) => Math.min(item.rect.bottom, other.rect.bottom) - Math.max(item.rect.top, other.rect.top) > 2));
    if (match) match.push(item);
    else rows.push([item]);
  }
  return rows;
}

function checkRowVerticalCenter(violations, metrics) {
  for (const container of document.querySelectorAll('[data-slot="page-toolbar"], [data-slot="page-actions"], [data-slot="task-action-toolbar"], [role="toolbar"], [role="toolbar"] > [role="group"]')) {
    if (!isElementVisible(container)) continue;
    const children = Array.from(container.children).filter(isElementVisible).map((el) => {
      const rect = el.getBoundingClientRect();
      return { el, rect, centerY: (rect.top + rect.bottom) / 2 };
    });
    for (const row of groupRowItems(children)) {
      if (row.length < 2) continue;
      metrics.checkedRows += 1;
      const centers = row.map((item) => item.centerY);
      const span = Math.max(...centers) - Math.min(...centers);
      if (span > 2.5) {
        const ref = row[0];
        const worst = row.reduce((a, b) => (Math.abs(b.centerY - ref.centerY) > Math.abs(a.centerY - ref.centerY) ? b : a));
        violations.push({
          rule: "row-vertical-center",
          severity: "error",
          selector: describeNode(worst.el),
          message: `Row vertical center spread ${span.toFixed(1)}px exceeds 2.5px in ${describeNode(container)}`,
          details: { container: describeNode(container), span, centers, worstCenterY: worst.centerY, refCenterY: ref.centerY },
        });
      }
    }
  }
}

function isHorizontalScrollExempt(el, boundary) {
  for (let cur = el; cur && cur !== boundary; cur = cur.parentElement) {
    if (cur.matches('[data-slot="table-container"], pre, code, .monaco-editor, .xterm, .react-flow')) return true;
    const cs = getComputedStyle(cur);
    if (cs.overflowX === "auto" || cs.overflowX === "scroll" || cs.position === "fixed" || cs.position === "sticky") return true;
  }
  return false;
}

function inspectContainerChild(child, cRect, container) {
  const cs = getComputedStyle(child);
  const rect = child.getBoundingClientRect();
  const isTruncate = child.classList.contains("truncate") || cs.textOverflow === "ellipsis";
  if (isTruncate) return null;
  if (rect.right > cRect.right + 1.5) {
    return {
      rule: "container-clip-overflow",
      severity: "error",
      selector: describeNode(child),
      message: `Child overflows container ${describeNode(container)} right edge by ${(rect.right - cRect.right).toFixed(1)}px`,
      details: { container: describeNode(container), containerRight: cRect.right, childRight: rect.right, overflowPx: rect.right - cRect.right },
    };
  }
  const clipped = (cs.overflowX === "hidden" || cs.overflowX === "clip") && child.clientWidth > 0 && child.scrollWidth > child.clientWidth + 2;
  if (!clipped) return null;
  return {
    rule: "container-clip-overflow",
    severity: "error",
    selector: describeNode(child),
    message: `Child clipped inside ${describeNode(container)}: scrollWidth ${child.scrollWidth} > clientWidth ${child.clientWidth}`,
    details: { container: describeNode(container), scrollWidth: child.scrollWidth, clientWidth: child.clientWidth },
  };
}

function checkContainerDescendants(container, violations) {
  const cRect = container.getBoundingClientRect();
  for (const child of container.querySelectorAll("*")) {
    if (!isElementVisible(child) || isHorizontalScrollExempt(child, container)) continue;
    const hit = inspectContainerChild(child, cRect, container);
    if (hit) { violations.push(hit); return; }
  }
}

function checkContainerClipOverflow(violations, metrics) {
  metrics.documentScrollWidth = document.documentElement.scrollWidth;
  metrics.windowInnerWidth = window.innerWidth;
  if (metrics.documentScrollWidth > metrics.windowInnerWidth + 1) {
    violations.push({
      rule: "container-clip-overflow",
      severity: "error",
      selector: "html",
      message: `Document horizontal overflow: scrollWidth ${metrics.documentScrollWidth}px > innerWidth ${metrics.windowInnerWidth}px`,
      details: { scrollWidth: metrics.documentScrollWidth, innerWidth: metrics.windowInnerWidth },
    });
  }
  for (const container of document.querySelectorAll('[data-slot="page-frame"], [data-slot="page-section"], [data-slot="page-form-field"], [data-slot="alert"]')) {
    if (!isElementVisible(container)) continue;
    const cs = getComputedStyle(container);
    if (cs.overflowX === "auto" || cs.overflowX === "scroll") continue;
    metrics.checkedContainers += 1;
    checkContainerDescendants(container, violations);
  }
}

function getOverlayLayerRoot(el) {
  const overlay = el.closest('[role="dialog"], [role="alertdialog"], [data-slot="dialog-content"], [data-slot="drawer-content"], [data-slot="popover-content"], [data-slot="select-content"], [data-slot="dropdown-menu-content"], [data-slot="tooltip-content"], [data-radix-popper-content-wrapper], [data-sonner-toaster]');
  if (overlay) return overlay;
  for (let cur = el; cur && cur !== document.body; cur = cur.parentElement) {
    if (getComputedStyle(cur).position === "fixed") return cur;
  }
  return document.body;
}

function checkLayerPairwiseOverlap(items, violations) {
  for (let i = 0; i < items.length; i++) {
    for (let j = i + 1; j < items.length; j++) {
      const a = items[i];
      const b = items[j];
      if (a.el.contains(b.el) || b.el.contains(a.el)) continue;
      const overlapW = Math.min(a.rect.right, b.rect.right) - Math.max(a.rect.left, b.rect.left);
      const overlapH = Math.min(a.rect.bottom, b.rect.bottom) - Math.max(a.rect.top, b.rect.top);
      if (overlapW > 2 && overlapH > 2) {
        violations.push({
          rule: "interactive-overlap",
          severity: "error",
          selector: `${describeNode(a.el)} <> ${describeNode(b.el)}`,
          message: `Interactive controls overlap by ${overlapW.toFixed(1)}x${overlapH.toFixed(1)}px`,
          details: { first: describeNode(a.el), second: describeNode(b.el), overlapW, overlapH },
        });
      }
    }
  }
}

function checkInteractiveOverlap(violations, metrics) {
  const byLayer = new Map();
  for (const el of document.querySelectorAll('button, input, select, textarea, [role="combobox"], [role="tab"], a[href]')) {
    if (!isElementVisible(el)) continue;
    const rect = getEffectiveRect(el);
    if (!rect) continue;
    metrics.checkedInteractives += 1;
    const layer = getOverlayLayerRoot(el);
    if (!byLayer.has(layer)) byLayer.set(layer, []);
    byLayer.get(layer).push({ el, rect });
  }
  for (const items of byLayer.values()) checkLayerPairwiseOverlap(items, violations);
}

function isExemptScrollHost(el) {
  return el.matches('textarea, pre, code, [role="listbox"], .monaco-editor, .xterm') || Boolean(el.closest(".monaco-editor, .xterm"));
}

function isActiveVerticalScrollHost(el) {
  if (!isElementVisible(el) || isExemptScrollHost(el)) return false;
  const cs = getComputedStyle(el);
  const scrollableY = cs.overflowY === "auto" || cs.overflowY === "scroll";
  return scrollableY && el.clientHeight > 0 && el.scrollHeight > el.clientHeight + 2;
}

function findScrollAncestor(host, activeHosts) {
  for (let cur = host.parentElement; cur; cur = cur.parentElement) {
    if (activeHosts.has(cur)) return cur;
  }
  return null;
}

function checkNestedVerticalScroll(violations, metrics) {
  const activeHosts = new Set();
  for (const el of document.querySelectorAll("*")) {
    if (isActiveVerticalScrollHost(el)) activeHosts.add(el);
  }
  metrics.checkedScrollHosts = activeHosts.size;
  for (const host of activeHosts) {
    const anc = findScrollAncestor(host, activeHosts);
    if (!anc) continue;
    violations.push({
      rule: "nested-vertical-scroll",
      severity: "error",
      selector: `${describeNode(anc)} >> ${describeNode(host)}`,
      message: `Nested vertical scroll containers: ancestor ${describeNode(anc)} and descendant ${describeNode(host)}`,
      details: { ancestor: describeNode(anc), descendant: describeNode(host), ancestorScrollHeight: anc.scrollHeight, ancestorClientHeight: anc.clientHeight, descendantScrollHeight: host.scrollHeight, descendantClientHeight: host.clientHeight },
    });
  }
}

function isTruncatedTextAllowed(el) {
  return el.hasAttribute("data-allow-truncate") || Boolean(el.closest("[data-allow-truncate]"));
}

function checkControlTextTruncation(violations, metrics) {
  const selector = '[data-slot="select-trigger"], [data-slot="combobox-trigger"], button.t-button, [role="tab"]';
  for (const control of document.querySelectorAll(selector)) {
    if (!isElementVisible(control) || isTruncatedTextAllowed(control)) continue;
    metrics.checkedTruncations += 1;
    const candidates = [control, ...control.querySelectorAll("*")];
    for (const node of candidates) {
      if (!isElementVisible(node) || isTruncatedTextAllowed(node)) continue;
      const cs = getComputedStyle(node);
      const clips = cs.overflowX === "hidden" || cs.overflowX === "clip" || cs.textOverflow === "ellipsis";
      if (!clips || node.clientWidth <= 0) continue;
      if (node.scrollWidth > node.clientWidth + 2) {
        violations.push({
          rule: "control-text-truncation",
          severity: "error",
          selector: describeNode(control),
          message: `Control text truncated in ${describeNode(control)}: scrollWidth ${node.scrollWidth} > clientWidth ${node.clientWidth}`,
          details: { control: describeNode(control), target: describeNode(node), scrollWidth: node.scrollWidth, clientWidth: node.clientWidth },
        });
        break;
      }
    }
  }
}

function findNextVisibleBlockAfterGrid(grid) {
  let branch = grid;
  while (
    branch.parentElement &&
    !branch.parentElement.matches('[data-slot="page-column"], [data-slot="page-frame"], [data-slot="page-section"], section, main, body')
  ) {
    const visibleSiblings = Array.from(branch.parentElement.children).filter(isElementVisible);
    if (visibleSiblings.length === 1) branch = branch.parentElement;
    else break;
  }
  for (let next = branch.nextElementSibling; next; next = next.nextElementSibling) {
    if (isElementVisible(next)) return next;
  }
  return null;
}

function findAdjacentBorderedOrNav(container) {
  const candidates = [container, ...container.querySelectorAll('nav, [data-slot="catalog-pagination"], [data-slot="page-section"]')];
  return candidates.find((el) => {
    if (!isElementVisible(el)) return false;
    if (el.matches('nav, [data-slot="catalog-pagination"]')) return true;
    return Number.parseFloat(getComputedStyle(el).borderTopWidth) >= 0.5;
  }) ?? null;
}

function checkSectionAdjacentClearance(violations, metrics) {
  for (const grid of document.querySelectorAll('[data-slot$="-grid"]')) {
    if (!isElementVisible(grid)) continue;
    const next = findNextVisibleBlockAfterGrid(grid);
    if (!next) continue;
    const target = findAdjacentBorderedOrNav(next);
    if (!target) continue;
    metrics.checkedClearances += 1;
    const clearance = target.getBoundingClientRect().top - grid.getBoundingClientRect().bottom;
    if (clearance >= -4 && clearance < 12) {
      violations.push({
        rule: "section-adjacent-clearance",
        severity: "error",
        selector: `${describeNode(grid)} -> ${describeNode(target)}`,
        message: `Insufficient clearance (${clearance.toFixed(1)}px < 12px) between ${describeNode(grid)} and ${describeNode(target)}`,
        details: { grid: describeNode(grid), adjacent: describeNode(target), clearancePx: clearance },
      });
    }
  }
}

function runLayoutProbes(options = {}) {
  const ignored = new Set(options.ignoreRules || []);
  const maxPerRule = options.maxViolationsPerRule || 50;
  const allViolations = [];
  const metrics = { documentScrollWidth: 0, windowInnerWidth: 0, controlHeightTokenPx: null, checkedTracks: 0, checkedControls: 0, checkedRows: 0, checkedContainers: 0, checkedInteractives: 0, checkedScrollHosts: 0, checkedTruncations: 0, checkedClearances: 0 };
  const runners = [
    ["track-alignment", checkTrackAlignment], ["control-height-wrap", checkControlHeightWrap],
    ["row-vertical-center", checkRowVerticalCenter], ["container-clip-overflow", checkContainerClipOverflow],
    ["interactive-overlap", checkInteractiveOverlap], ["nested-vertical-scroll", checkNestedVerticalScroll],
    ["control-text-truncation", checkControlTextTruncation], ["section-adjacent-clearance", checkSectionAdjacentClearance],
  ];
  for (const [rule, fn] of runners) {
    if (ignored.has(rule)) continue;
    const bucket = [];
    fn(bucket, metrics);
    allViolations.push(...bucket.slice(0, maxPerRule));
  }
  return { ok: allViolations.length === 0, violationCount: allViolations.length, violations: allViolations, metrics };
}

const PROBE_HELPERS = [
  describeNode, isClippedToZero, getEffectiveRect, isElementVisible, measureControlHeightToken,
  isTopLevelInTrack, collectTrackGroups, findTrackReference, checkTrackAlignment, isControlExempt,
  checkControlHeightWrap, groupRowItems, checkRowVerticalCenter, isHorizontalScrollExempt,
  inspectContainerChild, checkContainerDescendants, checkContainerClipOverflow, getOverlayLayerRoot,
  checkLayerPairwiseOverlap, checkInteractiveOverlap, isExemptScrollHost, isActiveVerticalScrollHost,
  findScrollAncestor, checkNestedVerticalScroll, isTruncatedTextAllowed, checkControlTextTruncation,
  findNextVisibleBlockAfterGrid, findAdjacentBorderedOrNav, checkSectionAdjacentClearance, runLayoutProbes,
];

// Compose top-level small check functions into one Playwright-serializable probe function.
export const probeLayoutInvariants = new Function(
  "options",
  `${PROBE_HELPERS.map((fn) => fn.toString()).join("\n")}\nreturn runLayoutProbes(options);`,
);

export async function evaluatePageLayout(page, options = {}) {
  return page.evaluate(probeLayoutInvariants, options);
}

export function resolvePlaywrightCore(explicitDir) {
  const here = path.dirname(fileURLToPath(import.meta.url));
  const repoRoot = path.resolve(here, "../..");
  let commonRoot = repoRoot;
  try {
    const commonDir = execFileSync("git", ["rev-parse", "--git-common-dir"], { cwd: here, encoding: "utf8" }).trim();
    commonRoot = path.dirname(path.resolve(here, commonDir));
  } catch { /* fallback to repoRoot */ }
  const stateDir = process.env.FUSION_LOCAL_VERIFY_DIR;
  const candidates = [
    explicitDir,
    process.env.PLAYWRIGHT_MODULE,
    stateDir ? path.join(stateDir, "tools/node_modules/playwright-core") : null,
    path.join(repoRoot, ".fusion/local-verify/tools/node_modules/playwright-core"),
    path.join(commonRoot, ".fusion/local-verify/tools/node_modules/playwright-core"),
  ].filter(Boolean);
  for (const candidate of candidates) {
    if (existsSync(candidate)) return createRequire(import.meta.url)(candidate);
  }
  return createRequire(import.meta.url)("playwright-core");
}

export function resolveChromeExecutable(explicitPath) {
  const candidates = [
    explicitPath,
    process.env.FUSION_CHROME,
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/usr/bin/google-chrome-stable",
    "/usr/bin/google-chrome",
    "/usr/local/bin/google-chrome",
    "/opt/google/chrome/chrome",
  ].filter(Boolean);
  const found = candidates.find((p) => existsSync(p));
  if (!found) throw new Error("缺少 Chrome 可执行文件，请设置 FUSION_CHROME。");
  return found;
}
