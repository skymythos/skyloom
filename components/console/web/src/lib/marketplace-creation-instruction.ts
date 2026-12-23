import type { Translator } from "./i18n";
import type { MarketplaceCreationInput } from "./marketplace-creation-source";

/** 助手的页面说明不依赖创建时才需要的 YAML 解析器。 */
export function creationInstruction(task: MarketplaceCreationInput & { source: string }, t: Translator): string {
  return [t("marketCreate.request", { resource: t(`marketCreate.${task.kind}`), scope: t(task.scope === "public" ? "skill.lifecycle.public" : "skill.lifecycle.workspace") }),
    task.kind === "skill" ? t("marketCreate.skillContract") : t("marketCreate.templateContract", { kind: task.kind === "flow" ? "Flow" : "WorkNode" }),
    t("authoring.rules"), t("marketCreate.source", { source: JSON.stringify(task.source) }), t("authoring.responseFormat")].join("\n\n");
}
