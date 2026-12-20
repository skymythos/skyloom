import { parseChatFileTarget, type ChatFileTarget } from "./chat-file-target";
import { isPreviewableImagePath } from "./session-image-preview";

type Node = { type: string; value?: string; url?: string; children?: Node[] };
const fileLinkPrefix = "/__fusion_file_reference__?path=";
const fileHref = (value: string) => `${fileLinkPrefix}${encodeURIComponent(value)}`;

export function parseChatFileHref(href: string) {
  if (!href.startsWith(fileLinkPrefix)) return;
  try { return parseChatFileTarget(decodeURIComponent(href.slice(fileLinkPrefix.length)), { quoted: true }); } catch { return; }
}

// 在 Streamdown 原有 URL 校验完成后，仅替换本地文件与工作区图片节点；外链继续用原有确认交互。
export function rehypeChatFiles() {
  type Element = { tagName?: string; properties?: { href?: string; src?: string }; children?: Element[] };
  const visit = (node: Element) => {
    if (node.tagName === "a" && parseChatFileHref(node.properties?.href ?? "")) node.tagName = "chat-file-link";
    if (node.tagName === "img") {
      const target = parseChatFileHref(String(node.properties?.src ?? ""));
      if (target && isPreviewableImagePath(target.path)) node.tagName = "chat-file-image";
    }
    node.children?.forEach(visit);
  };
  return visit;
}

// 只转换正文文本节点，代码块、行内代码与已有链接由各自的渲染器处理。
export function remarkChatFiles() {
  return (tree: Node) => visit(tree);
}

function visit(node: Node) {
  if (node.type === "image" && node.url) {
    const target = parseChatFileTarget(node.url, { quoted: true });
    if (target && isPreviewableImagePath(target.path)) node.url = fileHref(node.url);
    return;
  }
  if ((node.type === "link" || node.type === "definition") && node.url && parseChatFileTarget(node.url, { quoted: true })) node.url = fileHref(node.url);
  if (["link", "linkReference", "code", "inlineCode", "html"].includes(node.type) || !node.children) return;
  node.children = node.children.flatMap(child => {
    if (child.type === "text") return linkText(child);
    if (child.type === "inlineCode" && child.value && parseChatFileTarget(child.value, { quoted: true })) return [{ type: "link", url: fileHref(child.value), children: [child] }];
    visit(child);
    return [child];
  });
}

function trimUnbalancedParens(raw: string): { leading: string; value: string } {
  let start = 0;
  let end = raw.length;
  while (start < end && (raw[start] === "(" || raw[start] === "（")) {
    const close = raw[start] === "(" ? ")" : "）";
    if (raw[end - 1] === close) {
      start += 1;
      end -= 1;
      continue;
    }
    let depth = 0;
    let balanced = true;
    for (let i = start; i < end; i++) {
      if (raw[i] === "(" || raw[i] === "（") depth += 1;
      else if (raw[i] === ")" || raw[i] === "）") depth -= 1;
      if (depth < 0) { balanced = false; break; }
    }
    if (depth > 0 || !balanced) start += 1;
    else break;
  }
  while (end > start && (raw[end - 1] === ")" || raw[end - 1] === "）")) {
    let depth = 0;
    for (let i = start; i < end; i++) {
      if (raw[i] === "(" || raw[i] === "（") depth += 1;
      else if (raw[i] === ")" || raw[i] === "）") depth -= 1;
    }
    if (depth < 0) end -= 1;
    else break;
  }
  return { leading: raw.slice(0, start), value: raw.slice(start, end) };
}

function splitBareFileToken(raw: string): { leading: string; value: string } {
  const cjkBeforeParen = raw.match(/^([\p{Script=Han}]+)([（(].*)$/u);
  const preLeading = cjkBeforeParen ? cjkBeforeParen[1] : "";
  const afterPre = cjkBeforeParen ? cjkBeforeParen[2] : raw;
  const { leading: parenLeading, value: unwrapped } = trimUnbalancedParens(afterPre);
  const trimmedEnd = unwrapped.replace(/(\.[A-Za-z][A-Za-z0-9]*)[\p{Script=Han}]+$/u, "$1");
  const cjkPrefix = trimmedEnd.match(/^([\p{Script=Han}]+)((?:artifacts|inputs|repositories|project|src|docs|components)\/.+|\.\/.+)/u);
  if (cjkPrefix) return { leading: preLeading + parenLeading + cjkPrefix[1], value: cjkPrefix[2] };
  return { leading: preLeading + parenLeading, value: trimmedEnd };
}

function linkText(node: Node): Node[] {
  const text = node.value ?? "";
  const result: Node[] = [];
  const pattern = /[\p{L}\p{N}_./@~()（）-]+(?:[:#][\p{L}\p{N}:-]+)?/gu;
  let offset = 0;
  for (const match of text.matchAll(pattern)) {
    const cleaned = match[0].replace(/[.,;]+$/, "");
    const { leading, value } = splitBareFileToken(cleaned);
    const start = match.index! + leading.length;
    // URL、命令参数与不完整路径不能通过匹配内部子串变成文件。
    if (start && /[\w/:\\@.-]/.test(text[start - 1]) || !parseChatFileTarget(value)) continue;
    if (start > offset) result.push({ type: "text", value: text.slice(offset, start) });
    result.push({ type: "link", url: fileHref(value), children: [{ type: "text", value }] });
    offset = start + value.length;
  }
  if (offset < text.length) result.push({ type: "text", value: text.slice(offset) });
  return result.length ? result : [node];
}

function stripFencedCodeBlocks(markdown: string): string {
  const lines = markdown.split("\n");
  const kept: string[] = [];
  let fenceChar: "`" | "~" | null = null;
  let fenceLength = 0;
  for (const line of lines) {
    const trimmed = line.trimStart();
    if (!fenceChar) {
      const open = trimmed.match(/^(`{3,}|~{3,})/);
      if (open) {
        fenceChar = open[1][0] as "`" | "~";
        fenceLength = open[1].length;
        continue;
      }
      kept.push(line);
    } else {
      const close = trimmed.match(new RegExp(`^${fenceChar}{${fenceLength},}\\s*$`));
      if (close) {
        fenceChar = null;
        fenceLength = 0;
      }
    }
  }
  return kept.join("\n");
}

function stripMarkdownUrlTitle(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  const unwrapped = trimmed.startsWith("<") && trimmed.endsWith(">") ? trimmed.slice(1, -1) : trimmed;
  return unwrapped.replace(/\s+(?:"[^"]*"|'[^']*')\s*$/, "").trim();
}

const MAX_MARKDOWN_IMAGE_PREVIEWS = 8;

/** 提取助手机构化正文中的工作区图片引用，排除围栏代码块及已在 `![alt](path)` 中内联呈现的图片。 */
export function extractChatImageTargets(markdown: string): ChatFileTarget[] {
  if (!markdown || !/\.(?:png|jpe?g|webp|gif|bmp|avif)\b/i.test(markdown)) return [];
  const stripped = stripFencedCodeBlocks(markdown);
  const inlineImages = new Set<string>();
  const withoutInlineImages = stripped.replace(/!\[[^\]]*\]\(([^)\n]+)\)/g, (_full, rawUrl: string) => {
    const target = parseChatFileTarget(stripMarkdownUrlTitle(rawUrl), { quoted: true });
    if (target && isPreviewableImagePath(target.path)) {
      inlineImages.add(target.path);
    }
    return " ";
  });

  const found = new Map<string, ChatFileTarget>();
  const addTarget = (target: ChatFileTarget | undefined) => {
    if (!target || !isPreviewableImagePath(target.path)) return;
    if (inlineImages.has(target.path) || found.has(target.path)) return;
    found.set(target.path, { path: target.path });
  };

  const withoutLinks = withoutInlineImages.replace(/\[[^\]]*\]\(([^)\n]+)\)/g, (_full, rawUrl: string) => {
    addTarget(parseChatFileTarget(stripMarkdownUrlTitle(rawUrl), { quoted: true }));
    return " ";
  });

  const withoutInlineCode = withoutLinks.replace(/`([^`\n]+)`/g, (_full, code: string) => {
    addTarget(parseChatFileTarget(code, { quoted: true }));
    return " ";
  });

  const pattern = /[\p{L}\p{N}_./@~()（）-]+(?:[:#][\p{L}\p{N}:-]+)?/gu;
  for (const match of withoutInlineCode.matchAll(pattern)) {
    const cleaned = match[0].replace(/[.,;]+$/, "");
    const { leading, value } = splitBareFileToken(cleaned);
    const start = match.index! + leading.length;
    if (start && /[\w/:\\@.-]/.test(withoutInlineCode[start - 1])) continue;
    addTarget(parseChatFileTarget(value));
    if (found.size >= MAX_MARKDOWN_IMAGE_PREVIEWS) break;
  }

  return [...found.values()].slice(0, MAX_MARKDOWN_IMAGE_PREVIEWS);
}
