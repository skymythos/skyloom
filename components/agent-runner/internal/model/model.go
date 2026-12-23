// Package model owns the task-scoped model identity injected into a Runner.
// It intentionally excludes Control Plane registry, credential storage, and
// authorization concerns.
package model

import (
	"errors"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

var ErrNotAssigned = errors.New("requested model is not assigned to this runner")

// Ref identifies the approved model profile selected before execution.
type Ref struct {
	Source    string                               `json:"source,omitempty"`
	LocalCLI  *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	GatewayID string                               `json:"gatewayId"`
	Model     string                               `json:"model"`
}

// Resolved is the immutable credential-bearing model configuration supplied
// to one Runner task. Secret is runtime-only and must never be persisted.
type Resolved struct {
	Source             string                               `json:"source,omitempty"`
	LocalCLI           *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	GatewayID          string                               `json:"gatewayId"`
	GatewayRevision    uint64                               `json:"gatewayRevision"`
	CredentialRevision uint64                               `json:"credentialRevision"`
	Model              string                               `json:"model"`
	ProviderID         string                               `json:"providerId"`
	ModelID            string                               `json:"modelId"`
	Protocol           string                               `json:"protocol"`
	modelv1.RuntimeCapabilities
	Pricing llmcost.Snapshot `json:"pricing"`
	BaseURL string           `json:"-"`
	Secret  string           `json:"-"`
}

// SameLocalCLI 比较冻结的非敏感本机执行身份；nil 不表示本机配置。
func SameLocalCLI(a, b *executionmanifest.LocalCLISelection) bool {
	return a != nil && b != nil && *a == *b
}

// Clone 复制本机身份，避免调用方修改原指针时改变冻结的模型引用。
func (ref Ref) Clone() Ref {
	ref.LocalCLI = cloneLocalCLI(ref.LocalCLI)
	return ref
}

// Clone 隔离 resolver、runtime 和恢复缓存之间的本机身份；运行期凭据仍不持久化。
func (resolved Resolved) Clone() Resolved {
	resolved.LocalCLI = cloneLocalCLI(resolved.LocalCLI)
	resolved.RuntimeCapabilities = resolved.RuntimeCapabilities.Clone()
	return resolved
}

func cloneLocalCLI(selection *executionmanifest.LocalCLISelection) *executionmanifest.LocalCLISelection {
	if selection == nil {
		return nil
	}
	value := *selection
	return &value
}

// Native 仅将已冻结的路由转换为驱动输入，不传递 Task 身份、计价或目录仓储。
func (resolved Resolved) Native() harness.Model {
	return harness.Model{LocalCLI: resolved.Source == executionmanifest.ModelSourceLocalCLI, ProviderID: resolved.ProviderID, ModelID: resolved.ModelID, Protocol: resolved.Protocol, BaseURL: resolved.BaseURL, APIKey: resolved.Secret, ContextWindowTokens: resolved.ContextWindowTokens, MaxOutputTokens: resolved.MaxOutputTokens, InputModalities: slices.Clone(resolved.InputModalities)}
}
