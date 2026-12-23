import { useEffect, useState, type ComponentType } from "react";
import type { GenerativeUiFallbackProps } from "./fallback";
import type { GenerativeUiArtifactProps } from "./message-part";

type GenerativePartExports = {
  GenerativeUiArtifact: ComponentType<GenerativeUiArtifactProps>;
  GenerativeUiFallback: ComponentType<GenerativeUiFallbackProps>;
};

/** 仅在消息实际包含 UI Part 时按需加载生成式 UI 校验与降级组件，避免纯文本会话背负 TDesign 依赖。 */
export function createGenerativePartLoader(importer: () => Promise<GenerativePartExports>) {
  let loaded: GenerativePartExports | undefined;
  let request: Promise<GenerativePartExports> | undefined;
  return {
    ready: () => loaded,
    load: () => (request ??= importer().then((module) => {
      loaded = {
        GenerativeUiArtifact: module.GenerativeUiArtifact,
        GenerativeUiFallback: module.GenerativeUiFallback,
      };
      return loaded;
    }).catch((error) => {
      request = undefined;
      throw error;
    })),
  };
}

export const generativePartLoader = createGenerativePartLoader(() => import("./index"));

function useGenerativeParts() {
  const [loaded, setLoaded] = useState<GenerativePartExports | undefined>(() => generativePartLoader.ready());
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (loaded) return;
    let active = true;
    void generativePartLoader.load().then((exports) => {
      if (active) setLoaded(exports);
    }).catch(() => {
      if (active) setFailed(true);
    });
    return () => { active = false; };
  }, [loaded]);
  return { loaded, failed };
}

function LightweightFallback({ code, summary, artifactId, catalogVersion, detail }: GenerativeUiFallbackProps) {
  const heading = summary?.trim() ? summary : code;
  return (
    <div
      className="min-w-0 rounded-lg border border-border bg-surface-subtle px-3 py-2 text-xs"
      data-testid="generative-ui-fallback"
      data-diagnostic-code={code}
    >
      <div className="break-words text-sm [overflow-wrap:anywhere]">{heading}</div>
      <div className="mt-1 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 font-mono text-2xs text-muted-foreground">
        <span data-testid="generative-ui-diagnostic-code">{code}</span>
        {artifactId ? <span className="break-all">/{artifactId}</span> : null}
        {catalogVersion ? <span>{catalogVersion}</span> : null}
        {detail ? <span className="break-words [overflow-wrap:anywhere]">{detail}</span> : null}
      </div>
    </div>
  );
}

export function DeferredGenerativeUiArtifact(props: GenerativeUiArtifactProps) {
  const { loaded, failed } = useGenerativeParts();
  if (loaded) {
    const Artifact = loaded.GenerativeUiArtifact;
    return <Artifact {...props} />;
  }
  if (failed) {
    return <LightweightFallback code="render_error" artifactId={props.binding.artifactId} />;
  }
  return null;
}

export function DeferredGenerativeUiFallback(props: GenerativeUiFallbackProps) {
  const { loaded } = useGenerativeParts();
  if (loaded) {
    const Fallback = loaded.GenerativeUiFallback;
    return <Fallback {...props} />;
  }
  return <LightweightFallback {...props} />;
}
