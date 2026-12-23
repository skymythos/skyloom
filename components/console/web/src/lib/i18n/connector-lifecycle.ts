export const connectorLifecycleMessages = {
  "connectors.lifecycle.parametersHelp": { "zh-CN": "凭据属于当前账号；此连接在当前工作区使用。", en: "Credentials belong to the current account. This connection is used in this workspace." },
  "connectors.lifecycle.revokeTitle": { "zh-CN": "撤销个人授权？", en: "Revoke personal authorization?" },
  "connectors.lifecycle.revokeHelp": { "zh-CN": "撤销你对当前 MCP 资源的 OAuth 授权。", en: "Revoke your OAuth authorization for this MCP resource." },
  "connectors.lifecycle.currentDefinition": { "zh-CN": "当前定义", en: "Current definition" },
  "connectors.lifecycle.definitionMissing": { "zh-CN": "当前 MCP 定义不可用，请刷新或检查资源状态。", en: "The current MCP definition is unavailable. Refresh or check the resource status." },
  "connectors.lifecycle.registryReadOnly": { "zh-CN": "此 MCP 由运行时使用当前保存的定义，个人连接页仅供查看。", en: "The runtime uses the current saved definition for this MCP. This connection page is read-only." },
  "connectors.lifecycle.parametersReuse": { "zh-CN": "个人参数跟随当前 MCP 资源保存，编辑资源后仍可继续使用。", en: "Personal parameters are saved for this MCP resource and remain available after its definition is edited." },
} as const;
