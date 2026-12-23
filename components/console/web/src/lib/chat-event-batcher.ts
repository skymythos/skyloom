export interface ChatEventBatcherOptions<T> {
  onFlush: (events: T[]) => void;
  isImmediate?: (event: T) => boolean;
}

/** 按渲染帧合并高频 SSE 事件，关键生命周期与终态事件立即顺次冲刷。 */
export function createChatEventBatcher<T>({ onFlush, isImmediate }: ChatEventBatcherOptions<T>) {
  let queue: T[] = [];
  let frameId: number | undefined;
  let disposed = false;

  const cancelScheduled = () => {
    if (frameId === undefined) return;
    if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(frameId);
    frameId = undefined;
  };

  const flush = () => {
    cancelScheduled();
    if (disposed || !queue.length) return;
    const batch = queue;
    queue = [];
    onFlush(batch);
  };

  const push = (event: T) => {
    if (disposed) return;
    queue.push(event);
    if (isImmediate?.(event)) {
      flush();
      return;
    }
    if (frameId !== undefined) return;
    if (typeof requestAnimationFrame === "function") {
      frameId = requestAnimationFrame(() => {
        frameId = undefined;
        flush();
      });
      return;
    }
    queueMicrotask(flush);
  };

  const dispose = () => {
    disposed = true;
    queue = [];
    cancelScheduled();
  };

  return { push, flush, dispose };
}
