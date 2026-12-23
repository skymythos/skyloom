package operation

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type invocationResult struct {
	status     string
	httpStatus int
	data       any
}

func (plan invocationPlan) response(capture *invocationRecorder, requestErr error, query map[string]any) invocationResult {
	result := invocationResult{status: "completed", httpStatus: capture.status}
	if capture.status >= http.StatusBadRequest {
		result.status = "rejected"
	}
	if capture.status >= http.StatusInternalServerError || requestErr != nil {
		result.status = "unknown"
	}
	data, valid := capture.jsonData()
	if !valid && capture.status < http.StatusBadRequest {
		result.status = "protocol_unsupported"
		if !plan.definition.ReadOnly {
			result.status = "unknown"
		}
	}
	queryJSON, _ := json.Marshal(query)
	secrets := append(inputSecrets(plan.body), inputSecrets(queryJSON)...)
	result.data = filterSecrets(data, secrets)
	if !plan.definition.ReadOnly {
		result.data = mutationReceipt(result.data, plan.command.Key, plan.definition.OperationID, result.status, result.httpStatus)
	}
	return result
}

func (recorder *invocationRecorder) jsonData() (any, bool) {
	if recorder.overflow {
		return nil, false
	}
	raw := bytes.TrimSpace(recorder.body.Bytes())
	if len(raw) == 0 {
		return nil, true
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(recorder.header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		return nil, false
	}
	var data any
	if json.Unmarshal(raw, &data) != nil {
		return nil, false
	}
	return data, true
}

var resourceReceiptID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,255}$`)
var receiptCode = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,127}$`)

type receiptMetadata struct {
	CommandID   string `json:"commandId"`
	OperationID string `json:"operationId"`
	Status      string `json:"status"`
	HTTPStatus  int    `json:"httpStatus"`
}

type authorizationRedirectPayload struct {
	ExpiresAt string `json:"expiresAt"`
	URL       string `json:"url"`
}

type mutationReceiptPayload struct {
	Receipt       receiptMetadata               `json:"receipt"`
	ResultOmitted bool                          `json:"resultOmitted"`
	Code          string                        `json:"code,omitempty"`
	Authorization *authorizationRedirectPayload `json:"authorization,omitempty"`
	ResourceIDs   map[string]string             `json:"resourceIds,omitempty"`
}

type operationOutcomePayload struct {
	OperationID string `json:"operationId"`
	ReadOnly    bool   `json:"readOnly"`
	Status      string `json:"status"`
	HTTPStatus  int    `json:"httpStatus"`
	Data        any    `json:"data"`
	Message     string `json:"message"`
}

// mutationReceipt 不把写操作响应当作可供延迟投递的读取证据。只返回命令回执、
// 明确资源标识和错误码；本人授权发起额外返回浏览器入口。资源正文仍须实时读取授权。
func mutationReceipt(data any, commandID, operationID, status string, httpStatus int) mutationReceiptPayload {
	result := mutationReceiptPayload{
		Receipt: receiptMetadata{
			CommandID:   commandID,
			OperationID: operationID,
			Status:      status,
			HTTPStatus:  httpStatus,
		},
		ResultOmitted: true,
	}
	root, _ := data.(map[string]any)
	if code, ok := root["code"].(string); ok && receiptCode.MatchString(code) {
		result.Code = code
	}
	if status != "completed" {
		return result
	}
	payload := root
	if nested, ok := root["data"].(map[string]any); ok {
		payload = nested
	}
	if operationID == "enterpriseContentGrantBegin" {
		result.Authorization = authorizationRedirect(payload)
	}
	identifiers := map[string]string{}
	for _, name := range []string{"id", "taskId", "conversationId", "projectId", "proposalId", "flowId", "workNodeId", "assetId", "knowledgeBaseId", "documentId", "environmentId", "userId", "connectionId", "invocationId", "runId", "operationId", "threadId"} {
		if id, ok := payload[name].(string); ok && resourceReceiptID.MatchString(id) {
			identifiers[name] = id
		}
	}
	if len(identifiers) > 0 {
		result.ResourceIDs = identifiers
	}
	return result
}

// authorizationRedirect 只保留本人授权发起响应中的浏览器入口与有效期。
// 不扩展通用写回执的资源正文白名单；URL 已经过同一凭据过滤器。
func authorizationRedirect(payload map[string]any) *authorizationRedirectPayload {
	rawURL, _ := payload["url"].(string)
	expiresAt, _ := payload["expiresAt"].(string)
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, expiresAt); err != nil {
		return nil
	}
	return &authorizationRedirectPayload{URL: rawURL, ExpiresAt: expiresAt}
}

func outcome(id string, readOnly bool, status string, httpStatus int, data any, message string) json.RawMessage {
	value, _ := json.Marshal(operationOutcomePayload{
		OperationID: id,
		ReadOnly:    readOnly,
		Status:      status,
		HTTPStatus:  httpStatus,
		Data:        data,
		Message:     message,
	})
	return value
}

type invocationRecorder struct {
	header   http.Header
	status   int
	wrote    bool
	body     bytes.Buffer
	overflow bool
}

func (recorder *invocationRecorder) Header() http.Header { return recorder.header }
func (recorder *invocationRecorder) WriteHeader(status int) {
	if !recorder.wrote {
		recorder.status = status
		recorder.wrote = true
	}
}
func (recorder *invocationRecorder) Write(value []byte) (int, error) {
	if !recorder.wrote {
		recorder.WriteHeader(200)
	}
	remaining := maxInvocationResponse - recorder.body.Len()
	if len(value) > remaining {
		recorder.overflow = true
	}
	if remaining > 0 {
		kept := min(len(value), remaining)
		_, _ = recorder.body.Write(value[:kept])
	}
	return len(value), nil
}

func sensitiveField(name string) bool {
	name = strings.ToLower(strings.NewReplacer("_", "", "-", "", ".", "", " ", "").Replace(name))
	if name == "authorization" || name == "cookie" || name == "setcookie" || name == "ciphertext" || name == "wrappeddek" || name == "sig" || strings.Contains(name, "privatekey") {
		return true
	}
	for _, suffix := range []string{"password", "secret", "token", "apikey", "privatekey", "accesskey", "secretkey", "credentialvalue"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}
func inputSecrets(raw []byte) []string {
	var value any
	_ = json.Unmarshal(raw, &value)
	return inputSecretValues(value)
}
func inputSecretValues(value any) []string {
	result := []string{}
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			if sensitiveField(key) {
				result = append(result, secretStrings(item)...)
			}
			result = append(result, inputSecretValues(item)...)
		}
	case []any:
		for _, item := range typed {
			result = append(result, inputSecretValues(item)...)
		}
	}
	return result
}
func secretStrings(value any) []string {
	if text, ok := value.(string); ok && text != "" {
		return []string{text}
	}
	return nil
}
func filterSecrets(value any, secrets []string) any {
	switch typed := value.(type) {
	case map[string]any:
		return filterSecretObject(typed, secrets)
	case []any:
		result := make([]any, len(typed))
		for i, item := range typed {
			result[i] = filterSecrets(item, secrets)
		}
		return result
	case string:
		return filterSecretText(typed, secrets)
	default:
		return value
	}
}
func filterSecretObject(value map[string]any, secrets []string) map[string]any {
	result := make(map[string]any, len(value))
	for key, item := range value {
		if sensitiveField(key) {
			result[key] = "[REDACTED]"
		} else {
			result[key] = filterSecrets(item, secrets)
		}
	}
	return result
}
func filterSecretText(value string, secrets []string) string {
	for _, secret := range secrets {
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return value
	}
	if parsed.User != nil {
		return "[REDACTED]"
	}
	for name := range parsed.Query() {
		if sensitiveField(name) || strings.Contains(strings.ToLower(name), "signature") {
			return "[REDACTED]"
		}
	}
	return value
}
