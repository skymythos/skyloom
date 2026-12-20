import { cva, type VariantProps } from "class-variance-authority";
import { forwardRef, type TextareaHTMLAttributes } from "react";
import { cn } from "../../lib/utils";

/**
 * TDesign 1.18.5 文本域类名配方（对齐 TDesign 官方样式里的 `.t-textarea__inner`）。
 *
 * P1 适配决策：只套 TDesign 类名，不渲染 tdesign-react 的 Textarea 组件。该组件 `ref` 是
 * `{currentElement,textareaElement}`（非 DOM），`className` 同时落到 wrapper 与 textarea，
 * 并把 `onFocus/onBlur/onKeyDown/onPaste` 改写成 `(value, context)` 签名（`es/textarea/Textarea.js`），
 * 与现有 `React.ChangeEventHandler`/键盘事件合同冲突。保留原生 `<textarea>` 后，`event.target.value`、
 * `event.currentTarget.form`、`event.nativeEvent.isComposing` 等调用点无需改动。
 *
 * 默认变体用 `h-auto` 覆盖 `.t-textarea__inner` 的固定高度 `var(--td-comp-size-xxxl)`，使原生 `rows` 与
 * 父级 flex/grid 伸展生效，同时保留 `min-h-22` 最小高度下限；composer 变体是对话输入内核，继续用 Tailwind
 * 覆盖掉 TDesign 的边框/内边距/焦点环，避免迁移顺带改变聊天输入体验。
 */
const textareaVariants = cva("t-textarea__inner block w-full min-w-0 placeholder:text-muted-foreground", {
  variants: {
    variant: {
      default:
        "h-auto min-h-22 resize-y bg-surface-input leading-relaxed disabled:cursor-not-allowed disabled:bg-surface-subtle disabled:text-muted-foreground disabled:opacity-50 read-only:bg-surface-subtle read-only:text-muted-foreground",
      composer:
        "h-auto min-h-12 max-h-40 resize-none rounded-none border-0 bg-transparent px-1 py-0 leading-6 field-sizing-content focus:shadow-none disabled:cursor-not-allowed disabled:text-muted-foreground",
    },
  },
  defaultVariants: { variant: "default" },
});

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaHTMLAttributes<HTMLTextAreaElement> & VariantProps<typeof textareaVariants>>(({ className, variant, ...props }, ref) => (
  <textarea ref={ref} className={cn(textareaVariants({ variant }), className)} data-slot="textarea" {...props} />
));
Textarea.displayName = "Textarea";
