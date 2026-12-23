package employee

import (
	"context"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// PreviewRequest 是创建前的非持久试做输入，不携带员工身份或修订号。
// 试做只读取草稿配置和调用者可见的能力，不创建员工、工作或市场资产。
type PreviewRequest struct {
	DisplayName   string        `json:"displayName"`
	Configuration Configuration `json:"configuration"`
	Prompt        string        `json:"prompt"`
	ExecutionScope
}

// PreviewDependency 报告本次试做实际接入的能力及未接入原因。
type PreviewDependency struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

// PreviewResult 是一次真实模型试做的结果；Persisted 恒为 false。
type PreviewResult struct {
	Output       string              `json:"output"`
	Model        string              `json:"model"`
	Dependencies []PreviewDependency `json:"dependencies"`
	Limitations  []string            `json:"limitations"`
	Persisted    bool                `json:"persisted"`
}

// Previewer 用调用者自己的模型和当前可见的 Skill 执行试做。
type Previewer interface {
	Preview(context.Context, iam.Principal, PreviewRequest) (PreviewResult, error)
}

// Preview 只校验调用者、草稿格式和试做任务，再把执行交给真实模型端口。
// 该动作不写入任何领域状态；重试会重新产生模型调用，不复用幂等回执。
func (s *Service) Preview(ctx context.Context, p iam.Principal, request PreviewRequest) (PreviewResult, error) {
	if err := s.access(p, request.ExecutionScope); err != nil {
		return PreviewResult{}, err
	}
	if err := validatePreview(request); err != nil {
		return PreviewResult{}, err
	}
	if s.previewer == nil {
		return PreviewResult{}, ErrUnavailable
	}
	result, err := s.previewer.Preview(ctx, p, request)
	if err != nil {
		return PreviewResult{}, err
	}
	result.Persisted = false
	if result.Dependencies == nil {
		result.Dependencies = []PreviewDependency{}
	}
	if result.Limitations == nil {
		result.Limitations = []string{}
	}
	return result, nil
}

func validatePreview(request PreviewRequest) error {
	if strings.TrimSpace(request.Prompt) == "" || len(request.Prompt) > 32<<10 {
		return ErrInvalid
	}
	return validateConfiguration(request.DisplayName, request.Configuration)
}
