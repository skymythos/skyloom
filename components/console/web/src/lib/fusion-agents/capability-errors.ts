import { readReadyLanguage, translate, type MessageKey, type Translator } from "../i18n";

// 能力相关的发布和运行拒绝码，转换为指出步骤、并告诉用户怎么处理的说明。
const CAPABILITY_CODES = ["capability.unresolved", "capability.platform_mismatch", "capability.legacy_reference"] as const;

const CODE_KEYS: Record<(typeof CAPABILITY_CODES)[number], MessageKey> = {
  "capability.unresolved": "agents.steps.errorUnresolved",
  "capability.platform_mismatch": "agents.steps.errorPlatform",
  "capability.legacy_reference": "agents.steps.errorLegacy",
};

export function isCapabilityCode(code: string): boolean {
  return (CAPABILITY_CODES as readonly string[]).includes(code);
}

/** 没有传入翻译函数时，按用户保存的界面语言翻译。 */
function storedTranslator(): Translator {
  const language = readReadyLanguage();
  return (key, values) => translate(language, key, values);
}

/** stepName 是步骤名称；detail 是服务端给出的引用。界面层可以传入自己的 t。 */
export function capabilityMessage(code: string, stepName: string, detail?: string, t: Translator = storedTranslator()): string {
  const step = stepName ? t("agents.steps.errorStepNamed", { name: stepName }) : t("agents.steps.errorStepUnnamed");
  const ref = detail ? t("agents.steps.errorDetail", { detail }) : "";
  const key = CODE_KEYS[code as keyof typeof CODE_KEYS] ?? CODE_KEYS["capability.legacy_reference"];
  return t(key, { step, detail: ref });
}
