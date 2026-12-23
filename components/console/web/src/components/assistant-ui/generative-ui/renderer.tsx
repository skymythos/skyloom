import { GenerativeUIRender } from "@assistant-ui/react";
import type { UiRenderView } from "./contract";
import { GENERATIVE_UI_COMPONENTS } from "./registry";

/** 只接收轻量入口已验证并归约过的合法快照；重型目录在首次真实卡片时加载。 */
export function GenerativeUiRenderer({ artifact }: { artifact: UiRenderView }) {
  return <GenerativeUIRender spec={artifact.spec} components={GENERATIVE_UI_COMPONENTS} />;
}
