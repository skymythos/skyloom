import { createContext, useContext, useLayoutEffect, useRef, type ReactNode, type SyntheticEvent } from "react";

type InteractionMode = "none" | "draft" | "all";
const InteractionBlockedContext = createContext<InteractionMode>("none");
const InteractionInactiveContext = createContext(false);
const draftSelector = "[data-interaction-draft]";

/** 标签容器已经负责 hidden/inert；此处仅让未激活标签的 Portal 同步退出，不转移焦点。 */
export function InteractionScope({ blocked, children }: { blocked: boolean; children: ReactNode }) {
  const inherited = useContext(InteractionInactiveContext);
  return <InteractionInactiveContext.Provider value={blocked || inherited}>{children}</InteractionInactiveContext.Provider>;
}

/** 保活标签的可见性与资源准入独立；后台视图可据此暂停布局测量。 */
export function useInteractionInactive() { return useContext(InteractionInactiveContext); }

/** 只给草稿保留原生交互；文件编辑器、iframe 和执行按钮仍由 inert 阻塞。 */
function restrictToDrafts(root: HTMLElement) {
  const owned = new Map<HTMLElement, string | null>();
  const restore = (node: HTMLElement, previous: string | null) => {
    node.removeAttribute("inert");
    if (previous === null) node.removeAttribute("aria-hidden");
    else node.setAttribute("aria-hidden", previous);
  };
  const reconcile = () => {
    for (const [node, previous] of owned) {
      if (node.matches(draftSelector) || node.querySelector(draftSelector)) {
        restore(node, previous);
        owned.delete(node);
      }
    }
    const visit = (parent: Element) => {
      for (const child of parent.children) {
        if (!(child instanceof HTMLElement) || child.matches(draftSelector)) continue;
        if (child.querySelector(draftSelector)) visit(child);
        else if (!child.hasAttribute("inert")) {
          owned.set(child, child.getAttribute("aria-hidden"));
          child.setAttribute("inert", "");
          child.setAttribute("aria-hidden", "true");
        }
      }
    };
    visit(root);
  };
  reconcile();
  const observer = new MutationObserver(reconcile);
  observer.observe(root, { childList: true, subtree: true });
  return () => {
    observer.disconnect();
    for (const [node, previous] of owned) restore(node, previous);
  };
}

/** 前置条件未满足时保留工作台草稿，仅允许状态页交互；Portal 同样继承阻塞状态。 */
export function InteractionBoundary({ blocked, draftOnly = false, fallback, children }: { blocked: boolean; draftOnly?: boolean; fallback: ReactNode; children: ReactNode }) {
  const inherited = useContext(InteractionBlockedContext);
  const inactive = useContext(InteractionInactiveContext);
  const mode: InteractionMode = inherited === "all" || (blocked && !draftOnly) ? "all" : inherited === "draft" || (blocked && draftOnly) ? "draft" : "none";
  const unavailable = mode === "all";
  const showFallback = blocked && inherited !== "all";
  const fallbackRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (!showFallback || inactive) return;
    const active = document.activeElement;
    // 后台标签的准备状态不能抢走标签栏或其他工作区中的合法焦点。
    if (active instanceof HTMLElement && active !== document.body && !contentRef.current?.contains(active)) return;
    // 主会话与 Thread 可同时复查；任一仍可编辑的草稿都不应被另一边界的状态页抢焦点。
    const editingDraft = mode === "draft" && active instanceof Element && active.closest(draftSelector);
    if (!editingDraft) fallbackRef.current?.focus();
  }, [mode, showFallback, inactive]);
  useLayoutEffect(() => {
    if (mode === "draft" && contentRef.current) return restrictToDrafts(contentRef.current);
  }, [mode]);
  const preventExecution = (event: SyntheticEvent) => {
    if (mode !== "draft") return;
    event.preventDefault();
    event.stopPropagation();
  };
  return <div className="flex size-full min-h-0 min-w-0 flex-1 flex-col">
    {showFallback && <div ref={fallbackRef} tabIndex={-1} className={mode === "draft" ? "shrink-0 outline-none" : "flex min-h-0 min-w-0 flex-1 flex-col outline-none"}>{fallback}</div>}
    <InteractionBlockedContext.Provider value={mode}>
      <div ref={contentRef} hidden={unavailable} inert={unavailable} aria-hidden={unavailable || undefined} onSubmitCapture={preventExecution} className={unavailable ? "hidden" : "flex min-h-0 min-w-0 flex-1 flex-col"}>{children}</div>
    </InteractionBlockedContext.Provider>
  </div>;
}

/** 浮层在阻塞期间卸载其 Portal，释放焦点陷阱和滚动锁，业务组件保持挂载。 */
export function useInteractionBlocked() {
  const blocked = useContext(InteractionBlockedContext) !== "none";
  const inactive = useContext(InteractionInactiveContext);
  return blocked || inactive;
}
