import { Component, type ErrorInfo, type ReactNode } from "react";
import { useLocation } from "react-router-dom";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";
import { cn } from "../lib/utils";

type Level = "application" | "page" | "panel";
type Props = { children: ReactNode; resetKey?: string; level?: Level; floating?: boolean };
type State = { failed: boolean; resetKey?: string };

/** 区域异常不卸载相邻导航与编辑区；切换资源后解除旧故障，不自动重放任何写操作。 */
export class ConsoleErrorBoundary extends Component<Props, State> {
  state: State = { failed: false, resetKey: this.props.resetKey };

  static getDerivedStateFromError(): Partial<State> { return { failed: true }; }

  static getDerivedStateFromProps(props: Props, state: State): Partial<State> | null {
    return props.resetKey !== state.resetKey ? { failed: false, resetKey: props.resetKey } : null;
  }

  componentDidCatch(_error: Error, info: ErrorInfo) {
    // 记录组件位置，不把可能含业务内容的异常正文暴露给页面或日志。
    console.error("Console rendering failed", { level: this.props.level ?? "page", componentStack: info.componentStack });
  }

  render() {
    return this.state.failed
      ? <ConsoleErrorFallback level={this.props.level} floating={this.props.floating} onRetry={() => this.setState({ failed: false })} />
      : this.props.children;
  }
}

/** 页面切换（含查询参数和同地址导航）恢复新区域，正常重渲染不重置页面草稿。 */
export function ConsoleRouteBoundary({ children, ...props }: Omit<Props, "resetKey">) {
  const location = useLocation();
  return <ConsoleErrorBoundary {...props} resetKey={location.key}>{children}</ConsoleErrorBoundary>;
}

/** 根级兜底不依赖 Router 或 Query Provider；资源加载失败时仍有完整刷新入口。 */
export function ConsoleErrorFallback({ level = "page", onRetry, floating }: { level?: Level; onRetry?: () => void; floating?: boolean }) {
  const { t } = useI18n();
  return <section role="alert" className={cn("grid min-w-0 content-center justify-items-start gap-3 p-7 text-sm", floating && "fixed right-4 bottom-4 z-[70] max-w-sm rounded-xl border border-border bg-background shadow-lg")}>
    <h2 className="font-semibold">{t(`consoleError.${level}`)}</h2>
    <p className="text-xs text-muted-foreground">{t("consoleError.help")}</p>
    <div className="flex flex-wrap gap-2">
      {onRetry && <Button type="button" variant="outline" onClick={onRetry}>{t("common.retry")}</Button>}
      <Button type="button" variant="outline" onClick={() => window.location.reload()}>{t("consoleError.reload")}</Button>
      {level === "application" && <Button variant="link" asChild><a href="/">{t("consoleError.home")}</a></Button>}
    </div>
  </section>;
}
