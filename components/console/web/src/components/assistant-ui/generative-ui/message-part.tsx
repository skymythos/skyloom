import { useCallback, useEffect, useMemo, useRef } from "react";
import {
  FUSION_UI_CATALOG_VERSION,
  createDiagnostic,
  type GenerativeUiDiagnostic,
  type UiArtifactBinding,
} from "./contract";
import {
  artifactDigest,
  reduceArtifactRevision,
  validateArtifactCandidate,
  type ArtifactMode,
  type ArtifactRevisionState,
} from "./validate";
import { ArtifactRenderer } from "./artifact-renderer";
import { GenerativeUiErrorBoundary, GenerativeUiFallback } from "./fallback";

/**
 * 生成式 UI 的挂载入口。
 *
 * 消费顺序固定为：版本与大小检查 → schema / 组件 / props 校验 → 稳定节点 key 校验
 * → revision 归约 → artifact 级 ErrorBoundary 内渲染。任何一步失败都只降级本
 * artifact，不重试 Agent 或工具。
 */

export type GenerativeUiArtifactProps = {
  /** 不可信候选：工具结果、原生 Part spec 或宿主构造的 Envelope。 */
  candidate: unknown;
  /** 宿主绑定身份；source / artifactId / revision 只能来自这里。 */
  binding: UiArtifactBinding;
  mode: ArtifactMode;
  onDiagnostic?: (diagnostic: GenerativeUiDiagnostic) => void;
};

export function GenerativeUiArtifact({ candidate, binding, mode, onDiagnostic }: GenerativeUiArtifactProps) {
  const bindingKey = [
    mode,
    binding.artifactId,
    binding.contentRevision ?? "none",
    binding.source.scopeKey,
    binding.source.workspaceId,
    binding.source.conversationId ?? "",
    binding.source.messageId,
    binding.source.turnId ?? "",
    binding.source.toolCallId ?? "",
  ].join("\u0000");

  // 候选来自每次消息投影的新对象；绑定字段用字符串 key 稳定住校验结果。
  const validation = useMemo(
    () => validateArtifactCandidate(candidate, binding, mode),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- binding 由 bindingKey 覆盖
    [candidate, bindingKey],
  );

  const identityKey = JSON.stringify([mode, binding.artifactId, binding.source]);
  const identityRef = useRef(identityKey);
  const stateRef = useRef<ArtifactRevisionState | undefined>(undefined);
  // 同名 artifact 可出现在不同消息或作用域；最后合法快照不得跨身份复用。
  if (identityRef.current !== identityKey) {
    identityRef.current = identityKey;
    stateRef.current = undefined;
  }
  let decision: ReturnType<typeof reduceArtifactRevision> | undefined;
  if (validation.ok && validation.view.contentRevision !== undefined) {
    const digest = artifactDigest(validation.view);
    decision = reduceArtifactRevision(
      stateRef.current,
      { view: validation.view, revision: validation.view.contentRevision, digest },
      binding,
    );
    // 只在挂载新快照时推进本地状态；相同 revision 复用、冲突保留最后合法版本。
    if (decision.action === "mount") {
      stateRef.current = { view: decision.view, revision: decision.revision, digest: decision.digest };
    }
  }

  const view = validation.ok ? (decision?.view ?? validation.view) : undefined;
  // 新快照不合法（半截 JSON、超限、旧目录版本）时不挂载组件树：同一 artifact 已有
  // 最后合法版本则保留它，否则显示摘要与诊断编号。
  const lastValid = stateRef.current?.view.artifactId === binding.artifactId ? stateRef.current.view : undefined;

  const diagnostics = useMemo(() => {
    if (!validation.ok) return validation.diagnostics;
    const conflictDiagnostic = decision?.action === "conflict" ? decision.diagnostic : undefined;
    return conflictDiagnostic ? [...validation.diagnostics, conflictDiagnostic] : validation.diagnostics;
  }, [validation, decision]);

  const diagnosticsKey = diagnostics.map((diagnostic) => `${diagnostic.code}:${diagnostic.detail ?? ""}`).sort().join("|");
  const emittedRef = useRef("");
  useEffect(() => {
    if (!onDiagnostic || diagnosticsKey === "" || emittedRef.current === diagnosticsKey) return;
    emittedRef.current = diagnosticsKey;
    for (const diagnostic of diagnostics) onDiagnostic(diagnostic);
  }, [diagnostics, diagnosticsKey, onDiagnostic]);

  const handleRenderError = useCallback(
    (error: unknown) => {
      onDiagnostic?.(
        createDiagnostic("render_error", binding, error instanceof Error ? error.name : "artifact render failed"),
      );
    },
    // binding 身份由 bindingKey 覆盖，回调只用于上报诊断。
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [bindingKey, onDiagnostic],
  );

  const artifact = view ?? lastValid;
  if (!artifact) {
    const code = validation.ok ? "invalid_candidate" : validation.code;
    const summary = validation.ok ? undefined : validation.summary;
    return (
      <GenerativeUiFallback
        code={code}
        summary={summary}
        artifactId={binding.artifactId}
        catalogVersion={FUSION_UI_CATALOG_VERSION}
        detail={validation.ok ? undefined : validation.detail}
      />
    );
  }

  const resetKey = `${identityKey}:${artifact.contentRevision ?? "native"}`;
  return (
    <GenerativeUiErrorBoundary
      resetKey={resetKey}
      fallback={() => (
        <GenerativeUiFallback
          code="render_error"
          summary={artifact.summary}
          artifactId={artifact.artifactId}
          catalogVersion={artifact.catalogVersion}
        />
      )}
      onError={handleRenderError}
    >
      <div
        className="min-w-0"
        data-slot="generative-ui-artifact"
        data-artifact-id={artifact.artifactId}
        data-catalog-version={artifact.catalogVersion}
        data-content-revision={artifact.contentRevision}
      >
        <ArtifactRenderer artifact={artifact} onError={handleRenderError} />
      </div>
    </GenerativeUiErrorBoundary>
  );
}
