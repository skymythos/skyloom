import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import * as ts from "typescript/unstable/ast";
import { __unstable__loadDesignSystem } from "tailwindcss";

const require = createRequire(import.meta.url);

const RAW_INTERACTIVE_TAGS = new Set(["button", "input", "select", "textarea", "table"]);
const PAGE_FRAME_TAGS = new Set(["PageFrame", "MarketplacePageFrame", "MyAiPageFrame"]);
const MOBILE_BREAKPOINTS = new Set(["sm", "md", "max-sm", "max-md"]);
const ALLOWED_EXACT_TOKENS = new Set([
  "group", "peer", "@container", "dark", "contents", "nodrag", "nopan", "nowheel",
]);
const ALLOWED_NAMED_CONTAINER_RE = /^(?:group|peer|@container)\/[a-zA-Z0-9_-]+$/;
const ALLOWED_VENDOR_PREFIX_RE = /^(?:t-|react-flow__|xterm|monaco|aui-|lucide)/;
const LAYOUT_ARBITRARY_RE =
  /^(?:p|px|py|pt|pr|pb|pl|ps|pe|m|mx|my|mt|mr|mb|ml|ms|me|gap|gap-x|gap-y|space-x|space-y|w|min-w|max-w|h|min-h|max-h|size|top|right|bottom|left|inset|inset-x|inset-y|start|end|translate-x|translate-y)-\[(.+)\]$/;
const APPROVED_RUNTIME_VAR_RE =
  /^--(?:radix-|shell-sidebar-|assistant-panel-|split-left$|workspace-|td-|spacing$)/;
const BARE_LENGTH_RE = /^-?(?:\d+(?:\.\d+)?|\.\d+)(?:px|rem|em)$/;
const FONT_SIZE_ARBITRARY_RE = /^text-\[(?:length:)?([^\]]+)\]$/;
const BORDER_RADIUS_ARBITRARY_RE = /^rounded(?:-[a-z]{1,2})?-\[(.+)\]$/;
const COLOR_VAR_ARBITRARY_RE =
  /^(?:bg|text|border|ring|outline|fill|stroke|divide|from|via|to|accent|caret|decoration|shadow|placeholder)-\[var\((--[^)]+)\)\]$/;
const GENERATED_MODEL_DEEP_IMPORT_RE = /(?:^|\/)api\/generated\/models\/[^/"']+/;
const TS_SUPPRESSION_COMMENT_RE = /@ts-(?:ignore|expect-error|nocheck)\b/;
const FORBIDDEN_STATIC_INLINE_STYLE_PROPS = new Set([
  "zoom",
  "fontSize",
  "fontWeight",
  "fontFamily",
  "lineHeight",
  "color",
  "backgroundColor",
  "background",
  "padding",
  "paddingTop",
  "paddingRight",
  "paddingBottom",
  "paddingLeft",
  "margin",
  "marginTop",
  "marginRight",
  "marginBottom",
  "marginLeft",
  "borderRadius",
  "border",
  "gap",
  "rowGap",
  "columnGap",
]);
const TDESIGN_IMPORT_RE = /@import\s+["']tdesign-react\/[^"']+["'][^;]*;/g;
const NARROW_SELECT_WIDTH_RE = /^w-(\d+(?:\.\d+)?)$/;
const SELECT_WRAPPER_TAGS = new Set(["SelectControl", "Select"]);
const ENV_VAR_FILE_RE = /(?:env(?:ironment)?-?var|personal-environment|personal-variable|environment-sheet)/i;
const MEMORY_UI_FILE_RE = /(?:^|\/)[^/]*memory[^/]*\.tsx$/i;
const LEGACY_COWORK_ENV_ROUTE = "/cowork/environments";

/**
 * 加载 Tailwind v4 设计系统（基于 src/styles.css，剥离 tdesign-react CSS 导入）。
 */
export async function loadDesignSystem(webRoot) {
  const stylesPath = path.join(webRoot, "src/styles.css");
  const rawCss = fs.readFileSync(stylesPath, "utf8");
  const strippedCss = rawCss.replace(TDESIGN_IMPORT_RE, "");
  return __unstable__loadDesignSystem(strippedCss, {
    base: path.dirname(stylesPath),
    loadStylesheet: async (id, base) => {
      if (id === "tailwindcss" || id === "tailwindcss/index.css") {
        const twPath = require.resolve("tailwindcss/index.css");
        return { path: twPath, base: path.dirname(twPath), content: fs.readFileSync(twPath, "utf8") };
      }
      const resolved = path.resolve(base, id);
      return { path: resolved, base: path.dirname(resolved), content: fs.readFileSync(resolved, "utf8") };
    },
  });
}

function splitTokens(text) {
  return text.trim().split(/\s+/).filter(Boolean);
}

function stripImportant(utility) {
  let clean = utility;
  if (clean.startsWith("!")) clean = clean.slice(1);
  if (clean.endsWith("!")) clean = clean.slice(0, -1);
  return clean;
}

/**
 * 按顶层冒号拆分变体前缀与主体工具类（忽略方括号与圆括号内的冒号）。
 */
export function splitVariantsAndUtility(token) {
  const variants = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < token.length; i++) {
    const ch = token[i];
    if (ch === "[" || ch === "(") depth++;
    else if ((ch === "]" || ch === ")") && depth > 0) depth--;
    else if (ch === ":" && depth === 0) {
      variants.push(token.slice(start, i));
      start = i + 1;
    }
  }
  const utility = stripImportant(token.slice(start));
  return { variants, utility };
}

function bracketBalance(fragment) {
  let opens = 0;
  let closes = 0;
  for (const ch of fragment) {
    if (ch === "[") opens++;
    else if (ch === "]") closes++;
  }
  return { opens, closes };
}

function isIncompleteEnd(text) {
  const last = text.match(/\S+$/)?.[0] ?? "";
  if (!last) return false;
  if (/[-:/[]$/.test(last)) return true;
  const { opens, closes } = bracketBalance(last);
  return opens > closes;
}

function isIncompleteStart(text) {
  const first = text.match(/^\S+/)?.[0] ?? "";
  if (!first) return false;
  if (/^[-:/%\]]/.test(first)) return true;
  const { opens, closes } = bracketBalance(first);
  return closes > opens;
}

function trimTemplateTokens(text, trimLeading, trimTrailing) {
  let tokens = splitTokens(text);
  if (trimLeading && text && !/^\s/.test(text) && isIncompleteStart(text)) {
    tokens = tokens.slice(1);
  }
  if (trimTrailing && text && !/\s$/.test(text) && isIncompleteEnd(text)) {
    tokens = tokens.slice(0, -1);
  }
  return tokens;
}

function extractTemplateTokens(node, out, visitedCalls) {
  for (const token of trimTemplateTokens(node.head.text, false, true)) {
    out.push({ token, node: node.head });
  }
  for (const span of node.templateSpans) {
    extractExprTokens(span.expression, out, visitedCalls);
    const hasTrailing = ts.isTemplateMiddle(span.literal);
    for (const token of trimTemplateTokens(span.literal.text, true, hasTrailing)) {
      out.push({ token, node: span.literal });
    }
  }
}

function extractObjectKeyTokens(obj, out) {
  for (const prop of obj.properties) {
    if (ts.isPropertyAssignment(prop) && ts.isStringLiteralLikeNode(prop.name)) {
      for (const token of splitTokens(prop.name.text)) out.push({ token, node: prop.name });
    }
  }
}

function extractCvaConfigTokens(config, out, visitedCalls) {
  if (!config || !ts.isObjectLiteralExpression(config)) return;
  for (const prop of config.properties) {
    if (!ts.isPropertyAssignment(prop)) continue;
    const key = prop.name.text;
    if (key === "variants" && ts.isObjectLiteralExpression(prop.initializer)) {
      extractCvaVariants(prop.initializer, out, visitedCalls);
    } else if (key === "compoundVariants" && ts.isArrayLiteralExpression(prop.initializer)) {
      extractCvaCompoundVariants(prop.initializer, out, visitedCalls);
    }
  }
}

function extractCvaVariants(variantsObj, out, visitedCalls) {
  for (const group of variantsObj.properties) {
    if (!ts.isPropertyAssignment(group) || !ts.isObjectLiteralExpression(group.initializer)) continue;
    for (const entry of group.initializer.properties) {
      if (ts.isPropertyAssignment(entry)) extractExprTokens(entry.initializer, out, visitedCalls);
    }
  }
}

function extractCvaCompoundVariants(list, out, visitedCalls) {
  for (const item of list.elements) {
    if (!ts.isObjectLiteralExpression(item)) continue;
    for (const prop of item.properties) {
      if (!ts.isPropertyAssignment(prop)) continue;
      if (prop.name.text === "class" || prop.name.text === "className") {
        extractExprTokens(prop.initializer, out, visitedCalls);
      }
    }
  }
}

function getCalleeName(callNode) {
  const expr = callNode.expression;
  if (ts.isIdentifier(expr)) return expr.text;
  if (ts.isPropertyAccessExpression(expr)) return expr.name.text;
  return "";
}

function extractCallTokens(callNode, out, visitedCalls) {
  const name = getCalleeName(callNode);
  if (name !== "cn" && name !== "clsx" && name !== "cva") return false;
  visitedCalls.add(callNode);
  if (name === "cva") {
    extractExprTokens(callNode.arguments[0], out, visitedCalls);
    extractCvaConfigTokens(callNode.arguments[1], out, visitedCalls);
    return true;
  }
  for (const arg of callNode.arguments) extractExprTokens(arg, out, visitedCalls);
  return true;
}

function isWrappedExpr(expr) {
  return ts.isParenthesizedExpression(expr) || ts.isAsExpression(expr) || ts.isSatisfiesExpression(expr);
}

const EXPR_HANDLERS = [
  [(e) => ts.isStringLiteralLikeNode(e) || ts.isNoSubstitutionTemplateLiteral(e), (e, out) => {
    for (const token of splitTokens(e.text)) out.push({ token, node: e });
  }],
  [ts.isTemplateExpression, extractTemplateTokens],
  [isWrappedExpr, (e, out, visited) => extractExprTokens(e.expression, out, visited)],
  [ts.isConditionalExpression, (e, out, visited) => {
    extractExprTokens(e.whenTrue, out, visited);
    extractExprTokens(e.whenFalse, out, visited);
  }],
  [ts.isBinaryExpression, (e, out, visited) => extractExprTokens(e.right, out, visited)],
  [ts.isArrayLiteralExpression, (e, out, visited) => {
    for (const el of e.elements) extractExprTokens(el, out, visited);
  }],
  [ts.isObjectLiteralExpression, (e, out) => extractObjectKeyTokens(e, out)],
  [ts.isCallExpression, extractCallTokens],
];

function extractExprTokens(expr, out, visitedCalls) {
  if (!expr) return;
  for (const [matches, handle] of EXPR_HANDLERS) {
    if (matches(expr)) {
      handle(expr, out, visitedCalls);
      return;
    }
  }
}

function extractClassNameAttrTokens(attr, visitedCalls) {
  const out = [];
  if (!attr.initializer) return out;
  if (ts.isStringLiteral(attr.initializer)) {
    for (const token of splitTokens(attr.initializer.text)) out.push({ token, node: attr.initializer });
  } else if (ts.isJsxExpression(attr.initializer) && attr.initializer.expression) {
    extractExprTokens(attr.initializer.expression, out, visitedCalls);
  }
  return out;
}

function pushIssue(ctx, node, rule, detail, message) {
  const { line } = ctx.source.getLineAndCharacterOfPosition(node.getStart(ctx.source));
  ctx.issues.push({ file: ctx.file, line: line + 1, rule, detail, message });
}

function checkRawInteractiveElement(node, tagName, ctx) {
  if (ctx.file.startsWith("components/ui/")) return;
  if (!RAW_INTERACTIVE_TAGS.has(tagName)) return;
  pushIssue(
    ctx,
    node,
    "no-raw-interactive-elements",
    `<${tagName}>`,
    `禁止在业务代码中直接渲染原生 <${tagName}>，请改用 components/ui/* 共享原语`,
  );
}

function checkPageTrackOverride(tagName, tokens, ctx) {
  if (!PAGE_FRAME_TAGS.has(tagName) || ctx.file === "components/product/page.tsx") return;
  for (const { token, node } of tokens) {
    const { utility } = splitVariantsAndUtility(token);
    if (utility === "mx-auto" || utility.startsWith("px-") || utility.startsWith("max-w-")) {
      pushIssue(
        ctx,
        node,
        "no-page-track-override",
        token,
        `<${tagName}> 的 className 禁止使用 ${token} 覆盖标准页面轨道`,
      );
    }
  }
}

function checkFlexScrollChain(attr, tokens, ctx) {
  const utilities = new Set(tokens.map(({ token }) => stripImportant(token)));
  if (!utilities.has("flex-1")) return;
  const hasVertical = utilities.has("overflow-auto") || utilities.has("overflow-y-auto");
  if (hasVertical && !utilities.has("min-h-0")) {
    pushIssue(
      ctx,
      attr,
      "flex-scroll-shrink-chain",
      "missing min-h-0",
      "同一元素同时使用 flex-1 与纵向 overflow-auto/overflow-y-auto 时必须显式声明 min-h-0",
    );
  }
  if (utilities.has("overflow-x-auto") && !utilities.has("min-w-0")) {
    pushIssue(
      ctx,
      attr,
      "flex-scroll-shrink-chain",
      "missing min-w-0",
      "同一元素同时使用 flex-1 与横向 overflow-x-auto 时必须显式声明 min-w-0",
    );
  }
}

function checkArbitraryLayoutToken(token, node, ctx) {
  const { utility } = splitVariantsAndUtility(token);
  const normalized = utility.startsWith("-") ? utility.slice(1) : utility;
  const match = LAYOUT_ARBITRARY_RE.exec(normalized);
  if (!match) return;
  const value = match[1];
  const vars = [...value.matchAll(/var\((--[a-zA-Z0-9-]+)/g)].map((m) => m[1]);
  if (vars.length > 0) {
    if (vars.some((v) => !APPROVED_RUNTIME_VAR_RE.test(v))) {
      pushIssue(ctx, node, "no-arbitrary-layout-values", token, `禁止在布局类 ${token} 中使用未批准的 CSS 变量`);
    }
    return;
  }
  if (BARE_LENGTH_RE.test(value)) {
    pushIssue(
      ctx,
      node,
      "no-arbitrary-layout-values",
      token,
      `禁止在布局类中使用任意像素/rem 值 ${token}，请改用 Tailwind 主题刻度`,
    );
  }
}

function checkMobileBreakpointToken(token, node, ctx) {
  const { variants } = splitVariantsAndUtility(token);
  if (variants.some((v) => MOBILE_BREAKPOINTS.has(v))) {
    pushIssue(
      ctx,
      node,
      "no-mobile-viewport-breakpoints",
      token,
      `禁止使用手机/平板视口断点 ${token}，请使用桌面断点（lg/xl/2xl）或容器查询（@sm/@md/@lg/@xl）`,
    );
  }
}

function isAllowedNonTailwind(token) {
  if (ALLOWED_EXACT_TOKENS.has(token)) return true;
  if (ALLOWED_NAMED_CONTAINER_RE.test(token)) return true;
  return ALLOWED_VENDOR_PREFIX_RE.test(token);
}

function isValidTailwindClass(token, ctx) {
  if (isAllowedNonTailwind(token)) return true;
  const cached = ctx.tokenCache.get(token);
  if (cached !== undefined) return cached;
  const valid = ctx.designSystem.candidatesToCss([token])[0] !== null;
  ctx.tokenCache.set(token, valid);
  return valid;
}

function checkTailwindValidToken(token, node, ctx) {
  if (!isValidTailwindClass(token, ctx)) {
    pushIssue(
      ctx,
      node,
      "tailwind-v4-valid-class",
      token,
      `类名 "${token}" 在当前 Tailwind v4 设计系统（styles.css）中无效或未映射`,
    );
  }
}

function getJsxAttribute(openingNode, name) {
  return openingNode.attributes.properties.find(
    (prop) => ts.isJsxAttribute(prop) && prop.name.text === name,
  );
}

function isNarrowFixedWidthToken(token) {
  const { utility } = splitVariantsAndUtility(token);
  const match = NARROW_SELECT_WIDTH_RE.exec(utility);
  if (!match) return false;
  const scale = Number(match[1]);
  return scale > 0 && scale <= 36;
}

function checkNarrowSelectTokens(tokens, ctx) {
  for (const { token, node } of tokens) {
    if (isNarrowFixedWidthToken(token)) {
      pushIssue(
        ctx,
        node,
        "no-narrow-select-width",
        token,
        `禁止对 SelectControl/SelectTrigger 使用窄固定宽度 ${token}，请改用 <SelectControl width="auto"> 或 min-w-*/max-w-* 弹性上下限`,
      );
    }
  }
}

function containsSelectPrimitive(node, source) {
  let found = false;
  function scan(child) {
    if (found) return;
    if (ts.isJsxOpeningLikeElement(child)) {
      const tag = child.tagName.getText(source);
      if (SELECT_WRAPPER_TAGS.has(tag)) {
        found = true;
        return;
      }
    }
    child.forEachChild(scan);
  }
  for (const child of node.children) {
    if (!ts.isJsxText(child) || child.getText(source).trim() !== "") {
      scan(child);
    }
  }
  return found;
}

function checkNarrowSelectWidth(node, tagName, ctx, visitedCalls) {
  if (ctx.file.startsWith("components/ui/")) return;
  const opening = ts.isJsxElement(node) ? node.openingElement : node;
  if (tagName === "SelectControl") {
    const triggerAttr = getJsxAttribute(opening, "triggerClassName");
    if (triggerAttr) checkNarrowSelectTokens(extractClassNameAttrTokens(triggerAttr, visitedCalls), ctx);
    return;
  }
  if (tagName === "SelectTrigger") {
    const classAttr = getJsxAttribute(opening, "className");
    if (classAttr) checkNarrowSelectTokens(extractClassNameAttrTokens(classAttr, visitedCalls), ctx);
    return;
  }
  if (ts.isJsxElement(node) && !SELECT_WRAPPER_TAGS.has(tagName)) {
    const classAttr = getJsxAttribute(opening, "className");
    if (!classAttr) return;
    const tokens = extractClassNameAttrTokens(classAttr, visitedCalls);
    if (!tokens.some(({ token }) => isNarrowFixedWidthToken(token))) return;
    if (containsSelectPrimitive(node, ctx.source)) {
      checkNarrowSelectTokens(tokens, ctx);
    }
  }
}

function exprContainsStringValue(expr, target) {
  if (!expr) return false;
  if (ts.isStringLiteralLikeNode(expr) || ts.isNoSubstitutionTemplateLiteral(expr)) {
    return expr.text === target;
  }
  if (isWrappedExpr(expr)) return exprContainsStringValue(expr.expression, target);
  if (ts.isConditionalExpression(expr)) {
    return exprContainsStringValue(expr.whenTrue, target) || exprContainsStringValue(expr.whenFalse, target);
  }
  return false;
}

function checkEnvVarPasswordInput(node, tagName, ctx) {
  if (!ENV_VAR_FILE_RE.test(ctx.file)) return;
  if (tagName !== "input" && tagName !== "Input") return;
  const typeAttr = getJsxAttribute(node, "type");
  if (!typeAttr?.initializer) return;
  const isPassword = ts.isStringLiteral(typeAttr.initializer)
    ? typeAttr.initializer.text === "password"
    : ts.isJsxExpression(typeAttr.initializer) && exprContainsStringValue(typeAttr.initializer.expression, "password");
  if (isPassword) {
    pushIssue(
      ctx,
      typeAttr,
      "no-envvar-password-input",
      `<${tagName} type="password">`,
      "环境变量输入禁止使用原生 type=\"password\"，避免触发浏览器登录凭据自动填充；请改用遮蔽样式控件",
    );
  }
}

function checkLegacyCoworkEnvironmentsRoute(node, ctx) {
  if (ctx.file === "app.tsx") return;
  const text = ts.isStringLiteralLikeNode(node) || ts.isNoSubstitutionTemplateLiteral(node)
    ? node.text
    : ts.isTemplateHead(node) || ts.isTemplateMiddle(node) || ts.isTemplateTail(node)
      ? node.text
      : "";
  if (!text.includes(LEGACY_COWORK_ENV_ROUTE)) return;
  pushIssue(
    ctx,
    node,
    "no-legacy-cowork-environments-route",
    LEGACY_COWORK_ENV_ROUTE,
    "禁止在 app.tsx 兼容重定向之外引用旧 /cowork/environments 路由，请使用正式 /agents/environments 入口",
  );
}

function checkMemoryUseState(callNode, ctx) {
  if (!MEMORY_UI_FILE_RE.test(ctx.file)) return;
  const name = getCalleeName(callNode);
  if (name !== "useState") return;
  pushIssue(
    ctx,
    callNode,
    "no-memory-usestate",
    "useState",
    "记忆管理界面新增状态禁止使用 useState，请改用 URL 参数或 useReducer",
  );
}

function checkArbitraryFontSizeToken(token, node, ctx) {
  const { utility } = splitVariantsAndUtility(token);
  const match = FONT_SIZE_ARBITRARY_RE.exec(utility);
  if (!match) return;
  if (BARE_LENGTH_RE.test(match[1].trim())) {
    pushIssue(
      ctx,
      node,
      "no-arbitrary-font-size",
      token,
      `禁止使用任意像素/rem 字号 ${token}，请改用 Tailwind 主题字号刻度（text-3xs..text-4xl）`,
    );
  }
}

function checkArbitraryBorderRadiusToken(token, node, ctx) {
  const { utility } = splitVariantsAndUtility(token);
  if (!BORDER_RADIUS_ARBITRARY_RE.test(utility)) return;
  pushIssue(
    ctx,
    node,
    "no-arbitrary-border-radius",
    token,
    `禁止使用任意圆角 ${token}，请改用 Tailwind 五档语义圆角刻度（rounded-sm/md/lg/xl/2xl/full）`,
  );
}

function checkArbitraryCssVarColorToken(token, node, ctx) {
  const { utility } = splitVariantsAndUtility(token);
  if (!COLOR_VAR_ARBITRARY_RE.test(utility)) return;
  pushIssue(
    ctx,
    node,
    "no-arbitrary-css-var-color",
    token,
    `禁止通过 ${token} 直接取 CSS 变量颜色，请先映射为 Tailwind @theme 语义色`,
  );
}

function checkImportSpecifier(specifier, node, ctx) {
  if (!specifier) return;
  if (specifier.startsWith("@radix-ui/") && !ctx.file.startsWith("components/ui/")) {
    pushIssue(
      ctx,
      node,
      "no-direct-ui-library-import",
      specifier,
      `业务代码禁止直接导入 ${specifier}，请通过 components/ui/* 共享原语复用`,
    );
  }
  if (
    (specifier === "tdesign-react" || specifier.startsWith("tdesign-react/"))
    && !ctx.file.startsWith("components/ui/")
    && !ctx.file.startsWith("components/assistant-ui/")
  ) {
    pushIssue(
      ctx,
      node,
      "no-direct-ui-library-import",
      specifier,
      `业务代码禁止直接导入 ${specifier}，请通过 components/ui/* 或 components/assistant-ui/* 共享层复用`,
    );
  }
  if (GENERATED_MODEL_DEEP_IMPORT_RE.test(specifier)) {
    pushIssue(
      ctx,
      node,
      "no-generated-model-deep-import",
      specifier,
      `禁止按单文件深路径导入生成模型 (${specifier})，请统一从 api/generated/models 或 client.schemas 导入`,
    );
  }
}

function getPropertyKeyName(prop, source) {
  if (!prop.name) return "";
  if (ts.isIdentifier(prop.name) || ts.isStringLiteralLikeNode(prop.name)) {
    return prop.name.text;
  }
  return prop.name.getText(source);
}

function isStaticStyleValue(expr) {
  if (!expr) return false;
  if (isWrappedExpr(expr)) return isStaticStyleValue(expr.expression);
  if (
    ts.isStringLiteralLikeNode(expr)
    || ts.isNoSubstitutionTemplateLiteral(expr)
    || ts.isNumericLiteral(expr)
  ) {
    return true;
  }
  if (ts.isPrefixUnaryExpression(expr) && ts.isNumericLiteral(expr.operand)) {
    return true;
  }
  return false;
}

function checkStaticInlineStyle(node, ctx) {
  const styleAttr = getJsxAttribute(node, "style");
  if (!styleAttr?.initializer || !ts.isJsxExpression(styleAttr.initializer) || !styleAttr.initializer.expression) {
    return;
  }
  let expr = styleAttr.initializer.expression;
  while (isWrappedExpr(expr)) expr = expr.expression;
  if (!ts.isObjectLiteralExpression(expr)) return;

  let allStaticNonVar = expr.properties.length > 0;
  for (const prop of expr.properties) {
    if (!ts.isPropertyAssignment(prop)) {
      allStaticNonVar = false;
      continue;
    }
    const key = getPropertyKeyName(prop, ctx.source);
    if (key === "zoom") {
      pushIssue(
        ctx,
        prop,
        "no-static-inline-style",
        "style.zoom",
        "禁止通过内联 style 使用 CSS zoom，请使用 Tailwind 主题刻度",
      );
      return;
    }
    if (FORBIDDEN_STATIC_INLINE_STYLE_PROPS.has(key)) {
      pushIssue(
        ctx,
        prop,
        "no-static-inline-style",
        `style.${key}`,
        `禁止通过内联 style 设置视觉样式 ${key}，请改用 Tailwind 主题 utility`,
      );
      return;
    }
    if (key.startsWith("--") || !isStaticStyleValue(prop.initializer)) {
      allStaticNonVar = false;
    }
  }
  if (allStaticNonVar) {
    pushIssue(
      ctx,
      styleAttr,
      "no-static-inline-style",
      "style={{...}}",
      "禁止使用纯静态内联 style 对象，请改用 Tailwind utility 或 CVA variant",
    );
  }
}

function checkTsSuppressionComments(source, ctx) {
  const text = source.text;
  const lineStarts = [];
  let pos = 0;
  for (const line of text.split("\n")) {
    lineStarts.push(pos);
    pos += line.length + 1;
  }
  // 扫描单行/块注释中的 @ts-ignore / @ts-expect-error / @ts-nocheck（跳过字符串字面量内部）。
  const commentRe = /\/\/[^\n]*|\/\*[\s\S]*?\*\//g;
  const stringRanges = [];
  function collectStrings(node) {
    if (
      ts.isStringLiteralLikeNode(node)
      || ts.isNoSubstitutionTemplateLiteral(node)
      || ts.isTemplateHead(node)
      || ts.isTemplateMiddle(node)
      || ts.isTemplateTail(node)
    ) {
      stringRanges.push([node.getStart(source), node.getEnd()]);
    }
    node.forEachChild(collectStrings);
  }
  collectStrings(source);

  let match;
  while ((match = commentRe.exec(text)) !== null) {
    const start = match.index;
    if (stringRanges.some(([s, e]) => start >= s && start < e)) continue;
    const hit = TS_SUPPRESSION_COMMENT_RE.exec(match[0]);
    if (!hit) continue;
    const { line } = source.getLineAndCharacterOfPosition(start);
    ctx.issues.push({
      file: ctx.file,
      line: line + 1,
      rule: "no-ts-suppression",
      detail: hit[0],
      message: `禁止使用 ${hit[0]} 绕过 TypeScript 类型检查，请修复真实类型问题`,
    });
  }
}

function isSearchParamsValue(expr, source) {
  if (ts.isIdentifier(expr)) return expr.text === "searchParams";
  if (ts.isNewExpression(expr) && expr.expression.getText(source) === "URLSearchParams" && expr.arguments?.length === 1) {
    return ts.isIdentifier(expr.arguments[0]) && expr.arguments[0].text === "searchParams";
  }
  return false;
}

function enclosingFunctionName(fn, source) {
  if ((ts.isFunctionDeclaration(fn) || ts.isFunctionExpression(fn)) && fn.name) {
    return fn.name.text;
  }
  if ((ts.isArrowFunction(fn) || ts.isFunctionExpression(fn)) && fn.parent && ts.isVariableDeclaration(fn.parent) && ts.isIdentifier(fn.parent.name)) {
    return fn.parent.name.text;
  }
  return "";
}

function checkUnconditionalSearchParamsRefWrite(node, ctx) {
  if (node.operatorToken.kind !== ts.SyntaxKind.EqualsToken) return;
  if (!ts.isPropertyAccessExpression(node.left) || node.left.name.text !== "current") return;
  if (!isSearchParamsValue(node.right, ctx.source)) return;

  let cur = node.parent;
  let guarded = false;
  let fn = null;
  while (cur && !ts.isSourceFile(cur)) {
    if (ts.isIfStatement(cur) || ts.isConditionalExpression(cur) || ts.isSwitchStatement(cur)) {
      guarded = true;
    }
    if (ts.isFunctionDeclaration(cur) || ts.isArrowFunction(cur) || ts.isFunctionExpression(cur)) {
      fn = cur;
      break;
    }
    cur = cur.parent;
  }
  if (!fn || guarded) return;
  // 位于回调参数中（例如 useEffect(() => { ref.current = searchParams; })）属于副作用同步，放行。
  if (fn.parent && ts.isCallExpression(fn.parent)) return;
  const name = enclosingFunctionName(fn, ctx.source);
  if (name && !/^(?:[A-Z]|use[A-Z])/.test(name)) return;

  pushIssue(
    ctx,
    node,
    "no-unconditional-searchparams-ref-write",
    node.getText(ctx.source),
    "禁止在组件渲染体中无条件执行 *.current = searchParams，请按渲染变化条件保护或移入副作用/回调，避免中间重渲染覆盖排队中的路由更新",
  );
}

function inspectTokens(tokens, ctx) {
  for (const { token, node } of tokens) {
    checkArbitraryLayoutToken(token, node, ctx);
    checkArbitraryFontSizeToken(token, node, ctx);
    checkArbitraryBorderRadiusToken(token, node, ctx);
    checkArbitraryCssVarColorToken(token, node, ctx);
    checkMobileBreakpointToken(token, node, ctx);
    checkTailwindValidToken(token, node, ctx);
  }
}

/**
 * 对单个 TypeScript AST SourceFile 执行 UI 静态门禁检查。
 */
export function inspectSource(source, file, designSystem, tokenCache = new Map()) {
  const normalizedFile = file.split(path.sep).join("/");
  const ctx = { source, file: normalizedFile, designSystem, tokenCache, issues: [] };
  const visitedCalls = new Set();

  function visit(node) {
    if (ts.isImportDeclaration(node) && node.moduleSpecifier && ts.isStringLiteral(node.moduleSpecifier)) {
      checkImportSpecifier(node.moduleSpecifier.text, node.moduleSpecifier, ctx);
    } else if (ts.isExportDeclaration(node) && node.moduleSpecifier && ts.isStringLiteral(node.moduleSpecifier)) {
      checkImportSpecifier(node.moduleSpecifier.text, node.moduleSpecifier, ctx);
    } else if (ts.isJsxElement(node)) {
      const tagName = node.openingElement.tagName.getText(source);
      checkNarrowSelectWidth(node, tagName, ctx, visitedCalls);
    } else if (ts.isJsxOpeningLikeElement(node)) {
      const tagName = node.tagName.getText(source);
      checkRawInteractiveElement(node, tagName, ctx);
      checkEnvVarPasswordInput(node, tagName, ctx);
      checkStaticInlineStyle(node, ctx);
      if (ts.isJsxSelfClosingElement(node)) {
        checkNarrowSelectWidth(node, tagName, ctx, visitedCalls);
      }
      const classAttr = getJsxAttribute(node, "className");
      if (classAttr) {
        const tokens = extractClassNameAttrTokens(classAttr, visitedCalls);
        checkPageTrackOverride(tagName, tokens, ctx);
        checkFlexScrollChain(classAttr, tokens, ctx);
        inspectTokens(tokens, ctx);
      }
    } else if (ts.isBinaryExpression(node)) {
      checkUnconditionalSearchParamsRefWrite(node, ctx);
    } else if (ts.isCallExpression(node)) {
      if (node.expression.kind === ts.SyntaxKind.ImportKeyword && node.arguments.length === 1 && ts.isStringLiteral(node.arguments[0])) {
        checkImportSpecifier(node.arguments[0].text, node.arguments[0], ctx);
      }
      checkMemoryUseState(node, ctx);
      if (!visitedCalls.has(node)) {
        const tokens = [];
        if (extractCallTokens(node, tokens, visitedCalls)) {
          inspectTokens(tokens, ctx);
        }
      }
    } else if (
      ts.isStringLiteralLikeNode(node)
      || ts.isNoSubstitutionTemplateLiteral(node)
      || ts.isTemplateHead(node)
      || ts.isTemplateMiddle(node)
      || ts.isTemplateTail(node)
    ) {
      checkLegacyCoworkEnvironmentsRoute(node, ctx);
    }
    node.forEachChild(visit);
  }

  visit(source);
  checkTsSuppressionComments(source, ctx);
  return ctx.issues;
}
