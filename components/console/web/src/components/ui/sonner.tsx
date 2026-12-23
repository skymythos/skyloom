import { CircleAlert, CircleCheck, Info, LoaderCircle, TriangleAlert, X } from "lucide-react";
import { Toaster as SonnerToaster, toast, type ToasterProps } from "sonner";
import { useConsolePreferences } from "../console-preferences";
import { useI18n } from "../use-i18n";
import { cn } from "../../lib/utils";
import { buttonVariants } from "./button";

/**
 * 全局 toast。应用根部只挂载一个 <Toaster />，页面通过 `toast` 或查询客户端的 meta.feedback 发提示。
 * 使用 sonner 的 unstyled 模式，视觉由这里的 Tailwind 语义令牌决定，随明暗主题切换。
 */
/**
 * 唯一的 toast 出口：页面与查询层都从本文件取 toast（文件末尾 `export { toast }`），
 * 不在别处直接 import `sonner`；将来把反馈换成 TDesign Message/Notification 只需改这一个文件。
 */
export const toastBase = "group/toast relative flex w-[22rem] items-start gap-3 rounded-lg border border-border bg-surface-raised p-4 pr-9 text-sm text-foreground shadow-popover data-[type=success]:border-success/40 data-[type=error]:border-destructive/40 data-[type=warning]:border-warning/50 data-[type=info]:border-info/40";

// check-i18n 把 title / description 属性当作界面文案；样式类放进常量，避免误判。
const titleClass = "font-semibold break-words";
const descriptionClass = "text-sm break-words whitespace-pre-line text-muted-foreground";

const toastClassNames = {
  toast: toastBase,
  content: "flex min-w-0 flex-1 flex-col gap-1",
  title: titleClass,
  description: descriptionClass,
  icon: "mt-0.5 flex size-4 shrink-0 items-center justify-center",
  actionButton: cn(buttonVariants({ variant: "outline", size: "sm" }), "mt-2 w-fit"),
  cancelButton: cn(buttonVariants({ variant: "ghost", size: "sm" }), "mt-2 w-fit"),
  // 交互态来自共享 ghost 图标按钮；这里只定位并缩小尺寸。
  closeButton: cn(buttonVariants({ variant: "ghost", size: "icon" }), "absolute top-2 right-2 size-6 min-h-6"),
} as const;

const toastIcons = {
  success: <CircleCheck className="size-4 text-success" aria-hidden="true" />,
  error: <CircleAlert className="size-4 text-destructive" aria-hidden="true" />,
  warning: <TriangleAlert className="size-4 text-warning" aria-hidden="true" />,
  info: <Info className="size-4 text-info" aria-hidden="true" />,
  loading: <LoaderCircle className="size-4 animate-spin text-muted-foreground" aria-hidden="true" />,
  close: <X className="size-3.5" aria-hidden="true" />,
} as const;

/**
 * Radix 模态浮层打开时给 body 设置 pointer-events:none；Toaster 在应用根部，
 * 用 pointer-events-auto 恢复点击。浮层原语同时放行对 toast 的外部点击，见 toast-interaction.ts。
 */
const toasterClass = "pointer-events-auto";

export function Toaster({ className, ...props }: ToasterProps) {
  const { t } = useI18n();
  const { resolvedTheme } = useConsolePreferences();
  return <SonnerToaster
    className={cn(toasterClass, className)}
    theme={resolvedTheme}
    position="bottom-right"
    closeButton
    customAriaLabel={t("feedback.toastRegion")}
    icons={toastIcons}
    toastOptions={{ unstyled: true, classNames: toastClassNames, closeButtonAriaLabel: t("feedback.toastClose") }}
    {...props}
  />;
}

export { toast };
