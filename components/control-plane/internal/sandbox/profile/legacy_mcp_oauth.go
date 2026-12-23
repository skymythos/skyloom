package environmentconfig

import (
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// legacyMCPOAuthOnly 保留旧个人参数引用，阻止通用模板接口绕过 Marketplace 的应用密钥加密。
// 旧模板不在此重写；历史版本继续可用，公共 HTTP 投影始终遮罩已有字面密钥。
func legacyMCPOAuthOnly(content json.RawMessage) bool {
	_, err := api.TransformOAuthSecrets(content, func(_ string, value string) (string, error) {
		if !api.IsLegacyOAuthReference(value) {
			return "", ErrInvalid
		}
		return value, nil
	})
	return err == nil
}
