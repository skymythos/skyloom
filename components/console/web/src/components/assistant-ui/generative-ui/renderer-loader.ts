import type { ComponentType } from "react";
import type { UiRenderView } from "./contract";

export type GenerativeRenderer = ComponentType<{ artifact: UiRenderView }>;
type RendererModule = { GenerativeUiRenderer: GenerativeRenderer };

/** 共享成功模块与在途请求，失败不固定在 React.lazy 的 rejected 资源中。 */
export function createGenerativeRendererLoader(importer: () => Promise<RendererModule>) {
  let renderer: GenerativeRenderer | undefined;
  let request: Promise<GenerativeRenderer> | undefined;
  return {
    ready: () => renderer,
    load: () => request ??= importer().then(module => {
      renderer = module.GenerativeUiRenderer;
      return renderer;
    }).catch(error => {
      request = undefined;
      throw error;
    }),
  };
}

export const generativeRendererLoader = createGenerativeRendererLoader(() => import("./renderer"));
