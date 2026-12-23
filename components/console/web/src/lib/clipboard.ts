/** 返回执行剪贴板降级复制的挂载容器；若当前处于 Modal Dialog 焦点陷阱内则挂入该 Dialog。 */
function clipboardMountContainer(): Element | null {
  if (typeof document === "undefined") return null;
  const active = document.activeElement instanceof Element ? document.activeElement.closest('[role="dialog"]') : null;
  return active ?? document.body;
}

/** 构造不可见但可被浏览器选中的临时 textarea，避免触发视口滚动或屏幕阅读器播报。 */
function createHiddenTextarea(text: string): HTMLTextAreaElement {
  const textarea = document.createElement("textarea");
  textarea.value = text;
  textarea.readOnly = true;
  textarea.tabIndex = -1;
  textarea.setAttribute("aria-hidden", "true");
  textarea.className = "pointer-events-none fixed top-0 left-0 size-px opacity-0";
  return textarea;
}

/** 非安全上下文（HTTP 私网 IP）或无 Clipboard API 时通过临时 textarea + execCommand 复制。 */
function copyWithExecCommand(text: string): boolean {
  if (typeof document === "undefined" || typeof document.execCommand !== "function") return false;
  const container = clipboardMountContainer();
  if (!container) return false;
  const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const textarea = createHiddenTextarea(text);
  container.appendChild(textarea);
  try {
    textarea.focus({ preventScroll: true });
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    textarea.remove();
    previousFocus?.focus({ preventScroll: true });
  }
}

/** 复制文本到剪贴板；优先使用 Clipboard API，失败或非 HTTPS 上下文时自动降级。 */
export async function copyTextToClipboard(text: string): Promise<boolean> {
  if (typeof navigator !== "undefined" && typeof navigator.clipboard?.writeText === "function") {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // 非安全上下文或权限受限时继续尝试 DOM 选区降级复制。
    }
  }
  return copyWithExecCommand(text);
}

/** 复制文本到剪贴板，若所有方式均不可用则抛出异常，便于沿用既有 catch / useMutation 提示逻辑。 */
export async function copyTextOrThrow(text: string): Promise<void> {
  const copied = await copyTextToClipboard(text);
  if (!copied) throw new Error("clipboard_unavailable");
}
