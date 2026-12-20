package acpharness

import "encoding/json"

// SessionFailure 是固定协议扩展的原生失败证据，业务错误由具体驱动转换。
type SessionFailure struct {
	Phase       string `json:"phase"`
	Category    string `json:"category"`
	SafeMessage string `json:"safeMessage"`
	Retryable   bool   `json:"retryable"`
	StatusCode  int    `json:"statusCode,omitempty"`
}

// PromptSessionFailure 只解码本响应携带的失败，不保留第二份会话状态。
func PromptSessionFailure(meta map[string]any) *SessionFailure {
	encoded, err := json.Marshal(meta)
	if err != nil {
		return nil
	}
	var value struct {
		JetBrains struct {
			Air struct {
				SessionFailure *SessionFailure `json:"sessionFailure"`
			} `json:"air"`
		} `json:"jetbrains"`
	}
	if json.Unmarshal(encoded, &value) != nil {
		return nil
	}
	return value.JetBrains.Air.SessionFailure
}
