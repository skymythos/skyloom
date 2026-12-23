import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import {
  evaluatePageLayout,
  probeLayoutInvariants,
  resolveChromeExecutable,
  resolvePlaywrightCore,
} from "./layout-invariants.mjs";

const { chromium } = resolvePlaywrightCore();
const chrome = resolveChromeExecutable();

const BASE_CSS = `
  :root { --td-comp-size-m: 32px; }
  * { box-sizing: border-box; }
  html, body { margin: 0; padding: 0; font-family: system-ui, sans-serif; font-size: 14px; }
  [data-slot="page-frame"] { width: 100%; padding: 24px 32px; }
  [data-slot="page-column"] { max-width: 960px; margin: 0 auto; display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; }
  [data-slot="page-header"] { display: flex; align-items: center; justify-content: space-between; gap: 16px; }
  [data-slot="page-actions"] { display: flex; align-items: center; gap: 8px; }
  [data-slot="page-toolbar"] { display: flex; align-items: center; gap: 8px; }
  [data-slot="page-section"] { border-top: 1px solid #ddd; padding-top: 16px; min-width: 0; }
  [data-slot="page-form-field"] { display: grid; gap: 6px; min-width: 0; }
  [data-slot="alert"] { border: 1px solid #ddd; padding: 12px 16px; min-width: 0; }
  [data-slot="table-container"] { width: 100%; overflow-x: auto; }
  .t-button.t-size-m, [data-slot="select-trigger"], [data-slot="combobox-trigger"], input.t-input {
    height: var(--td-comp-size-m); padding: 0 12px; border: 1px solid #ccc; background: #fff;
    display: inline-flex; align-items: center; font-size: 13px; line-height: 1; white-space: nowrap;
  }
  .h-auto { height: auto; padding: 8px 12px; white-space: normal; line-height: 20px; }
  .truncate { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 100%; display: block; }
`;

function renderPageHtml(extraCss = "", bodyExtra = "") {
  return `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><style>${BASE_CSS}\n${extraCss}</style></head>
<body>
  <div data-slot="page-frame">
    <div data-slot="page-column">
      <header data-slot="page-header">
        <div><h1>Console Page</h1></div>
        <div data-slot="page-actions">
          <button type="button" class="t-button t-size-m">Export</button>
          <button type="button" class="t-button t-size-m" id="primary-btn">Create</button>
        </div>
      </header>
      <div data-slot="page-toolbar">
        <label data-slot="page-search"><input class="t-input" aria-label="Search" placeholder="Search"></label>
        <button type="button" data-slot="select-trigger">All</button>
        <button type="button" data-slot="combobox-trigger">Owner</button>
        <button type="button" class="t-button t-size-m" id="toolbar-btn">Filter</button>
      </div>
      <section data-slot="page-section" id="main-section">
        <div data-slot="page-form-field">
          <span class="truncate">Very long single-line label that safely truncates inside its container without overflowing</span>
          <button type="button" class="t-button t-size-m h-auto">Explicitly allowed multiline button label</button>
          <button type="button" class="t-button t-size-m" data-size="icon" style="height:48px;width:48px;">+</button>
        </div>
        <div data-slot="alert" style="margin-top:12px;">Healthy alert notice</div>
        <div data-slot="table-container" style="margin-top:12px;">
          <table style="width:1400px;"><tr><td>Wide table inside overflow-x-auto</td></tr></table>
        </div>
        <textarea style="height:60px;overflow-y:auto;width:240px;">line1\nline2\nline3\nline4\nline5</textarea>
        <div class="monaco-editor" style="height:80px;overflow-y:auto;">
          <div class="monaco-scrollable-element" style="height:60px;overflow-y:auto;">
            <div style="height:240px;">code</div>
          </div>
        </div>
        <div style="display:none;"><button type="button" class="t-button t-size-m">Hidden</button></div>
      </section>
      ${bodyExtra}
    </div>
  </div>
  <div role="dialog" style="position:fixed;right:16px;bottom:16px;background:#fff;border:1px solid #999;padding:8px;">
    <button type="button" class="t-button t-size-m">Dialog Action</button>
  </div>
</body>
</html>`;
}

let browser;
before(async () => {
  browser = await chromium.launch({ executablePath: chrome, args: ["--no-sandbox"] });
});
after(async () => {
  if (browser) await browser.close();
});

async function runOnHtml(html) {
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  try {
    await page.setContent(html, { waitUntil: "load" });
    return await evaluatePageLayout(page);
  } finally {
    await page.close();
  }
}

test("compliant page reports zero layout invariant violations", async () => {
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  try {
    await page.setContent(renderPageHtml(), { waitUntil: "load" });
    const result = await evaluatePageLayout(page);
    assert.equal(result.ok, true, JSON.stringify(result.violations, null, 2));
    assert.equal(result.violationCount, 0);
    assert.ok(result.metrics.checkedTracks >= 1);
    assert.ok(result.metrics.checkedControls >= 4);
    assert.ok(result.metrics.checkedRows >= 2);
    assert.ok(result.metrics.checkedContainers >= 3);
    assert.ok(result.metrics.checkedInteractives >= 6);
    const directProbe = await page.evaluate(probeLayoutInvariants, {});
    assert.equal(directProbe.violationCount, 0);
  } finally {
    await page.close();
  }
});

test("detects track-alignment when page-header is indented 12px", async () => {
  const res = await runOnHtml(renderPageHtml(`[data-slot="page-header"] { margin-left: 12px; }`));
  const hit = res.violations.find((v) => v.rule === "track-alignment");
  assert.ok(hit, `Expected track-alignment violation, got: ${JSON.stringify(res.violations)}`);
  assert.ok(hit.details.leftDelta >= 11.5);
});

test("detects control-height-wrap when button wraps onto two lines", async () => {
  const wrappedHtml = renderPageHtml(
    `#toolbar-btn.t-button.t-size-m { width: 84px; height: max-content; white-space: normal; line-height: 20px; padding: 6px 8px; }`,
  ).replace('id="toolbar-btn">Filter</button>', 'id="toolbar-btn">Wrapped Two Line Button</button>');
  const wrappedRes = await runOnHtml(wrappedHtml);
  const hit = wrappedRes.violations.find((v) => v.rule === "control-height-wrap");
  assert.ok(hit, `Expected control-height-wrap violation, got: ${JSON.stringify(wrappedRes.violations)}`);
  assert.ok(hit.details.actualHeight > hit.details.expectedHeight + 4);
});

test("detects row-vertical-center when toolbar controls have 8px vertical offset", async () => {
  const res = await runOnHtml(renderPageHtml(`#toolbar-btn { margin-top: 16px; }`));
  const hit = res.violations.find((v) => v.rule === "row-vertical-center");
  assert.ok(hit, `Expected row-vertical-center violation, got: ${JSON.stringify(res.violations)}`);
  assert.ok(hit.details.span >= 7.5);
});

test("detects interactive-overlap when buttons are squeezed into overlap", async () => {
  const res = await runOnHtml(renderPageHtml(`#primary-btn { margin-left: -36px; }`));
  const hit = res.violations.find((v) => v.rule === "interactive-overlap");
  assert.ok(hit, `Expected interactive-overlap violation, got: ${JSON.stringify(res.violations)}`);
  assert.ok(hit.details.overlapW > 2 && hit.details.overlapH > 2);
});

test("detects nested-vertical-scroll on non-exempt ancestor-descendant scroll hosts", async () => {
  const body = `
    <div id="outer-scroll" style="height:200px;overflow-y:auto;border:1px solid #ccc;">
      <div id="inner-scroll" style="height:140px;overflow-y:auto;margin-bottom:140px;">
        <div style="height:280px;">Inner tall content</div>
      </div>
    </div>`;
  const res = await runOnHtml(renderPageHtml("", body));
  const hit = res.violations.find((v) => v.rule === "nested-vertical-scroll");
  assert.ok(hit, `Expected nested-vertical-scroll violation, got: ${JSON.stringify(res.violations)}`);
});

test("detects container-clip-overflow on local container and document overflow", async () => {
  const body = `
    <section data-slot="page-section" style="overflow:hidden;">
      <div id="wide-box" style="width:1280px;height:24px;background:#eee;">Too wide</div>
    </section>`;
  const res = await runOnHtml(renderPageHtml("", body));
  const hit = res.violations.find((v) => v.rule === "container-clip-overflow");
  assert.ok(hit, `Expected container-clip-overflow violation, got: ${JSON.stringify(res.violations)}`);
  const docOverflow = await runOnHtml(renderPageHtml("", `<div style="width:1600px;height:20px;">Page wider than viewport</div>`));
  assert.ok(docOverflow.violations.some((v) => v.rule === "container-clip-overflow" && v.selector === "html"));

  const reactFlowCanvas = await runOnHtml(
    renderPageHtml(
      ``,
      `<div data-slot="page-frame" style="width:692px;">
        <div class="react-flow" style="overflow:hidden;width:100%;height:240px;position:relative;">
          <div class="react-flow__viewport" style="width:100%;height:100%;transform:translate(120px,24px);">Nodes</div>
        </div>
      </div>`,
    ),
  );
  assert.equal(reactFlowCanvas.violationCount, 0);

  const overflowingReactFlowWrapper = await runOnHtml(
    renderPageHtml(
      ``,
      `<div data-slot="page-frame" style="width:692px;">
        <div style="width:820px;height:240px;">
          <div class="react-flow" style="overflow:hidden;width:100%;height:100%;">Nodes</div>
        </div>
      </div>`,
    ),
  );
  assert.ok(overflowingReactFlowWrapper.violations.some((v) => v.rule === "container-clip-overflow"));
});

test("detects control-text-truncation when narrow select trigger clips text, and allows data-allow-truncate or intrinsic width", async () => {
  const narrow = await runOnHtml(
    renderPageHtml(
      `#narrow-select { width: 112px; } #narrow-select > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }`,
      `<button type="button" id="narrow-select" data-slot="select-trigger"><span>10 条 / 页非常长的选项</span></button>`,
    ),
  );
  const hit = narrow.violations.find((v) => v.rule === "control-text-truncation");
  assert.ok(hit, `Expected control-text-truncation violation, got: ${JSON.stringify(narrow.violations)}`);
  assert.ok(hit.details.scrollWidth > hit.details.clientWidth + 2);

  const exempt = await runOnHtml(
    renderPageHtml(
      `#narrow-select { width: 112px; } #narrow-select > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }`,
      `<button type="button" id="narrow-select" data-slot="select-trigger" data-allow-truncate=""><span>Dynamic Long Name</span></button>`,
    ),
  );
  assert.equal(exempt.violations.filter((v) => v.rule === "control-text-truncation").length, 0);

  const autoSized = await runOnHtml(
    renderPageHtml(
      `#auto-select { width: auto; white-space: nowrap; } #auto-select > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }`,
      `<button type="button" id="auto-select" data-slot="select-trigger"><span>10 条 / 页</span></button>`,
    ),
  );
  assert.equal(autoSized.violations.filter((v) => v.rule === "control-text-truncation").length, 0);
});

test("detects section-adjacent-clearance when card grid touches pagination top border, and passes with 16px top margin", async () => {
  const touching = await runOnHtml(
    renderPageHtml(
      ``,
      `<div>
        <div data-slot="marketplace-catalog-grid" style="display:grid;gap:16px;"><article style="height:100px;border:1px solid #ddd;">Card</article></div>
        <nav data-slot="catalog-pagination" style="border-top:1px solid #ddd;padding:16px 0;">Pagination</nav>
      </div>`,
    ),
  );
  const hit = touching.violations.find((v) => v.rule === "section-adjacent-clearance");
  assert.ok(hit, `Expected section-adjacent-clearance violation, got: ${JSON.stringify(touching.violations)}`);
  assert.ok(hit.details.clearancePx < 12);

  const spaced = await runOnHtml(
    renderPageHtml(
      ``,
      `<div>
        <div data-slot="marketplace-catalog-grid" style="display:grid;gap:16px;"><article style="height:100px;border:1px solid #ddd;">Card</article></div>
        <nav data-slot="catalog-pagination" style="margin-top:16px;border-top:1px solid #ddd;padding:16px 0;">Pagination</nav>
      </div>`,
    ),
  );
  assert.equal(spaced.violations.filter((v) => v.rule === "section-adjacent-clearance").length, 0);
});

test("detects row-vertical-center when task-action-toolbar stretches a shorter text button to top", async () => {
  const misaligned = await runOnHtml(
    renderPageHtml(
      `[data-slot="task-action-toolbar"] { display: flex; align-items: stretch; gap: 6px; }
       .t-button.icon-btn { width: 36px; height: 36px; padding: 0; }
       .t-button.sm-btn { height: 24px; padding: 0 8px; }`,
      `<div data-slot="task-action-toolbar" role="toolbar" aria-label="Task actions">
         <button type="button" class="t-button t-size-m icon-btn">A</button>
         <button type="button" class="t-button sm-btn">Restore</button>
         <button type="button" class="t-button t-size-m icon-btn">B</button>
       </div>`,
    ),
  );
  const hit = misaligned.violations.find((v) => v.rule === "row-vertical-center");
  assert.ok(hit, `Expected row-vertical-center violation, got: ${JSON.stringify(misaligned.violations)}`);
  assert.ok(hit.details.span >= 5.5);

  const aligned = await runOnHtml(
    renderPageHtml(
      `[data-slot="task-action-toolbar"] { display: flex; align-items: center; gap: 6px; }
       .t-button.icon-btn { width: 36px; height: 36px; padding: 0; }
       .t-button.md-btn { height: 36px; padding: 0 10px; }`,
      `<div data-slot="task-action-toolbar" role="toolbar" aria-label="Task actions">
         <button type="button" class="t-button t-size-m icon-btn">A</button>
         <button type="button" class="t-button t-size-m md-btn">Restore</button>
         <button type="button" class="t-button t-size-m icon-btn">B</button>
       </div>`,
    ),
  );
  assert.equal(aligned.violations.filter((v) => v.rule === "row-vertical-center").length, 0);
});
