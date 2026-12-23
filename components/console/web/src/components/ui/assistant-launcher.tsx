import { forwardRef, type ComponentPropsWithoutRef } from "react";
import { cn } from "../../lib/utils";
import { Button } from "./button";

export type AssistantLauncherProps = Omit<ComponentPropsWithoutRef<typeof Button>, "style">;

/** 右侧垂直居中的页面助手贴边句柄，避免遮挡右下角页面操作按钮。 */
export const AssistantLauncher = forwardRef<HTMLButtonElement, AssistantLauncherProps>(function AssistantLauncher(
  { className, children, type = "button", variant = "ghost", size = "sm", ...props },
  ref,
) {
  return (
    <Button
      ref={ref}
      type={type}
      variant={variant}
      size={size}
      className={cn(
        "group fixed right-0 top-1/2 z-30 h-auto w-auto min-h-10 -translate-y-1/2 rounded-l-full rounded-r-none border border-r-0 border-border/80 bg-background/95 py-2 pl-2 pr-1.5 shadow-md backdrop-blur-sm transition-[background-color,border-color,box-shadow,padding] duration-200 hover:border-border hover:bg-surface hover:pl-3 hover:pr-2.5 hover:shadow-lg focus-visible:border-border focus-visible:bg-surface focus-visible:pl-3 focus-visible:pr-2.5 focus-visible:shadow-lg",
        className,
      )}
      {...props}
    >
      {children}
    </Button>
  );
});
