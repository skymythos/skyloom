package sandboxdiagnostic

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	maxBodyBytes   = 1 << 20
	stateWorking   = "TASK_STATE_WORKING"
	stateCompleted = "TASK_STATE_COMPLETED"
	stateFailed    = "TASK_STATE_FAILED"
	stateCanceled  = "TASK_STATE_CANCELED"
)

// TaskStatus 使用 A2A 1.0 的标准任务状态。
type TaskStatus struct {
	State string `json:"state"`
}

// Part 是 A2A 的文本或类型化 JSON 数据片段。
type Part struct {
	Text      string          `json:"text,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	MediaType string          `json:"mediaType"`
}

// Artifact 将无凭据诊断报告包装为标准 A2A 产物。
type Artifact struct {
	ArtifactID string `json:"artifactId"`
	Parts      []Part `json:"parts"`
}

// Task 是 GetTask/CancelTask 返回的 A2A 快照；working 状态没有报告产物。
type Task struct {
	ID        string     `json:"id"`
	ContextID string     `json:"contextId"`
	Status    TaskStatus `json:"status"`
	Artifacts []Artifact `json:"artifacts,omitempty"`
}

type wireMessage struct {
	MessageID string `json:"messageId"`
	ContextID string `json:"contextId"`
	Role      string `json:"role"`
	Parts     []Part `json:"parts"`
	Metadata  struct {
		Request Request `json:"fusionDiagnostic"`
	} `json:"metadata"`
}

type sendParams struct {
	Message wireMessage `json:"message"`
}

type taskParams struct {
	ID string `json:"id"`
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// RPCError 保留可判断的 JSONRPC 错误码，不包含执行器原始错误或凭据。
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Error 返回安全的协议错误描述。
func (e *RPCError) Error() string { return fmt.Sprintf("diagnostic RPC %d: %s", e.Code, e.Message) }

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

func makeMessage(request Request) sendParams {
	message := wireMessage{MessageID: request.DelegationID, ContextID: request.ContextID,
		Role: "ROLE_USER", Parts: []Part{{Text: request.Question, MediaType: "text/plain"}}}
	message.Metadata.Request = request
	return sendParams{Message: message}
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 256 && !strings.ContainsAny(value, "\x00\r\n")
}

func validateIdentifiers(values []string) error {
	for _, value := range values {
		if !validIdentifier(value) {
			return fmt.Errorf("invalid diagnostic identity")
		}
	}
	return nil
}

func validateRequest(request Request) error {
	if err := validateIdentifiers([]string{request.DelegationID, request.ContextID, request.UserID,
		request.Target.Kind, request.Target.ID, request.Target.WorkspaceID}); err != nil {
		return err
	}
	for _, value := range []string{request.ParentDelegationID, request.Target.OwnerID,
		request.Target.WorkNodeID, request.Target.NodeID, request.Target.AttemptID} {
		if value != "" && !validIdentifier(value) {
			return fmt.Errorf("invalid optional diagnostic identity")
		}
	}
	if request.Target.Attempt < 0 || request.Target.ExecutionGeneration < 0 {
		return fmt.Errorf("invalid target attempt or execution generation")
	}
	if err := validateExecutableScripts(request.Methods); err != nil {
		return err
	}
	return validateConversation(request)
}

func validateConversation(request Request) error {
	if strings.TrimSpace(request.Question) == "" || len(request.Question) > 64<<10 || len(request.History) > 64 {
		return fmt.Errorf("invalid diagnostic question or history")
	}
	if request.Model != nil && (request.Model.ContextWindowTokens < 0 || request.Model.MaxOutputTokens < 0) {
		return fmt.Errorf("invalid model token limit")
	}
	return validateHistory(request.History)
}

func validateHistory(history []Message) error {
	for _, message := range history {
		if message.Role != "user" && message.Role != "assistant" {
			return fmt.Errorf("invalid history role")
		}
		if len(message.Text) > 64<<10 {
			return fmt.Errorf("history message too large")
		}
	}
	return nil
}

func decodeMessage(id string, raw json.RawMessage) (Request, *RPCError) {
	var params sendParams
	if json.Unmarshal(raw, &params) != nil {
		return Request{}, &RPCError{-32602, "invalid message parameters"}
	}
	message, request := params.Message, params.Message.Metadata.Request
	if validateRequest(request) != nil {
		return Request{}, &RPCError{-32602, "invalid diagnostic request"}
	}
	if request.DelegationID != id || message.MessageID != id || message.ContextID != request.ContextID {
		return Request{}, &RPCError{-32602, "diagnostic message identity mismatch"}
	}
	if !validMessageParts(message, request.Question) {
		return Request{}, &RPCError{-32602, "invalid diagnostic message"}
	}
	return request, nil
}

func validMessageParts(message wireMessage, question string) bool {
	if message.Role != "ROLE_USER" || len(message.Parts) != 1 {
		return false
	}
	part := message.Parts[0]
	return part.Text == question && part.MediaType == "text/plain" && len(part.Data) == 0
}

func taskReport(task Task) (Report, error) {
	var report Report
	if task.Status.State != stateCompleted {
		return report, fmt.Errorf("diagnostic task state: %s", task.Status.State)
	}
	if len(task.Artifacts) != 1 || len(task.Artifacts[0].Parts) != 1 {
		return report, fmt.Errorf("missing diagnostic report")
	}
	part := task.Artifacts[0].Parts[0]
	if part.MediaType != "application/json" || json.Unmarshal(part.Data, &report) != nil {
		return report, fmt.Errorf("invalid diagnostic report")
	}
	if report.Status != "completed" || report.DelegationID != task.ID || report.ContextID != task.ContextID {
		return Report{}, fmt.Errorf("diagnostic report binding mismatch")
	}
	return report, nil
}
