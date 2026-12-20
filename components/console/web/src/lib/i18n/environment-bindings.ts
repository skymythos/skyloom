import type { MessageCatalog } from "../i18n-types";
export const environmentBindingsMessages = {
  "environment.bindings.updateCapability": { "zh-CN": "更新到 {{version}}", en: "Update to {{version}}" },
  "environment.bindings.updateCapabilityLatest": { "zh-CN": "更新到最新保存内容", en: "Update to latest saved version" },
  "environment.bindings.capabilityVersions": {
    "zh-CN": "能力按所选版本使用；新定义可在这里更新，已有流程和运行快照保持原版本。",
    en: "Capabilities use the selected versions. Update definitions here; existing flows and run snapshots keep their pinned versions.",
  },
  "environment.bindings.capabilityMissing": {
    "zh-CN": "{{name}} 尚未加入环境「{{environment}}」",
    en: "{{name}} is not available in {{environment}}",
  },
  "environment.bindings.capabilityVersionOutdated": {
    "zh-CN": "{{name}} 在环境「{{environment}}」中版本待同步",
    en: "{{name}} has an older version in {{environment}} and needs to be synced",
  },
  "environment.bindings.personalTitle": { "zh-CN": "个人默认环境", en: "Personal default environment" },
  "environment.bindings.personalDescription": {
    "zh-CN": "管理个人场景使用的变量。Automation 使用绑定的工作区环境，不会读取这里的同名值。",
    en: "Manage variables for personal use. Automations use their bound workspace environment without falling back to these values.",
  },
  "environment.bindings.reference": { "zh-CN": "环境变量", en: "Environment variable" },
  "environment.bindings.referenceHelp": {
    "zh-CN": "只引用当前环境中的变量；缺值可以先保存，执行前需补齐。",
    en: "References only variables in this environment. Missing values can be saved and completed before execution.",
  },
  "environment.bindings.secret": { "zh-CN": "作为敏感值保存", en: "Store as a sensitive value" },
  "environment.bindings.allowedHosts": { "zh-CN": "允许出网域名（可选）", en: "Allowed egress hosts (optional)" },
  "environment.bindings.allowedHostsPlaceholder": {
    "zh-CN": "例：api.example.com, *.partner.local（留空则普通注入）",
    en: "e.g. api.example.com, *.partner.local (blank uses standard injection)",
  },
  "environment.bindings.allowedHostsLabel": {
    "zh-CN": "{{key}}的允许出网域名",
    en: "Allowed egress hosts for {{key}}",
  },
  "environment.bindings.allowedHostsInvalid": {
    "zh-CN": "变量 {{key}} 的允许域名格式无效，请填写主机名或 *.域名（不含协议与路径）。",
    en: "Invalid allowed host for {{key}}. Use hostnames or *.domain without scheme or path.",
  },
  "environment.bindings.retained": { "zh-CN": "留空保留已保存的敏感值", en: "Leave blank to retain the saved sensitive value" },
  "environment.bindings.actualValueRequired": {
    "zh-CN": "环境变量 {{key}} 只支持实际值，请直接填写值。",
    en: "Environment variable {{key}} requires an actual value. Enter the value directly.",
  },
  "environment.bindings.keyInvalid": {
    "zh-CN": "变量名需使用大写字母、数字和下划线，不能以数字开头。",
    en: "Use uppercase letters, digits and underscores. Names cannot start with a digit.",
  },
  "environment.bindings.duplicate": { "zh-CN": "变量名重复：{{key}}", en: "Duplicate variable name: {{key}}" },
  "environment.bindings.cycle": { "zh-CN": "变量引用形成循环：{{keys}}", en: "Circular variable reference: {{keys}}" },
  "environment.bindings.missing": { "zh-CN": "待配置：{{keys}}", en: "Missing: {{keys}}" },
  "environment.bindings.ready": { "zh-CN": "已配置", en: "Configured" },
  "environment.bindings.addMissing": { "zh-CN": "补齐 {{key}}", en: "Add {{key}}" },
  "environment.bindings.availableCapabilities": { "zh-CN": "可用 MCP 与 Skill", en: "Available MCPs and Skills" },
  "environment.bindings.capabilityHelp": {
    "zh-CN": "加入环境后供流程或 Employee 按需选择，不会自动启用全部能力。平台内置业务 MCP 默认可用，无需手动加入；固定值由定义提供，只有变量引用需要在当前环境配置。",
    en: "Flows or Employees choose capabilities explicitly. Adding them does not enable all of them. Platform built-in MCPs are available by default without being added. Fixed values come from definitions; variable references are configured in this environment.",
  },
  "environment.bindings.chooseCapabilities": { "zh-CN": "选择 MCP / Skill", en: "Choose MCP / Skill" },
  "environment.bindings.dependencies": { "zh-CN": "引用关系", en: "Variable references" },
  "environment.bindings.usedBy": { "zh-CN": "使用方", en: "Used by" },
  "environment.bindings.status": { "zh-CN": "状态", en: "Status" },
  "environment.bindings.partialSave": {
    "zh-CN": "部分配置已保存，未完成的修改仍保留，请重试。",
    en: "Some configuration was saved. Unfinished changes are retained; retry to complete them.",
  },
  "environment.bindings.loadFailed": { "zh-CN": "无法读取环境配置", en: "Unable to load environment configuration" },
  "environment.bindings.unavailableCapability": {
    "zh-CN": "已保存的能力暂不可用：{{name}}",
    en: "A saved capability is unavailable: {{name}}",
  },
  "environment.bindings.unavailableCapabilityHint": {
    "zh-CN": "部分已保存的能力已下架或删除，请移除后再保存。",
    en: "Some saved capabilities were unpublished or deleted. Remove them before saving.",
  },
  "environment.bindings.removeUnavailable": {
    "zh-CN": "移除失效能力 {{name}}",
    en: "Remove unavailable capability {{name}}",
  },
} as const satisfies MessageCatalog;
