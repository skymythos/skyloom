package agentruntime

import (
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/dshconfig"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/qwenconfig"
)

// ModelValue 在唯一协议边界编码原生模型身份，不改写平台 model ID。
func ModelValue(runtimeID, modelID string) string {
	return ModelValueForRoute(runtimeID, modelID, "", true)
}

// ModelValueForRoute 按实际路由协议与账号来源编码原生 ACP 模型选项值。
func ModelValueForRoute(runtimeID, modelID, protocol string, subscription bool) string {
	switch runtimeID {
	case "deepseek":
		return dshconfig.ModelValue(modelID)
	case "qwen":
		if subscription {
			return qwenconfig.SubscriptionModelValue(modelID)
		}
		return qwenconfig.ModelValue(modelID, protocol)
	default:
		return modelID
	}
}

// ModelID 只接受平台或订阅路由的模型选项；其他 Harness 保留自己的不透明值。
func ModelID(runtimeID, value string) (string, bool) {
	if runtimeID == "deepseek" {
		return dshconfig.ModelID(value)
	}
	if runtimeID == "qwen" {
		return qwenconfig.ModelID(value)
	}
	return value, true
}

// RequiresExactModel 禁止依赖启动默认值来冒充已选定的原生路由。
func RequiresExactModel(runtimeID string) bool {
	definition, _ := Get(runtimeID)
	return definition.ExactModelSelection
}
