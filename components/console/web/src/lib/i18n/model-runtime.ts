import type { MessageCatalog } from "../i18n-types";

export const modelRuntimeMessages = {
  "modelRuntime.unconfiguredError": { "zh-CN": "尚未选择执行 CLI，请选择 CLI 后重试。", en: "Select an execution CLI and try again." },
  "modelRuntime.unavailableError": { "zh-CN": "所选 CLI 当前不可用或与模型不兼容，请检查 CLI 和模型能力。", en: "The selected CLI is unavailable or incompatible with this model. Check the CLI and model capabilities." },
  "modelRuntime.protocolChangeRequiresNewConversation": { "zh-CN": "当前会话的模型协议已固定，请新建会话后切换此模型。", en: "This session uses a fixed model protocol. Start a new conversation to use this model." },
  "modelRuntime.availableCLIs": { "zh-CN": "可用 CLI", en: "Available CLIs" },
  "modelRuntime.noneAvailable": { "zh-CN": "暂无可用 CLI", en: "No available CLI" },
  "modelRuntime.matchingRules": { "zh-CN": "CLI 自动匹配支持协议：Claude 用 Messages；Codex 用 Responses；Pi 优先 Messages、其次 Responses、再其次 Chat Completions。", en: "CLIs match supported protocols automatically: Claude uses Messages; Codex uses Responses; Pi prefers Messages, then Responses, then Chat Completions." },
  "modelRuntime.gatewayAddressRequiresCapacity": { "zh-CN": "更改网关地址前，请先为已有模型补全有效的上下文和输出容量。", en: "Complete valid context and output capacities for existing models before changing the gateway URL." },
  "modelRuntime.outputExceedsContext": { "zh-CN": "最大输出不能超过上下文容量。", en: "Maximum output cannot exceed the context capacity." },
  "modelRuntime.capacityRequired": { "zh-CN": "请输入正整数。", en: "Enter a positive integer." },
  "modelRuntime.protocolsRequired": { "zh-CN": "请至少选择一种支持协议。", en: "Select at least one supported protocol." },
  "modelRuntime.loading": { "zh-CN": "正在读取 CLI 目录…", en: "Loading the CLI catalog…" },
  "modelRuntime.failed": { "zh-CN": "无法读取 CLI 目录，请重试。", en: "Unable to load the CLI catalog. Try again." },
  "modelRuntime.piCapacity": { "zh-CN": "Pi 需要明确的上下文和最大输出上限；容量未知时仍可使用其他兼容 CLI。", en: "Pi requires explicit context and maximum output limits; other compatible CLIs remain available when capacity is unknown." },
  "modelRuntime.preferredRuntime": { "zh-CN": "优先运行器", en: "Preferred runtime" },
  "modelRuntime.preferredRuntimeAuto": { "zh-CN": "自动（按协议）", en: "Automatic (by protocol)" },
  "modelRuntime.preferredRuntimeHelp": { "zh-CN": "作用于 Projects Thread；未指定时按协议选择默认运行器，已指定但协议或容量不兼容时需重新选择。", en: "Applies to Projects Thread. When unset, the protocol default runtime is used; if the preferred runtime is incompatible with the model's protocols or capacity, choose another option." },
  "modelRuntime.preferredRuntimeForModel": { "zh-CN": "模型 {{value0}} 优先运行器", en: "Preferred runtime for model {{value0}}" },
  "modelRuntime.preferredRuntimeIncompatible": { "zh-CN": "当前优先运行器与模型协议或容量不兼容，请重新选择。", en: "The preferred runtime is incompatible with this model's protocols or capacity. Choose another option." },
} as const satisfies MessageCatalog;
