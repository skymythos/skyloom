package application

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"sort"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/operation"
)

type consoleReadOutcome struct {
	Status     string          `json:"status"`
	HTTPStatus int             `json:"httpStatus"`
	Data       json.RawMessage `json:"data"`
}

func (session *consoleAssetToolSession) read(ctx context.Context, input platformOperationInput, query map[string]any, parameters []operation.Parameter) (json.RawMessage, error) {
	if query == nil {
		query = map[string]any{}
	}
	bound := bindConsoleReadWorkspace(query, parameters, session.workspaceID)
	raw, err := session.operations.bridge.Invoke(ctx, session.userID, session.turnID, input.OperationID, query, input.Body)
	if err != nil {
		return nil, err
	}
	var outcome consoleReadOutcome
	if json.Unmarshal(raw, &outcome) != nil {
		return nil, operation.ErrInvalidOperation
	}
	if outcome.Status == "completed" {
		return raw, nil
	}
	attempt := session.recordReadFailure(input.OperationID)
	session.logReadFailure(ctx, input.OperationID, query, parameters, outcome, bound, attempt)
	if attempt >= 2 {
		return nil, agentruntime.ErrPlatformOperationRejected
	}
	return raw, nil
}

// 仅缺省且合同明确声明时绑定只读 query；显式值（含 null/空串）由原合同校验。
// 写入 body 不经过此函数，避免悄悄改变将要由用户确认的目标或范围。
func bindConsoleReadWorkspace(query map[string]any, parameters []operation.Parameter, workspaceID string) bool {
	if _, present := query["workspaceId"]; present {
		return false
	}
	for _, parameter := range parameters {
		if parameter.Name == "workspaceId" {
			query["workspaceId"] = workspaceID
			return true
		}
	}
	return false
}

// 计数属于整轮的 operation，而非参数或模型 call ID；重新 describe 不会清零。
func (session *consoleAssetToolSession) recordReadFailure(operationID string) int {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.failures == nil {
		session.failures = map[string]int{}
	}
	session.failures[operationID]++
	attempt := session.failures[operationID]
	if attempt >= 2 {
		session.stopped = true
	}
	return attempt
}

var consoleDiagnosticCode = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,127}$`)

// 即使关闭正文采集也能定位失败；不记录 query/body 值、响应正文或底层错误。
// 未声明的 query 键可能本身就是私密输入，只计数量，不输出其名字。
func (session *consoleAssetToolSession) logReadFailure(ctx context.Context, operationID string, query map[string]any, parameters []operation.Parameter, outcome consoleReadOutcome, bound bool, attempt int) {
	fields := []string{}
	for _, parameter := range parameters {
		if _, present := query[parameter.Name]; present {
			fields = append(fields, parameter.Name)
		}
	}
	sort.Strings(fields)
	var data struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(outcome.Data, &data)
	code := data.Code
	if !consoleDiagnosticCode.MatchString(code) {
		code = ""
	}
	logger := session.operations.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx, "assistant platform read failed",
		"turn_id", session.turnID, "operation_id", operationID,
		"status", outcome.Status, "http_status", outcome.HTTPStatus, "business_code", code,
		"query_fields", fields, "undeclared_query_fields", len(query)-len(fields),
		"workspace_defaulted", bound, "failure_count", attempt, "stop_retry", attempt >= 2)
}
