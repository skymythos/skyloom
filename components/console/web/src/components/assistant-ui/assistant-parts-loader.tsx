import { useEffect, useState, type ComponentType } from "react";
import type { AssistantPartsConfig } from "./assistant-parts-types";

type AssistantPartsComponent = ComponentType<AssistantPartsConfig>;
type PartsModule = { AssistantParts: AssistantPartsComponent };

/** 按需加载原生 Part 渲染器（含工具卡与生成式 UI）；失败不锁定为永久拒绝态。 */
export function createAssistantPartsLoader(importer: () => Promise<PartsModule>) {
  let loaded: AssistantPartsComponent | undefined;
  let request: Promise<AssistantPartsComponent> | undefined;
  return {
    ready: () => loaded,
    load: () => (request ??= importer().then((module) => {
      loaded = module.AssistantParts;
      return loaded;
    }).catch((error) => {
      request = undefined;
      throw error;
    })),
  };
}

export const assistantPartsLoader = createAssistantPartsLoader(() => import("./assistant-parts"));

export function DeferredAssistantParts(props: AssistantPartsConfig) {
  const [Component, setComponent] = useState<AssistantPartsComponent | undefined>(() => assistantPartsLoader.ready());
  useEffect(() => {
    if (Component) return;
    let active = true;
    void assistantPartsLoader.load().then((loaded) => {
      if (active) setComponent(() => loaded);
    }).catch(() => {});
    return () => { active = false; };
  }, [Component]);
  if (!Component) return null;
  return <Component {...props} />;
}
