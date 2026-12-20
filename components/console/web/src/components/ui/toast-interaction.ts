/**
 * 模态浮层（Dialog、Drawer）与全局 toast 的协作。
 * Toaster 挂在应用根部，不在浮层内；Radix 会把对 toast 的点击当作外部交互并关闭浮层。
 * 浮层原语用 ignoreToastInteraction 包住 onPointerDownOutside / onInteractOutside，
 * 让 toast 的关闭按钮和“复制错误编号”可以直接点击，浮层保持打开。
 */
const toastSelector = "[data-sonner-toast], [data-sonner-toaster]";

interface OutsideEvent {
  target: EventTarget | null;
  detail?: { originalEvent?: Event };
  preventDefault(): void;
}

function insideToast(target: EventTarget | null | undefined): boolean {
  return target instanceof Element && target.closest(toastSelector) !== null;
}

/** 事件发生在 toast 区域内。 */
export function isToastInteraction(event: OutsideEvent): boolean {
  return insideToast(event.target) || insideToast(event.detail?.originalEvent?.target);
}

/** 交互发生在 toast 内时阻止浮层关闭，并跳过调用方的处理（例如“有未保存修改”确认）。 */
export function ignoreToastInteraction<E extends OutsideEvent>(handler?: (event: E) => void): (event: E) => void {
  return (event) => {
    if (isToastInteraction(event)) {
      event.preventDefault();
      return;
    }
    handler?.(event);
  };
}
