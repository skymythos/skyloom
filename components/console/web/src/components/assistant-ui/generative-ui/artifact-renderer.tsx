import { useEffect, useRef, useState } from "react";
import { useI18n } from "../../use-i18n";
import { Button } from "../../ui/button";
import type { UiRenderView } from "./contract";
import { GenerativeUiFallback } from "./fallback";
import { generativeRendererLoader, type GenerativeRenderer } from "./renderer-loader";

function useGenerativeRenderer(onError: (error: unknown) => void) {
  const [renderer, setRenderer] = useState<GenerativeRenderer | undefined>(() => generativeRendererLoader.ready());
  const [failed, setFailed] = useState(false);
  const [loading, setLoading] = useState(!renderer);
  const [attempt, setAttempt] = useState(0);
  const onErrorRef = useRef(onError); onErrorRef.current = onError;
  useEffect(() => {
    if (renderer) return;
    let active = true;
    setLoading(true);
    void generativeRendererLoader.load().then(component => {
      if (active) { setRenderer(() => component); setFailed(false); setLoading(false); }
    }).catch(failure => {
      if (active) { setFailed(true); setLoading(false); onErrorRef.current(failure); }
    });
    return () => { active = false; };
  }, [renderer, attempt]);
  return { renderer, failed, loading, retry: () => setAttempt(value => value + 1) };
}

function RendererFeedback({ artifact, failed, loading, retry }: { artifact: UiRenderView; failed: boolean; loading: boolean; retry: () => void }) {
  const { t } = useI18n();
  return <div className="grid min-w-0 gap-2 text-sm" aria-busy={loading}>
    {failed ? <GenerativeUiFallback code="render_error" summary={artifact.summary} artifactId={artifact.artifactId} catalogVersion={artifact.catalogVersion} />
      : artifact.summary && <p className="break-words text-muted-foreground">{artifact.summary}</p>}
    {loading && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
    {failed && <div role="alert" className="grid gap-2">
      <p className="text-xs text-muted-foreground">{t("consoleError.help")}</p>
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" variant="outline" disabled={loading} onClick={retry}>{t("common.retry")}</Button>
        <Button type="button" size="sm" variant="outline" onClick={() => window.location.reload()}>{t("consoleError.reload")}</Button>
      </div>
    </div>}
  </div>;
}

/** 模块加载只影响当前 artifact；不会重试 Agent、工具或发送消息。 */
export function ArtifactRenderer({ artifact, onError }: { artifact: UiRenderView; onError: (error: unknown) => void }) {
  const state = useGenerativeRenderer(onError);
  const container = useRef<HTMLDivElement>(null);
  const returnFocus = useRef(false);
  useEffect(() => {
    if (!state.renderer || !returnFocus.current) return;
    returnFocus.current = false;
    if (document.activeElement === document.body) container.current?.focus({ preventScroll: true });
  }, [state.renderer]);
  const retry = () => {
    returnFocus.current = Boolean(container.current?.contains(document.activeElement));
    state.retry();
  };
  const Renderer = state.renderer;
  return <div ref={container} tabIndex={-1} className="min-w-0 outline-none focus-visible:ring-2 focus-visible:ring-ring" data-slot="generative-ui-renderer"
    data-testid={Renderer ? "generative-ui-artifact" : undefined} data-artifact-id={artifact.artifactId}
    data-catalog-version={artifact.catalogVersion} data-content-revision={artifact.contentRevision}>
    {Renderer ? <Renderer artifact={artifact} /> : <RendererFeedback artifact={artifact} failed={state.failed} loading={state.loading} retry={retry} />}
  </div>;
}
