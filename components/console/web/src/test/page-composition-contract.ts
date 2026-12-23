import { expect } from "vitest";

export type PageCompositionIssueRule =
  | "multiple-h1"
  | "empty-heading"
  | "duplicate-h1-subheading"
  | "duplicate-single-field-section-title"
  | "multiple-primary-save-buttons"
  | "missing-control-accessible-name";

export interface PageCompositionIssue {
  rule: PageCompositionIssueRule;
  message: string;
  element?: Element;
}

export interface PageCompositionOptions {
  /** 同一 PageFrame 内允许的最大主配置保存按钮数量，默认为 1。 */
  maxPrimarySaveButtons?: number;
}

export interface PageCompositionReport {
  issues: PageCompositionIssue[];
  h1Count: number;
  primarySaveButtonCount: number;
  checkedControlCount: number;
}

const DIALOG_OR_POPOVER_SELECTOR =
  '[role="dialog"], [role="alertdialog"], [data-slot="dialog-content"], [data-slot="popover-content"]';

const COMBOBOX_SELECTOR = `[role=${JSON.stringify("combobox")}]`;

const FORM_CONTROL_SELECTOR = [
  'input:not([type="hidden"])',
  "textarea",
  "select",
  COMBOBOX_SELECTOR,
  '[role="switch"]',
].join(", ");

const SAVE_TEXT_PATTERN = /(?:保存|\bsave\b|\bsaving\b)/i;
const EXCLUDED_SAVE_TEXT_PATTERN = /^(?:不保存|放弃|取消|另存为|don't save|discard|cancel|save as\b)/i;

function normalizeText(value: string | null | undefined): string {
  return (value ?? "").replace(/\s+/g, " ").trim();
}

function isElementVisible(element: Element): boolean {
  if (element.closest('[hidden], [aria-hidden="true"], [inert]')) return false;
  const view = element.ownerDocument?.defaultView;
  for (let node: Element | null = element; node; node = node.parentElement) {
    if (node.hasAttribute("hidden") || node.getAttribute("aria-hidden") === "true") {
      return false;
    }
    if (node instanceof HTMLElement) {
      if (node.style.display === "none" || node.style.visibility === "hidden") return false;
      if (view) {
        const computed = view.getComputedStyle(node);
        if (computed.display === "none" || computed.visibility === "hidden" || computed.visibility === "collapse") {
          return false;
        }
      }
    }
  }
  return true;
}

function isControlDisabled(element: Element): boolean {
  if (element.hasAttribute("disabled") || element.getAttribute("aria-disabled") === "true") {
    return true;
  }
  const fieldset = element.closest("fieldset[disabled]");
  if (!fieldset) return false;
  const legend = fieldset.querySelector(":scope > legend");
  return !(legend && legend.contains(element));
}

function describeElement(element: Element): string {
  const tag = element.tagName.toLowerCase();
  const id = element.id ? `#${element.id}` : "";
  const slot = element.getAttribute("data-slot");
  const slotPart = slot ? `[data-slot="${slot}"]` : "";
  const role = element.getAttribute("role");
  const rolePart = role ? `[role="${role}"]` : "";
  return `${tag}${id}${slotPart}${rolePart}`;
}

function resolveLabelledByText(element: Element, container: ParentNode): string {
  const raw = element.getAttribute("aria-labelledby");
  if (!raw) return "";
  const ids = raw.split(/\s+/).filter(Boolean);
  if (ids.length === 0) return "";
  const doc = element.ownerDocument;
  const parts: string[] = [];
  for (const id of ids) {
    const target =
      doc?.getElementById(id)
      ?? (container instanceof Element && container.id === id ? container : null)
      ?? [...container.querySelectorAll("[id]")].find((node) => node.id === id)
      ?? null;
    if (target) {
      const text = normalizeText(target.textContent);
      if (text) parts.push(text);
    }
  }
  return normalizeText(parts.join(" "));
}

function readButtonAccessibleName(button: Element, container: ParentNode): string {
  const ariaLabel = normalizeText(button.getAttribute("aria-label"));
  if (ariaLabel) return ariaLabel;
  const labelledBy = resolveLabelledByText(button, container);
  if (labelledBy) return labelledBy;
  if (button instanceof HTMLInputElement) {
    return normalizeText(button.value);
  }
  return normalizeText(button.textContent);
}

function readControlAccessibleName(element: Element, container: ParentNode): string {
  const ariaLabel = normalizeText(element.getAttribute("aria-label"));
  if (ariaLabel) return ariaLabel;

  const labelledBy = resolveLabelledByText(element, container);
  if (labelledBy) return labelledBy;

  if (element.id) {
    const scope = element.ownerDocument?.body && element.ownerDocument.body.contains(element)
      ? element.ownerDocument.body
      : container;
    const labels = [...scope.querySelectorAll("label[for]")].filter(
      (label) => label.getAttribute("for") === element.id,
    );
    const labelText = normalizeText(labels.map((label) => normalizeText(label.textContent)).join(" "));
    if (labelText) return labelText;
  }

  const ancestorLabel = element.closest("label");
  if (ancestorLabel) {
    const text = normalizeText(ancestorLabel.textContent);
    if (text) return text;
  }

  if (
    element instanceof HTMLInputElement
    && (element.type === "button" || element.type === "submit" || element.type === "reset")
  ) {
    return normalizeText(element.value);
  }

  return "";
}

function inspectHeadings(container: ParentNode, issues: PageCompositionIssue[]): number {
  const headings = [...container.querySelectorAll("h1, h2, h3, h4, h5, h6")].filter(isElementVisible);
  const h1Elements: Element[] = [];
  const h1Texts = new Set<string>();

  for (const heading of headings) {
    const text = normalizeText(heading.textContent);
    if (!text) {
      issues.push({
        rule: "empty-heading",
        message: `Empty visible heading <${heading.tagName.toLowerCase()}> detected.`,
        element: heading,
      });
    }
    if (heading.tagName === "H1") {
      h1Elements.push(heading);
      if (text) h1Texts.add(text);
    }
  }

  if (h1Elements.length > 1) {
    issues.push({
      rule: "multiple-h1",
      message: `Expected at most 1 visible <h1>, found ${h1Elements.length}.`,
      element: h1Elements[1],
    });
  }

  for (const heading of headings) {
    if (heading.tagName !== "H2" && heading.tagName !== "H3") continue;
    const text = normalizeText(heading.textContent);
    if (text && h1Texts.has(text)) {
      issues.push({
        rule: "duplicate-h1-subheading",
        message: `<${heading.tagName.toLowerCase()}> "${text}" duplicates the page <h1> title.`,
        element: heading,
      });
    }
  }

  const sections = [...container.querySelectorAll('[data-slot="page-section"]')].filter(isElementVisible);
  for (const section of sections) {
    const ownedH2s = [...section.querySelectorAll("h2")].filter(
      (h2) => isElementVisible(h2) && h2.closest('[data-slot="page-section"]') === section,
    );
    const ownedLabels = [...section.querySelectorAll("label")].filter(
      (label) => isElementVisible(label) && label.closest('[data-slot="page-section"]') === section,
    );
    if (ownedH2s.length === 1 && ownedLabels.length === 1) {
      const h2Text = normalizeText(ownedH2s[0].textContent);
      const labelText = normalizeText(ownedLabels[0].textContent);
      if (h2Text && labelText && h2Text === labelText) {
        issues.push({
          rule: "duplicate-single-field-section-title",
          message: `Single-field PageSection <h2> "${h2Text}" duplicates its sole <label>.`,
          element: ownedH2s[0],
        });
      }
    }
  }

  return h1Elements.length;
}

function isPrimarySaveButton(button: Element, container: ParentNode): boolean {
  if (button.closest(DIALOG_OR_POPOVER_SELECTOR)) return false;
  if (!isElementVisible(button)) return false;
  if (button.getAttribute("type") === "submit") return true;
  const label = readButtonAccessibleName(button, container);
  if (!label || EXCLUDED_SAVE_TEXT_PATTERN.test(label)) return false;
  return SAVE_TEXT_PATTERN.test(label);
}

function inspectPrimarySaveButtons(
  container: ParentNode,
  maxPrimarySaveButtons: number,
  issues: PageCompositionIssue[],
): number {
  const frameMatches = [...container.querySelectorAll('[data-slot="page-frame"]')].filter(isElementVisible);
  const frames: ParentNode[] = [];
  if (container instanceof Element && container.matches('[data-slot="page-frame"]') && isElementVisible(container)) {
    frames.push(container);
  }
  for (const frame of frameMatches) {
    if (!frames.includes(frame)) frames.push(frame);
  }

  const scopes: ParentNode[] = frames.length > 0 ? frames : [container];
  let totalCount = 0;

  for (const scope of scopes) {
    const candidates = [...scope.querySelectorAll('button, input[type="submit"]')].filter((btn) => {
      if (frames.length > 0 && scope instanceof Element) {
        const nearestFrame = btn.closest('[data-slot="page-frame"]');
        if (nearestFrame && nearestFrame !== scope) return false;
      }
      return isPrimarySaveButton(btn, scope);
    });
    totalCount += candidates.length;
    if (candidates.length > maxPrimarySaveButtons) {
      issues.push({
        rule: "multiple-primary-save-buttons",
        message: `Expected at most ${maxPrimarySaveButtons} primary save button(s) inside PageFrame, found ${candidates.length}.`,
        element: candidates[maxPrimarySaveButtons],
      });
    }
  }

  return totalCount;
}

function inspectFormControls(container: ParentNode, issues: PageCompositionIssue[]): number {
  const controls = [...container.querySelectorAll(FORM_CONTROL_SELECTOR)].filter(
    (el) => isElementVisible(el) && !isControlDisabled(el),
  );

  for (const control of controls) {
    if (!readControlAccessibleName(control, container)) {
      issues.push({
        rule: "missing-control-accessible-name",
        message: `Visible enabled form control ${describeElement(control)} lacks an accessible name.`,
        element: control,
      });
    }
  }

  return controls.length;
}

/** 检查渲染容器内的页面组合语义：标题层级唯一性、主保存按钮归属、表单控件可访问名称。 */
export function inspectPageComposition(
  container: ParentNode,
  options: PageCompositionOptions = {},
): PageCompositionReport {
  const maxPrimarySaveButtons = options.maxPrimarySaveButtons ?? 1;
  const issues: PageCompositionIssue[] = [];
  const h1Count = inspectHeadings(container, issues);
  const primarySaveButtonCount = inspectPrimarySaveButtons(container, maxPrimarySaveButtons, issues);
  const checkedControlCount = inspectFormControls(container, issues);
  return { issues, h1Count, primarySaveButtonCount, checkedControlCount };
}

/** 断言页面组合语义无违例；失败时输出每条违例规则与定位信息。 */
export function expectValidPageComposition(
  container: ParentNode,
  options: PageCompositionOptions = {},
): PageCompositionReport {
  const report = inspectPageComposition(container, options);
  const summary = report.issues.map((issue) => `[${issue.rule}] ${issue.message}`).join("\n");
  expect(report.issues, summary || "Expected valid page composition").toEqual([]);
  return report;
}
