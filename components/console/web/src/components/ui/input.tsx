import { forwardRef, type InputHTMLAttributes } from "react";
import { cn } from "../../lib/utils";

/**
 * TDesign 1.18.5 输入框类名配方（对齐 TDesign 官方样式里的 `.t-input` 与 `.t-is-disabled`/`.t-is-readonly`）。
 *
 * P1 适配决策：只套 TDesign 类名，不渲染 tdesign-react 的 Input 组件。该组件把 `className`、`id`、
 * `aria-*`、`inputMode`、`onKeyDown` 等 rest props 落在外层 `div.t-input__wrap`（`es/input/Input.js`），
 * 内层真实 `<input>` 只接收固定 props；`ref` 还是 `{currentElement,inputElement,...}` imperative handle。
 * 直接用它会让 `<label htmlFor>`、`aria-label/aria-invalid`、焦点与 222 处受控 `onChange` 指向错误节点。
 * 原生 `<input>` + TDesign 类名让 DOM 语义、事件与 ref 合同保持原样，视觉仍由 TDesign 主题承担。
 *
 * `block` 覆盖 `.t-input` 的 `display:flex`（该规则原本给外层 div 用），避免替换元素上的 flex 盒行为差异。
 */
const inputClass = "t-input block w-full min-w-0 bg-surface-input placeholder:text-muted-foreground disabled:cursor-not-allowed disabled:bg-surface-subtle read-only:bg-surface-subtle read-only:text-muted-foreground";

export const Input = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement>>(({ className, disabled, readOnly, ...props }, ref) => {
  return <input ref={ref} className={cn(inputClass, disabled && "t-is-disabled", readOnly && "t-is-readonly", className)} data-slot="input" disabled={disabled} readOnly={readOnly} {...props} />;
});
Input.displayName = "Input";
