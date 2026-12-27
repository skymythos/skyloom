package agentsservice

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// responseResult 按连接声明的协议判定结果，HTTP 200 + ok=false/code!=0 不能算成功。
// 原始响应可能回显凭据，只记录固定原因；未知或不完整响应在重试预算内恢复。
func responseResult(protocol string, response *http.Response) deliveryResult {
	if protocol == "http" {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return deliveryResult{status: "delivered", code: response.StatusCode}
	}
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(raw) > limit {
		return deliveryResult{status: "pending", code: response.StatusCode, reason: "invalid_response"}
	}
	var result deliveryResult
	switch protocol {
	case "slack":
		result = slackDeliveryResult(raw)
	case "lark":
		result = larkDeliveryResult(raw)
	case "dingtalk":
		result = dingTalkDeliveryResult(raw)
	case "wecom":
		result = weComDeliveryResult(raw)
	default:
		result = deliveryResult{status: "pending", reason: "invalid_response"}
	}
	result.code = response.StatusCode
	return result
}

func dingTalkDeliveryResult(raw []byte) deliveryResult {
	var envelope struct {
		ErrCode *int `json:"errcode"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.ErrCode == nil {
		return deliveryResult{status: "pending", reason: "invalid_response"}
	}
	switch *envelope.ErrCode {
	case 0:
		return deliveryResult{status: "delivered"}
	case 130101, 88:
		return deliveryResult{status: "pending", reason: "rate_limited"}
	case 310000:
		return deliveryResult{status: "dead", reason: "authentication_failed"}
	default:
		return deliveryResult{status: "dead", reason: "destination_rejected"}
	}
}

func weComDeliveryResult(raw []byte) deliveryResult {
	var envelope struct {
		ErrCode *int `json:"errcode"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.ErrCode == nil {
		return deliveryResult{status: "pending", reason: "invalid_response"}
	}
	switch *envelope.ErrCode {
	case 0:
		return deliveryResult{status: "delivered"}
	case 45009:
		return deliveryResult{status: "pending", reason: "rate_limited"}
	case 93000, 40001:
		return deliveryResult{status: "dead", reason: "authentication_failed"}
	default:
		return deliveryResult{status: "dead", reason: "destination_rejected"}
	}
}

func slackDeliveryResult(raw []byte) deliveryResult {
	// Slack Incoming Webhook 返回纯文本 ok，Web API 返回 JSON ok。
	if strings.TrimSpace(string(raw)) == "ok" {
		return deliveryResult{status: "delivered"}
	}
	var envelope struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.OK == nil {
		return deliveryResult{status: "pending", reason: "invalid_response"}
	}
	if *envelope.OK {
		return deliveryResult{status: "delivered"}
	}
	switch envelope.Error {
	case "ratelimited", "rate_limited":
		return deliveryResult{status: "pending", reason: "rate_limited"}
	case "internal_error", "service_unavailable", "fatal_error":
		return deliveryResult{status: "pending", reason: "destination_unavailable"}
	case "invalid_auth", "not_authed", "token_expired", "token_revoked", "account_inactive":
		return deliveryResult{status: "dead", reason: "authentication_failed"}
	case "missing_scope", "no_permission", "access_denied", "not_in_channel":
		return deliveryResult{status: "dead", reason: "permission_denied"}
	}
	return deliveryResult{status: "dead", reason: "destination_rejected"}
}

func larkDeliveryResult(raw []byte) deliveryResult {
	var envelope struct {
		Code *int `json:"code"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Code == nil {
		return deliveryResult{status: "pending", reason: "invalid_response"}
	}
	switch *envelope.Code {
	case 0:
		return deliveryResult{status: "delivered"}
	case 11232, 99991400:
		return deliveryResult{status: "pending", reason: "rate_limited"}
	case 19021:
		return deliveryResult{status: "dead", reason: "authentication_failed"}
	case 19022, 19024:
		return deliveryResult{status: "dead", reason: "permission_denied"}
	}
	return deliveryResult{status: "dead", reason: "destination_rejected"}
}
