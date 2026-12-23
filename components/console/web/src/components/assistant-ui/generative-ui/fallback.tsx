import { Alert } from "tdesign-react";
import { Component, type ErrorInfo, type ReactNode } from "react";
import type { GenerativeUiDiagnosticCode } from "./contract";

/**
 * 生成式 UI 的降级呈现：未知组件、超限、旧目录版本或渲染异常都收敛为
 * "摘要 + 诊断编号"，只阻断本 artifact，不影响同一条消息的其他 Part 与整条 Thread。
 */

export type GenerativeUiFallbackProps = {
  code: GenerativeUiDiagnosticCode;
  /** 模型提供的可选摘要；渲染为纯文本，不做 HTML/Markdown 解释。 */
  summary?: string;
  artifactId?: string;
  catalogVersion?: string;
  /** 结构化说明，只包含路径与组件名。 */
  detail?: string;
};

/** 渲染异常用错误态；版本/契约问题用警示态，保持"只降级本 artifact"的语义。 */
function themeFor(code: GenerativeUiDiagnosticCode): "warning" | "error" {
  return code === "render_error" ? "error" : "warning";
}

export function GenerativeUiFallback({ code, summary, artifactId, catalogVersion, detail }: GenerativeUiFallbackProps) {
  const heading = summary?.trim() ? summary : code;
  return (
    <div className="min-w-0" data-testid="generative-ui-fallback" data-diagnostic-code={code}>
      <Alert
        theme={themeFor(code)}
        title={<span className="break-words text-sm [overflow-wrap:anywhere]">{heading}</span>}
        message={
          <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 font-mono text-2xs text-muted-foreground">
            <span data-testid="generative-ui-diagnostic-code">{code}</span>
            {artifactId ? <span className="break-all">/{artifactId}</span> : null}
            {catalogVersion ? <span>{catalogVersion}</span> : null}
            {detail ? <span className="break-words [overflow-wrap:anywhere]">{detail}</span> : null}
          </span>
        }
        className="min-w-0"
      />
    </div>
  );
}

type ArtifactErrorBoundaryProps = {
  resetKey: string;
  fallback: (error: unknown) => ReactNode;
  onError?: (error: unknown) => void;
  children: ReactNode;
};

type ArtifactErrorBoundaryState = { failed: boolean };

/**
 * artifact 级错误边界：单个组件异常时只替换本 artifact，并保留摘要与诊断编号。
 * 恢复展示不触发任何业务副作用；UI 渲染失败不会自动重试 Agent 或工具。
 */
export class GenerativeUiErrorBoundary extends Component<ArtifactErrorBoundaryProps, ArtifactErrorBoundaryState> {
  state: ArtifactErrorBoundaryState = { failed: false };

  private error: unknown = undefined;

  static getDerivedStateFromError(): ArtifactErrorBoundaryState {
    return { failed: true };
  }

  componentDidCatch(error: unknown, _info: ErrorInfo) {
    this.error = error;
    this.props.onError?.(error);
  }

  componentDidUpdate(previous: ArtifactErrorBoundaryProps) {
    if (previous.resetKey !== this.props.resetKey && this.state.failed) {
      this.error = undefined;
      this.setState({ failed: false });
    }
  }

  render() {
    if (this.state.failed) return this.props.fallback(this.error);
    return this.props.children;
  }
}
