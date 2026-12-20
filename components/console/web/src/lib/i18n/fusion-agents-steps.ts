import type { MessageCatalog } from "../i18n-types";

/** Fusion Agents 步骤设置与能力（Skill、CLI、MCP）选择的文案。 */
export const fusionAgentsStepsMessages = {
  // 步骤字段
  "agents.steps.editVariables": { "zh-CN": "编辑环境变量", en: "Edit variables" },
  "agents.steps.addToEnv": { "zh-CN": "在{{env}}中补充", en: "Add to {{env}}" },
  // 指令与引用
  "agents.steps.instructions": { "zh-CN": "Prompt", en: "Prompt" },
  "agents.steps.instructionsPlaceholder": { "zh-CN": "这一步要做什么。{{text}} 引用运行时输入，{{步骤名}} 引用那一步的结果。", en: "What this step does. {{text}} is a run input; {{Step name}} is that step's result." },
  // 步骤抽屉
  "agents.steps.deletedEnv": { "zh-CN": "已删除的环境", en: "Deleted environment" },
  "agents.steps.stepEnv": { "zh-CN": "这一步的环境", en: "Environment for this step" },
  "agents.steps.envPlaceholder": { "zh-CN": "选择环境", en: "Choose an environment" },
  "agents.steps.crossEnvInput": { "zh-CN": "“{{step}}”在{{from}}运行，结果会带到{{to}}。", en: "“{{step}}” runs in {{from}}. Its result moves to {{to}}." },
  "agents.steps.done": { "zh-CN": "完成", en: "Done" },
  "agents.steps.sheetTitle": { "zh-CN": "步骤：{{name}}", en: "Step: {{name}}" },
  "agents.steps.stepName": { "zh-CN": "步骤名称", en: "Step name" },
  "agents.steps.deleteStep": { "zh-CN": "删除步骤", en: "Delete step" },
  // 能力选择
  // 环境的能力清单
  "agents.steps.plaintextSecrets": { "zh-CN": "密钥未加密传输", en: "Secrets sent unencrypted" },
  // 能力错误：说清楚哪一步、什么问题、怎么处理
  "agents.steps.errorStepNamed": { "zh-CN": "步骤“{{name}}”", en: "Step “{{name}}”" },
  "agents.steps.errorStepUnnamed": { "zh-CN": "有个步骤", en: "A step" },
  "agents.steps.errorDetail": { "zh-CN": "（{{detail}}）", en: " ({{detail}})" },
  "agents.steps.errorUnresolved": { "zh-CN": "{{step}}的能力版本不可用{{detail}}，请检查 Agent 配置", en: "{{step}} uses an unavailable tool release{{detail}}. Check the Agent configuration." },
  "agents.steps.errorPlatform": { "zh-CN": "{{step}}的 CLI 不支持这台机器{{detail}}，换个版本", en: "{{step}} uses a CLI this machine cannot run{{detail}}. Pick another version." },
  "agents.steps.errorLegacy": { "zh-CN": "{{step}}用了旧版能力{{detail}}，重新选一次", en: "{{step}} uses an old tool{{detail}}. Choose it again." },
} as const satisfies MessageCatalog;
