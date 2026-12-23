package taskcontract

import (
	"errors"
	"net/url"
	"strings"
)

// ErrTaskCredentialsRequired 表示必须先补齐个人连接配置，任务尚不能受理。
var ErrTaskCredentialsRequired = errors.New("task personal credentials require configuration")

// CredentialRequirement 只描述需要配置的连接，不携带密钥或底层错误。
type CredentialRequirement struct {
	Kind      string `json:"kind"`
	GatewayID string `json:"gatewayId,omitempty"`
	Model     string `json:"model,omitempty"`
	Message   string `json:"message"`
}

// TaskCredentialsRequiredError 汇总创建任务缺失的配置及当前 Workspace 的修复入口。
// 同一输入补齐配置后可以重试；配置检查不会创建 Task 或凭据租约。
type TaskCredentialsRequiredError struct {
	Missing           []CredentialRequirement `json:"missing"`
	ConfigurationLink string                  `json:"configurationLink"`
}

// NewTaskCredentialsRequired 复制缺失项，防止调用方改写已返回的诊断。
func NewTaskCredentialsRequired(workspaceID string, missing []CredentialRequirement) *TaskCredentialsRequiredError {
	return &TaskCredentialsRequiredError{
		Missing:           append([]CredentialRequirement(nil), missing...),
		ConfigurationLink: "/w/" + url.PathEscape(workspaceID) + "/connectors",
	}
}

func (failure *TaskCredentialsRequiredError) Error() string {
	messages := make([]string, 0, len(failure.Missing))
	for _, requirement := range failure.Missing {
		messages = append(messages, requirement.Message)
	}
	return strings.Join(messages, " ")
}

func (*TaskCredentialsRequiredError) Unwrap() error { return ErrTaskCredentialsRequired }
