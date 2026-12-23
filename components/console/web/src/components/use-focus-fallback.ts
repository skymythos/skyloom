import { useCallback, useEffect, useRef } from "react";

/** 标记按钮卸载后焦点可以去的元素，例如列表的搜索框和详情页的返回链接。 */
const FOCUS_FALLBACK_ATTRIBUTE = "data-focus-fallback";

/**
 * 按钮卸载后焦点的去处：在列表中时是列表中标记的元素（搜索框）；
 * 不在列表中时是页面主区域中第一个标记的元素（例如返回链接）。没有标记的元素时返回 null。
 */
function focusFallbackOf(from: Element): HTMLElement | null {
  const selector = `[${FOCUS_FALLBACK_ATTRIBUTE}]`;
  const scope = from.closest("[data-slot=resource-list-workspace], [data-slot=resource-table]") ?? from.closest("main") ?? from.ownerDocument.body;
  return scope.querySelector<HTMLElement>(selector);
}

/**
 * 点击后会卸载自己的按钮（“重试”“清除筛选”）使用：点击时记下焦点的去处，
 * 组件卸载后焦点落回 body 时，把焦点移到这个元素。焦点已经在别处时不移动。
 */
export function useFocusFallback(): (from: Element) => void {
  const target = useRef<HTMLElement | null>(null);
  useEffect(() => () => {
    const next = target.current;
    const active = next?.ownerDocument.activeElement;
    if (next?.isConnected && (!active || active === next.ownerDocument.body)) next.focus();
  }, []);
  return useCallback((from: Element) => { target.current = focusFallbackOf(from); }, []);
}
